package main

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func fileSizeAndSHA256(path string) (int64, string, error) {
	f, err := os.Open(path)

	if err != nil {
		return 0, "", err
	}

	defer f.Close()

	h := sha256.New()

	n, err := io.Copy(h, f)

	if err != nil {
		return 0, "", err
	}

	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func syncDir(path string) {
	if d, err := os.Open(path); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// writeFileAtomic writes data to path via a temporary file in the same
// directory and an atomic rename.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")

	if err != nil {
		return err
	}

	tmpName := tmp.Name()

	cleanup := func() { _ = os.Remove(tmpName) }

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()

		cleanup()

		return err
	}

	if err := tmp.Sync(); err != nil {
		tmp.Close()

		cleanup()

		return err
	}

	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()

		cleanup()

		return err
	}

	if err := tmp.Close(); err != nil {
		cleanup()

		return err
	}

	if err := os.Rename(tmpName, path); err != nil {
		cleanup()

		return err
	}

	return nil
}

// copyFileAtomic copies src to dst (atomically, via a temp file) and returns
// the copied size and SHA-256.
func copyFileAtomic(src, dst string, perm os.FileMode) (int64, string, error) {
	in, err := os.Open(src)

	if err != nil {
		return 0, "", err
	}

	defer in.Close()

	dir := filepath.Dir(dst)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, "", err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".tmp-*")

	if err != nil {
		return 0, "", err
	}

	tmpName := tmp.Name()

	cleanup := func() { _ = os.Remove(tmpName) }

	h := sha256.New()

	n, err := io.Copy(io.MultiWriter(tmp, h), in)

	if err != nil {
		tmp.Close()

		cleanup()

		return 0, "", err
	}

	if err := tmp.Sync(); err != nil {
		tmp.Close()

		cleanup()

		return 0, "", err
	}

	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()

		cleanup()

		return 0, "", err
	}

	if err := tmp.Close(); err != nil {
		cleanup()

		return 0, "", err
	}

	if err := os.Rename(tmpName, dst); err != nil {
		cleanup()

		return 0, "", err
	}

	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// jarEntryTime is a fixed timestamp for the data entry so identical inputs
// produce identical JAR entry metadata.
var jarEntryTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// writeUnsignedJar writes a zip archive containing exactly one file entry.
func writeUnsignedJar(jarPath, innerName string, data []byte) error {
	var buf bytes.Buffer

	zw := zip.NewWriter(&buf)

	header := &zip.FileHeader{
		Name:     innerName,
		Method:   zip.Deflate,
		Modified: jarEntryTime,
	}

	w, err := zw.CreateHeader(header)

	if err != nil {
		return err
	}

	if _, err := w.Write(data); err != nil {
		return err
	}

	if err := zw.Close(); err != nil {
		return err
	}

	return writeFileAtomic(jarPath, buf.Bytes(), 0o644)
}

// signJar signs jarPath in place with a JAR-only (v1) Android signature,
// mirroring what fdroidserver does: SHA-256 digests, min/max SDK 23/24 so
// apksigner picks current algorithms, and no APK signature schemes (a repo
// index is a plain JAR, not an APK).
func signJar(apksigner, jarPath, keyPath, certPath string) error {
	args := []string{
		"sign",
		"--min-sdk-version", "23",
		"--max-sdk-version", "24",
		"--v1-signing-enabled", "true",
		"--v2-signing-enabled", "false",
		"--v3-signing-enabled", "false",
		"--v4-signing-enabled", "false",
		"--key", keyPath,
		"--cert", certPath,
		jarPath,
	}

	if _, err := runTool(apksignerEnv(), apksigner, args...); err != nil {
		return fmt.Errorf("sign %s: %w", filepath.Base(jarPath), err)
	}

	return nil
}

func readJarEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()

	if err != nil {
		return nil, err
	}

	data, readErr := io.ReadAll(rc)

	closeErr := rc.Close()

	if readErr != nil {
		return nil, readErr
	}

	return data, closeErr
}

