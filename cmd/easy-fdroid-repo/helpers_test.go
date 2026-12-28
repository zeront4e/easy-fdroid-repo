package main

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperProcess is not a real test: it makes the test binary behave like
// aapt2 / apksigner so the tests can run without the Android SDK toolchain.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER") != "1" {
		return
	}

	args := os.Args

	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}

	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "helper: missing arguments")

		os.Exit(2)
	}

	switch args[0] {
	case "aapt2":
		// dump badging <apk>
		apk := args[len(args)-1]

		data, err := os.ReadFile(apk + ".badging")

		if err != nil {
			fmt.Fprintln(os.Stderr, err)

			os.Exit(1)
		}

		os.Stdout.Write(data)
		os.Exit(0)

	case "apksigner":
		switch args[1] {
		case "verify":
			apk := args[len(args)-1]

			data, err := os.ReadFile(apk + ".signer")

			if err != nil {
				fmt.Fprintln(os.Stderr, err)

				os.Exit(1)
			}

			fmt.Printf("Signer #1 certificate DN: CN=test\n")
			fmt.Printf("Signer #1 certificate SHA-256 digest: %s\n", strings.TrimSpace(string(data)))
			fmt.Printf("Signer #1 certificate SHA-1 digest: 0000000000000000000000000000000000000000\n")

			os.Exit(0)

		case "sign":
			jar := args[len(args)-1]

			if err := fakeSignJar(jar); err != nil {
				fmt.Fprintln(os.Stderr, err)

				os.Exit(1)
			}

			os.Exit(0)
		}
	}

	fmt.Fprintf(os.Stderr, "helper: unexpected command %v\n", args)
	os.Exit(2)
}

// fakeSignJar adds JAR signature entries to the zip at path. The manifest
// and .SF carry real base64 SHA-256 digests and the .RSA block is a real
// PKCS#7 SignedData signature over the .SF, so verifySignedJar's full
// cryptographic verification passes.
func fakeSignJar(path string) error {
	zr, err := zip.OpenReader(path)

	if err != nil {
		return err
	}

	type entry struct {
		name string
		data []byte
	}

	var entries []entry

	for _, f := range zr.File {
		rc, err := f.Open()

		if err != nil {
			zr.Close()

			return err
		}

		data, err := io.ReadAll(rc)

		rc.Close()

		if err != nil {
			zr.Close()

			return err
		}

		entries = append(entries, entry{name: f.Name, data: data})
	}

	zr.Close()

	// Build a manifest with a real SHA-256 digest per original entry, and
	// an .SF whose digests cover the manifest and each manifest section.

	var manifest strings.Builder

	manifest.WriteString("Manifest-Version: 1.0\nCreated-By: fake\n\n")

	var sectionRaws []string

	for _, e := range entries {
		sum := sha256.Sum256([]byte(e.data))

		sec := fmt.Sprintf("Name: %s\nSHA-256-Digest: %s\n\n", e.name, base64.StdEncoding.EncodeToString(sum[:]))

		sectionRaws = append(sectionRaws, sec)

		manifest.WriteString(sec)
	}

	manifestBytes := []byte(manifest.String())

	manifestSum := sha256.Sum256(manifestBytes)

	var sf strings.Builder

	sf.WriteString(fmt.Sprintf("Signature-Version: 1.0\nCreated-By: fake\nSHA-256-Digest: %s\n\n", base64.StdEncoding.EncodeToString(manifestSum[:])))

	for i, e := range entries {
		sum := sha256.Sum256([]byte(sectionRaws[i]))

		fmt.Fprintf(&sf, "Name: %s\nSHA-256-Digest: %s\n\n", e.name, base64.StdEncoding.EncodeToString(sum[:]))
	}

	sfBytes := []byte(sf.String())

	sigBlock, err := fakePKCS7Sign(sfBytes)

	if err != nil {
		return err
	}

	entries = append(entries,
		entry{"META-INF/MANIFEST.MF", manifestBytes},
		entry{"META-INF/CERT.SF", sfBytes},
		entry{"META-INF/CERT.RSA", sigBlock},
	)

	out, err := os.Create(path)

	if err != nil {
		return err
	}

	zw := zip.NewWriter(out)

	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate})

		if err != nil {
			out.Close()

			return err
		}

		if _, err := w.Write(e.data); err != nil {
			out.Close()

			return err
		}
	}

	if err := zw.Close(); err != nil {
		out.Close()

		return err
	}

	return out.Close()
}

// --- Minimal DER encoder for building a test PKCS#7 SignedData ---

func testDerLen(n int) []byte {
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

func testDer(tag byte, content []byte) []byte {
	out := []byte{tag}

	out = append(out, testDerLen(len(content))...)

	return append(out, content...)
}

func testDerSeq(parts ...[]byte) []byte {
	var content []byte

	for _, p := range parts {
		content = append(content, p...)
	}

	return testDer(0x30, content)
}

func testDerSet(parts ...[]byte) []byte {
	var content []byte

	for _, p := range parts {
		content = append(content, p...)
	}

	return testDer(0x31, content)
}

func testDerOID(oid asn1.ObjectIdentifier) []byte {
	var content []byte

	if oid[0] == 2 {
		content = append(content, byte(80+oid[1]))
	} else {
		content = append(content, byte(oid[0]*40+oid[1]))
	}

	for _, v := range oid[2:] {
		// Base-128, most significant group first.
		var groups []byte

		groups = append(groups, byte(v&0x7f))

		v >>= 7

		for v > 0 {
			groups = append([]byte{byte(v&0x7f) | 0x80}, groups...)

			v >>= 7
		}

		content = append(content, groups...)
	}

	return testDer(0x06, content)
}

func testDerInt(n *big.Int) []byte {
	b := n.Bytes()

	if len(b) > 0 && b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}

	return testDer(0x02, b)
}