// checkJarDigests rejects weak digest attributes (MD5/SHA-1) and requires a
// SHA-256 digest in the given MANIFEST.MF or .SF content.
func checkJarDigests(jarPath, entry string, data []byte) error {
	sawSHA256 := false

	for _, line := range strings.Split(string(data), "\n") {
		upper := strings.ToUpper(strings.TrimSuffix(line, "\r"))

		switch {
		case strings.HasPrefix(upper, "MD5-DIGEST:"):
			return fmt.Errorf("%s: %s uses a weak MD5-Digest attribute", jarPath, entry)
		case strings.HasPrefix(upper, "SHA1-DIGEST:"):
			return fmt.Errorf("%s: %s uses a weak SHA1-Digest attribute", jarPath, entry)
		case strings.HasPrefix(upper, "SHA-256-DIGEST:"):
			sawSHA256 = true
		}
	}

	if !sawSHA256 {
		return fmt.Errorf("%s: %s has no SHA-256-Digest attribute", jarPath, entry)
	}

	return nil
}

// manifestSection is one section of a JAR manifest or signature file.
// Raw holds the exact bytes of the section in the original file, including
// the trailing blank line that terminates it (when present); it is the
// byte range the .SF per-entry digest is computed over. Attrs maps
// upper-cased attribute names to unfolded values.
type manifestSection struct {
	Raw     []byte
	Attrs   map[string]string
	lastKey string
}

func parseManifestSections(data []byte) ([]manifestSection, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty manifest/signature file")
	}

	var sections []manifestSection

	var cur *manifestSection

	flush := func() {
		if cur != nil {
			sections = append(sections, *cur)

			cur = nil
		}
	}

	for _, chunk := range bytes.SplitAfter(data, []byte("\n")) {
		if len(chunk) == 0 {
			continue
		}

		line := strings.TrimSuffix(strings.TrimSuffix(string(chunk), "\n"), "\r")

		if line == "" {
			if cur != nil {
				cur.Raw = append(cur.Raw, chunk...)

				flush()
			}

			continue
		}

		if cur == nil {
			cur = &manifestSection{Attrs: map[string]string{}}
		}

		cur.Raw = append(cur.Raw, chunk...)

		if strings.HasPrefix(line, " ") {
			if cur.lastKey == "" {
				return nil, fmt.Errorf("continuation line without a preceding attribute: %q", line)
			}

			cur.Attrs[cur.lastKey] += line[1:]

			continue
		}

		idx := strings.Index(line, ":")

		if idx < 0 {
			return nil, fmt.Errorf("malformed manifest line %q", line)
		}

		key := strings.ToUpper(strings.TrimSpace(line[:idx]))

		if key == "" {
			return nil, fmt.Errorf("malformed manifest line %q", line)
		}

		cur.Attrs[key] = strings.TrimPrefix(line[idx+1:], " ")
		cur.lastKey = key
	}

	flush()

	if len(sections) == 0 {
		return nil, fmt.Errorf("no manifest sections")
	}

	return sections, nil
}

func decodeDigestValue(v string) ([]byte, error) {
	digest, err := base64.StdEncoding.DecodeString(v)

	if err != nil {
		return nil, fmt.Errorf("invalid base64 digest %q", v)
	}

	return digest, nil
}

// verifyManifestSections checks that the manifest covers exactly the
// non-META-INF entries in the JAR and that every entry's recorded
// SHA-256-Digest matches the actual entry bytes.
func verifyManifestSections(jarPath string, manifest []byte, entries map[string][]byte) ([]manifestSection, error) {
	sections, err := parseManifestSections(manifest)

	if err != nil {
		return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: %w", jarPath, err)
	}

	main := sections[0]

	if _, ok := main.Attrs["MANIFEST-VERSION"]; !ok {
		return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: missing Manifest-Version", jarPath)
	}

	if _, ok := main.Attrs["NAME"]; ok {
		return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: main section must not have a Name", jarPath)
	}

	covered := map[string]bool{}

	for _, sec := range sections[1:] {
		name := sec.Attrs["NAME"]

		if name == "" {
			return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: section without a Name", jarPath)
		}

		if covered[name] {
			return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: duplicate section for %s", jarPath, name)
		}

		covered[name] = true

		data, ok := entries[name]

		if !ok {
			return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: section for %s, which is not in the JAR", jarPath, name)
		}

		want, ok := sec.Attrs["SHA-256-DIGEST"]

		if !ok {
			return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: no SHA-256-Digest for %s", jarPath, name)
		}

		digest, err := decodeDigestValue(want)

		if err != nil {
			return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: %s", jarPath, err)
		}

		sum := sha256.Sum256(data)

		if !bytes.Equal(digest, sum[:]) {
			return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: SHA-256-Digest for %s does not match the entry bytes", jarPath, name)
		}
	}

	for name := range entries {
		if strings.HasPrefix(strings.ToUpper(name), "META-INF/") {
			continue
		}

		if !covered[name] {
			return nil, fmt.Errorf("%s: META-INF/MANIFEST.MF: no section for JAR entry %s", jarPath, name)
		}
	}

	return sections, nil
}

// verifySFSections checks that the signature file's main SHA-256-Digest
// matches the manifest bytes and that each per-entry digest matches the
// corresponding raw manifest section.
func verifySFSections(jarPath, innerName string, sfData, manifest []byte, manifestSections []manifestSection) error {
	sections, err := parseManifestSections(sfData)

	if err != nil {
		return fmt.Errorf("%s: META-INF/*.SF: %w", jarPath, err)
	}

	main := sections[0]

	// Real signers (apksigner, jarsigner) record the manifest digest in
	// the main section as SHA-256-Digest-Manifest; a plain SHA-256-Digest
	// in the main section is the same digest over the whole MANIFEST.MF
	// from other signers. SHA-256-Digest-Manifest-Main-Attributes covers
	// only the main attributes, so it must not be accepted here.
	want, ok := main.Attrs["SHA-256-DIGEST-MANIFEST"]

	if !ok {
		want, ok = main.Attrs["SHA-256-DIGEST"]
	}

	if !ok {
		return fmt.Errorf("%s: META-INF/*.SF: no SHA-256-Digest for the manifest", jarPath)
	}

	digest, err := decodeDigestValue(want)

	if err != nil {
		return fmt.Errorf("%s: META-INF/*.SF: %s", jarPath, err)
	}

	sum := sha256.Sum256(manifest)

	if !bytes.Equal(digest, sum[:]) {
		return fmt.Errorf("%s: META-INF/*.SF: SHA-256-Digest does not match META-INF/MANIFEST.MF", jarPath)
	}

	byName := map[string][]byte{}

	for _, sec := range manifestSections[1:] {
		byName[sec.Attrs["NAME"]] = sec.Raw
	}

	seen := map[string]bool{}

	for _, sec := range sections[1:] {
		name := sec.Attrs["NAME"]

		if name == "" {
			return fmt.Errorf("%s: META-INF/*.SF: section without a Name", jarPath)
		}

		if seen[name] {
			return fmt.Errorf("%s: META-INF/*.SF: duplicate section for %s", jarPath, name)
		}

		seen[name] = true

		raw, ok := byName[name]

		if !ok {
			return fmt.Errorf("%s: META-INF/*.SF: section for %s, which has no manifest section", jarPath, name)
		}

		want, ok := sec.Attrs["SHA-256-DIGEST"]

		if !ok {
			return fmt.Errorf("%s: META-INF/*.SF: no SHA-256-Digest for %s", jarPath, name)
		}

		digest, err := decodeDigestValue(want)

		if err != nil {
			return fmt.Errorf("%s: META-INF/*.SF: %s", jarPath, err)
		}

		sum := sha256.Sum256(raw)

		if !bytes.Equal(digest, sum[:]) {
			return fmt.Errorf("%s: META-INF/*.SF: SHA-256-Digest for %s does not match its manifest section", jarPath, name)
		}
	}

	for name := range byName {
		if !seen[name] {
			return fmt.Errorf("%s: META-INF/*.SF: no section for %s", jarPath, name)
		}
	}

	if !seen[innerName] {
		return fmt.Errorf("%s: META-INF/*.SF: no section for %s", jarPath, innerName)
	}

	return nil
}