func testDerOctetString(b []byte) []byte { return testDer(0x04, b) }

func testDerAlgID(oid asn1.ObjectIdentifier) []byte {
	return testDerSeq(testDerOID(oid), []byte{0x05, 0x00})
}

func testDerAttr(oid asn1.ObjectIdentifier, value []byte) []byte {
	return testDerSeq(testDerOID(oid), testDerSet(value))
}

func fakePKCS7Sign(sfBytes []byte) ([]byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)

	if err != nil {
		return nil, err
	}

	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fake"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)

	if err != nil {
		return nil, err
	}

	cert, err := x509.ParseCertificate(certDER)

	if err != nil {
		return nil, err
	}

	oidSHA256 := asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSignedData := asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidData := asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidRSA := asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidContentType := asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	oidMessageDigest := asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}

	sfSum := sha256.Sum256(sfBytes)
	
	var attrsContent []byte
	
	attrsContent = append(attrsContent, testDerAttr(oidContentType, testDerOID(oidSignedData))...)
	attrsContent = append(attrsContent, testDerAttr(oidMessageDigest, testDerOctetString(sfSum[:]))...)
	
	signingDER := testDerSet(attrsContent)
	
	attrsSum := sha256.Sum256(signingDER)
	
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, attrsSum[:])
	
	if err != nil {
		return nil, err
	}

	sid := testDerSeq(cert.RawIssuer, testDerInt(cert.SerialNumber))
	
	signerInfo := testDerSeq(
		testDerInt(big.NewInt(1)),
		sid,
		testDerAlgID(oidSHA256),
		testDer(0xa0, attrsContent),
		testDerAlgID(oidRSA),
		testDerOctetString(sig),
	)
	
	encap := testDerSeq(testDerOID(oidData), testDer(0xa0, testDerOctetString(sfBytes)))
	
	signedData := testDerSeq(
		testDerInt(big.NewInt(1)),
		testDerSet(testDerAlgID(oidSHA256)),
		encap,
		testDer(0xa0, certDER),
		testDerSet(signerInfo),
	)
	
	return testDerSeq(testDerOID(oidSignedData), testDer(0xa0, signedData)), nil
}

// fakeTools writes executable shell wrappers for aapt2 and apksigner that
// call back into TestHelperProcess.
func fakeTools(t *testing.T) (aapt2, apksigner string) {
	t.Helper()

	dir := t.TempDir()
	
	t.Setenv("TEST_BIN", os.Args[0])

	script := func(name string) string {
		path := filepath.Join(dir, name)

		body := "#!/bin/sh\nGO_WANT_HELPER=1 exec \"$TEST_BIN\" -test.run='^TestHelperProcess$' -- " + name + " \"$@\"\n"

		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatalf("write fake %s: %v", name, err)
		}

		return path
	}

	return script("aapt2"), script("apksigner")
}

// fixtureAPK writes an APK stand-in plus its badging output and signer digest
// sidecars used by the fake tools.
func fixtureAPK(t *testing.T, dir, name string, versionCode int, versionName, content, signer string) string {
	t.Helper()

	apk := filepath.Join(dir, name)

	if err := os.WriteFile(apk, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture apk: %v", err)
	}

	badging := fmt.Sprintf(`package: name='io.example.app' versionCode='%d' versionName='%s' platformBuildVersionName='14'
sdkVersion:'23'
targetSdkVersion:'35'
application-label:'Example'
uses-permission: name='android.permission.INTERNET'
uses-permission: name='android.permission.WRITE_EXTERNAL_STORAGE' maxSdkVersion='28'
uses-permission-sdk-23: name='android.permission.ACCESS_FINE_LOCATION'
  uses-feature: name='android.hardware.camera'
  uses-implied-feature: name='android.hardware.camera' reason='default feature for all apps'
native-code: 'arm64-v8a' 'armeabi-v7a'
`, versionCode, versionName)

	if err := os.WriteFile(apk+".badging", []byte(badging), 0o644); err != nil {
		t.Fatalf("write fixture badging: %v", err)
	}

	if err := os.WriteFile(apk+".signer", []byte(signer), 0o644); err != nil {
		t.Fatalf("write fixture signer: %v", err)
	}

	return apk
}

const testSigner = "7406e14b77b33749bdd9a52204f99c25ba1e88563a75ebf9c9f4c853e6973846"

func writeFile(t *testing.T, path, content string) string {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	return path
}

func readJSONFile(t *testing.T, path string, v any) []byte {
	t.Helper()

	data, err := os.ReadFile(path)

	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	return data
}

func writeTestMetadata(t *testing.T, dir, content string) string {
	t.Helper()

	return writeFile(t, filepath.Join(dir, "metadata.json"), content)
}

func writeTestIcon(t *testing.T, dir string) string {
	t.Helper()

	var buf bytes.Buffer
	
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test icon: %v", err)
	}

	return writeFile(t, filepath.Join(dir, "icon.png"), buf.String())
}

func writeKeyFile(t *testing.T, path, content string) string {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	return path
}

func addOptions(t *testing.T, repoDir, apk, metadata, icon, aapt2, apksigner string) AddOptions {
	t.Helper()

	return AddOptions{
		RepoDir:   repoDir,
		Address:   "https://example.github.io/app/fdroid/repo",
		APKPath:   apk,
		Metadata:  metadata,
		IconPath:  icon,
		KeyPath:   writeKeyFile(t, filepath.Join(t.TempDir(), "repo-key.pk8"), "key"),
		CertPath:  writeFile(t, filepath.Join(t.TempDir(), "repo-cert.pem"), "cert"),
		APKSigner: apksigner,
		AAPT2:     aapt2,
	}
}