// verifySignedJar re-opens a signed JAR and cryptographically verifies it:
// the inner JSON is byte-identical to want, the manifest and .SF digest
// values match the actual bytes, and the PKCS#7 signature block verifies
// against the .SF content using the single embedded certificate. Weak
// MD5/SHA-1 digests are rejected, matching what the F-Droid client
// enforces.
func verifySignedJar(jarPath, innerName string, want []byte) error {
	zr, err := zip.OpenReader(jarPath)

	if err != nil {
		return fmt.Errorf("%s: %w", jarPath, err)
	}

	defer zr.Close()

	entries := map[string][]byte{}

	var manifest, sfData, blockData []byte

	var blockName string

	sfCount, blockCount, manifestCount := 0, 0, 0

	for _, f := range zr.File {
		name := f.Name

		if _, dup := entries[name]; dup {
			return fmt.Errorf("%s: duplicate zip entry %s", jarPath, name)
		}

		data, err := readJarEntry(f)

		if err != nil {
			return fmt.Errorf("%s: %w", jarPath, err)
		}

		entries[name] = data

		upper := strings.ToUpper(name)

		switch {
		case upper == "META-INF/MANIFEST.MF":
			manifestCount++
			manifest = data
		case strings.HasPrefix(upper, "META-INF/") && strings.HasSuffix(upper, ".SF"):
			sfCount++
			sfData = data
		case strings.HasPrefix(upper, "META-INF/") && (strings.HasSuffix(upper, ".RSA") || strings.HasSuffix(upper, ".EC") || strings.HasSuffix(upper, ".DSA")):
			blockCount++
			blockName = name
			blockData = data
		}
	}

	gotData, ok := entries[innerName]

	if !ok {
		return fmt.Errorf("%s: signed JAR is missing %s", jarPath, innerName)
	}

	if !bytes.Equal(gotData, want) {
		return fmt.Errorf("%s: %s inside the signed JAR differs from the file on disk", jarPath, innerName)
	}

	if manifestCount != 1 || sfCount != 1 || blockCount != 1 {
		return fmt.Errorf("%s: expected exactly one MANIFEST.MF, one .SF and one signature block (manifest=%d sf=%d block=%d)", jarPath, manifestCount, sfCount, blockCount)
	}

	if strings.HasSuffix(strings.ToUpper(blockName), ".DSA") {
		return fmt.Errorf("%s: DSA signature blocks are not supported", jarPath)
	}

	if err := checkJarDigests(jarPath, "META-INF/MANIFEST.MF", manifest); err != nil {
		return err
	}

	if err := checkJarDigests(jarPath, "META-INF/*.SF", sfData); err != nil {
		return err
	}

	sections, err := verifyManifestSections(jarPath, manifest, entries)

	if err != nil {
		return err
	}

	if err := verifySFSections(jarPath, innerName, sfData, manifest, sections); err != nil {
		return err
	}

	if err := verifyPKCS7Signature(blockData, sfData); err != nil {
		return fmt.Errorf("%s: signature block %s: %w", jarPath, blockName, err)
	}

	return nil
}

// --- Minimal DER reader for PKCS#7 SignedData verification ---

type derNode struct {
	Class       int
	Constructed bool
	Tag         int
	Content     []byte
	Full        []byte
}

func parseDER(data []byte) (derNode, []byte, error) {
	if len(data) < 2 {
		return derNode{}, nil, fmt.Errorf("truncated DER value")
	}

	b0 := data[0]

	node := derNode{Class: int(b0 >> 6), Constructed: b0&0x20 != 0, Tag: int(b0 & 0x1f)}

	idx := 1

	if node.Tag == 0x1f {
		tag := 0

		for {
			if idx >= len(data) {
				return derNode{}, nil, fmt.Errorf("truncated DER tag")
			}

			c := data[idx]

			idx++

			tag = tag<<7 | int(c&0x7f)

			if c&0x80 == 0 {
				break
			}
		}

		node.Tag = tag
	}

	if idx >= len(data) {
		return derNode{}, nil, fmt.Errorf("truncated DER length")
	}

	lb := data[idx]

	idx++

	var length int

	if lb&0x80 == 0 {
		length = int(lb)
	} else {
		n := int(lb & 0x7f)

		if n == 0 || n > 4 || idx+n > len(data) {
			return derNode{}, nil, fmt.Errorf("invalid DER length")
		}

		for i := 0; i < n; i++ {
			length = length<<8 | int(data[idx])

			idx++
		}
	}

	if idx+length > len(data) {
		return derNode{}, nil, fmt.Errorf("DER value overruns input")
	}

	node.Content = data[idx : idx+length]
	node.Full = data[:idx+length]

	return node, data[idx+length:], nil
}

func parseDERAll(data []byte) ([]derNode, error) {
	var out []derNode

	for len(data) > 0 {
		node, rest, err := parseDER(data)

		if err != nil {
			return nil, err
		}

		out = append(out, node)

		data = rest
	}

	return out, nil
}

func derChildren(node derNode) ([]derNode, error) {
	if !node.Constructed {
		return nil, fmt.Errorf("DER value is not constructed")
	}

	return parseDERAll(node.Content)
}

func decodeOID(content []byte) (asn1.ObjectIdentifier, error) {
	if len(content) == 0 {
		return nil, fmt.Errorf("empty OID")
	}

	first := int(content[0])

	var oid asn1.ObjectIdentifier

	if first >= 80 {
		oid = asn1.ObjectIdentifier{2, first - 80}
	} else {
		oid = asn1.ObjectIdentifier{first / 40, first % 40}
	}

	value := 0

	for _, c := range content[1:] {
		value = value<<7 | int(c&0x7f)

		if c&0x80 == 0 {
			oid = append(oid, value)

			value = 0
		}
	}

	return oid, nil
}

func decodeInteger(content []byte) (*big.Int, error) {
	if len(content) == 0 {
		return nil, fmt.Errorf("empty INTEGER")
	}

	if content[0]&0x80 != 0 {
		return nil, fmt.Errorf("negative INTEGER is not expected here")
	}

	return new(big.Int).SetBytes(content), nil
}

func encodeDERLength(n int) []byte {
	if n < 128 {
		return []byte{byte(n)}
	}

	var tmp [4]byte

	i := len(tmp)

	for n > 0 {
		i--

		tmp[i] = byte(n)

		n >>= 8
	}

	return append([]byte{0x80 | byte(len(tmp)-i)}, tmp[i:]...)
}

var (
	oidSignedData        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidData              = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidSHA256            = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidContentTypeAttr   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	oidMessageDigestAttr = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
	oidRSAEncryption     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidSHA256WithRSA     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}
	oidECDSAWithSHA256   = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}
)

func algorithmOID(node derNode) (asn1.ObjectIdentifier, error) {
	kids, err := derChildren(node)

	if err != nil || len(kids) == 0 || kids[0].Class != 0 || kids[0].Tag != 6 {
		return nil, fmt.Errorf("malformed AlgorithmIdentifier")
	}

	return decodeOID(kids[0].Content)
}

// verifyPKCS7Signature verifies a JAR signature block (PKCS#7 SignedData
// over the .SF file) using only the standard library. JAR signing is
// detached: the SignedData carries no encapsulated content and the .SF
// bytes are bound via the signed attributes instead (or signed directly
// when the SignerInfo has no signed attributes, as apksigner produces).
// It requires exactly one certificate and one signer, a SHA-256 digest,
// and a valid RSA PKCS#1 v1.5 or ECDSA signature.
func verifyPKCS7Signature(block, sfData []byte) error {
	top, rest, err := parseDER(block)

	if err != nil || len(rest) != 0 || top.Class != 0 || top.Tag != 16 {
		return fmt.Errorf("malformed PKCS#7 ContentInfo")
	}

	kids, err := derChildren(top)

	if err != nil || len(kids) != 2 {
		return fmt.Errorf("malformed PKCS#7 ContentInfo")
	}

	if oid, err := decodeOID(kids[0].Content); err != nil || !oid.Equal(oidSignedData) {
		return fmt.Errorf("PKCS#7 content type is not signedData")
	}

	if kids[1].Class != 2 || kids[1].Tag != 0 || !kids[1].Constructed {
		return fmt.Errorf("malformed SignedData wrapper")
	}

	inner, err := parseDERAll(kids[1].Content)

	if err != nil || len(inner) != 1 || inner[0].Class != 0 || inner[0].Tag != 16 {
		return fmt.Errorf("malformed SignedData")
	}

	sd, err := derChildren(inner[0])

	if err != nil || len(sd) < 4 {
		return fmt.Errorf("malformed SignedData")
	}

	// sd[0] version, sd[1] digestAlgorithms, sd[2] encapContentInfo,
	// then optional [0] certificates / [1] crls, then signerInfos.
	encap, err := derChildren(sd[2])

	if err != nil || len(encap) < 1 {
		return fmt.Errorf("malformed encapsulated content")
	}

	if oid, err := decodeOID(encap[0].Content); err != nil || !oid.Equal(oidData) {
		return fmt.Errorf("encapsulated content type is not data")
	}

	// A detached signature (the JAR norm, produced by apksigner and
	// jarsigner) has no [0] content here; the .SF bytes are verified
	// through the signed attributes in verifySignerInfo instead. Only
	// reject a malformed or mismatched encapsulated form.
	if len(encap) > 1 {
		if len(encap) != 2 || encap[1].Class != 2 || encap[1].Tag != 0 {
			return fmt.Errorf("malformed encapsulated content")
		}

		encapKids, err := parseDERAll(encap[1].Content)

		if err != nil || len(encapKids) != 1 || encapKids[0].Class != 0 || encapKids[0].Tag != 4 {
			return fmt.Errorf("encapsulated content is not an OCTET STRING")
		}

		if !bytes.Equal(encapKids[0].Content, sfData) {
			return fmt.Errorf("encapsulated content does not match the .SF file")
		}
	}

	var cert *x509.Certificate

	signerInfos := sd[len(sd)-1]

	for _, n := range sd[3 : len(sd)-1] {
		if n.Class == 2 && n.Tag == 0 {
			certKids, err := parseDERAll(n.Content)

			if err != nil {
				return fmt.Errorf("malformed certificates")
			}

			if len(certKids) != 1 {
				return fmt.Errorf("expected exactly one certificate, got %d", len(certKids))
			}

			if certKids[0].Class != 0 || certKids[0].Tag != 16 {
				return fmt.Errorf("certificate is not a SEQUENCE")
			}

			if cert != nil {
				return fmt.Errorf("expected exactly one certificate set")
			}

			parsed, err := x509.ParseCertificate(certKids[0].Full)

			if err != nil {
				return fmt.Errorf("unparsable certificate: %w", err)
			}

			cert = parsed
		} else if n.Class == 2 && n.Tag == 1 {
			// CRLs are not expected. Ignore.
		} else {
			return fmt.Errorf("unexpected SignedData component")
		}
	}

	if cert == nil {
		return fmt.Errorf("SignedData contains no certificate")
	}

	if signerInfos.Class != 0 || signerInfos.Tag != 17 {
		return fmt.Errorf("malformed signerInfos")
	}

	signers, err := derChildren(signerInfos)

	if err != nil || len(signers) != 1 {
		return fmt.Errorf("expected exactly one signer, got %d", len(signers))
	}

	return verifySignerInfo(signers[0], cert, sfData)
}

func verifySignerInfo(node derNode, cert *x509.Certificate, sfData []byte) error {
	kids, err := derChildren(node)

	if err != nil || len(kids) < 5 {
		return fmt.Errorf("malformed SignerInfo")
	}

	pos := 0

	if kids[pos].Class != 0 || kids[pos].Tag != 2 {
		return fmt.Errorf("SignerInfo is missing its version")
	}

	pos++

	sid := kids[pos]

	pos++

	digestOID, err := algorithmOID(kids[pos])

	if err != nil {
		return err
	}

	pos++

	if !digestOID.Equal(oidSHA256) {
		return fmt.Errorf("signer digest algorithm is not SHA-256")
	}

	// Signed attributes are optional in CMS: apksigner signs JAR
	// signature blocks without them, signing the .SF bytes directly.
	var signedAttrs *derNode

	if pos < len(kids) && kids[pos].Class == 2 && kids[pos].Tag == 0 {
		signedAttrs = &kids[pos]

		pos++
	}

	sigOID, err := algorithmOID(kids[pos])

	if err != nil {
		return err
	}

	pos++

	if pos >= len(kids) || kids[pos].Class != 0 || kids[pos].Tag != 4 {
		return fmt.Errorf("SignerInfo is missing its signature")
	}

	signature := kids[pos].Content

	pos++

	if pos < len(kids) {
		if pos+1 != len(kids) || kids[pos].Class != 2 || kids[pos].Tag != 1 {
			return fmt.Errorf("malformed SignerInfo trailer")
		}
	}

	if sid.Class == 0 && sid.Tag == 16 {
		parts, err := derChildren(sid)

		if err != nil || len(parts) != 2 {
			return fmt.Errorf("malformed issuerAndSerialNumber")
		}

		if !bytes.Equal(parts[0].Full, cert.RawIssuer) {
			return fmt.Errorf("signer issuer does not match the certificate issuer")
		}

		serial, err := decodeInteger(parts[1].Content)

		if err != nil || serial.Cmp(cert.SerialNumber) != 0 {
			return fmt.Errorf("signer serial does not match the certificate serial")
		}
	} else if sid.Class == 2 && sid.Tag == 0 {
		if len(cert.SubjectKeyId) == 0 || !bytes.Equal(sid.Content, cert.SubjectKeyId) {
			return fmt.Errorf("signer subject key identifier does not match the certificate")
		}
	} else {
		return fmt.Errorf("unsupported signer identifier")
	}

	// The bytes the signature covers: the DER re-encoding of the signed
	// attributes when present, or the .SF file itself when they are not.
	var signedBytes []byte

	if signedAttrs != nil {
		attrNodes, err := parseDERAll(signedAttrs.Content)

		if err != nil {
			return fmt.Errorf("malformed signed attributes")
		}

		var contentTypeCount, digestCount int

		sfSum := sha256.Sum256(sfData)

		for _, attr := range attrNodes {
			parts, err := derChildren(attr)

			if err != nil || len(parts) != 2 || parts[1].Class != 0 || parts[1].Tag != 17 {
				return fmt.Errorf("malformed signed attribute")
			}

			attrOID, err := decodeOID(parts[0].Content)

			if err != nil {
				return err
			}

			values, err := derChildren(parts[1])

			if err != nil || len(values) != 1 {
				return fmt.Errorf("signed attribute %v must have exactly one value", attrOID)
			}

			switch {
			case attrOID.Equal(oidContentTypeAttr):
				contentTypeCount++

				if values[0].Class != 0 || values[0].Tag != 6 {
					return fmt.Errorf("contentType attribute is not an OID")
				}

				if oid, err := decodeOID(values[0].Content); err != nil || !oid.Equal(oidSignedData) {
					return fmt.Errorf("contentType attribute is not signedData")
				}
			case attrOID.Equal(oidMessageDigestAttr):
				digestCount++

				if values[0].Class != 0 || values[0].Tag != 4 {
					return fmt.Errorf("messageDigest attribute is not an OCTET STRING")
				}

				if !bytes.Equal(values[0].Content, sfSum[:]) {
					return fmt.Errorf("messageDigest does not match the .SF file")
				}
			}
		}

		if contentTypeCount != 1 || digestCount != 1 {
			return fmt.Errorf("signed attributes must contain exactly one contentType and one messageDigest")
		}

		signedBytes = append([]byte{0x31}, encodeDERLength(len(signedAttrs.Content))...)
		signedBytes = append(signedBytes, signedAttrs.Content...)
	} else {
		signedBytes = sfData
	}

	signedSum := sha256.Sum256(signedBytes)

	switch {
	case sigOID.Equal(oidRSAEncryption) || sigOID.Equal(oidSHA256WithRSA):
		pub, ok := cert.PublicKey.(*rsa.PublicKey)

		if !ok {
			return fmt.Errorf("certificate key is not RSA for an RSA signature")
		}

		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, signedSum[:], signature); err != nil {
			return fmt.Errorf("RSA signature verification failed: %w", err)
		}
	case sigOID.Equal(oidECDSAWithSHA256):
		pub, ok := cert.PublicKey.(*ecdsa.PublicKey)

		if !ok {
			return fmt.Errorf("certificate key is not ECDSA for an ECDSA signature")
		}

		sigNode, rest, err := parseDER(signature)

		if err != nil || len(rest) != 0 || sigNode.Class != 0 || sigNode.Tag != 16 {
			return fmt.Errorf("malformed ECDSA signature")
		}

		parts, err := derChildren(sigNode)

		if err != nil || len(parts) != 2 {
			return fmt.Errorf("malformed ECDSA signature")
		}

		r, err1 := decodeInteger(parts[0].Content)

		s, err2 := decodeInteger(parts[1].Content)

		if err1 != nil || err2 != nil {
			return fmt.Errorf("malformed ECDSA signature integers")
		}

		if !ecdsa.Verify(pub, signedSum[:], r, s) {
			return fmt.Errorf("ECDSA signature verification failed")
		}
	default:
		return fmt.Errorf("unsupported signature algorithm")
	}

	return nil
}
