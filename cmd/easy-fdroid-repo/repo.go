package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AddOptions configures a repository update ("easy-fdroid-repo add").
type AddOptions struct {
	RepoDir   string
	Address   string
	APKPath   string
	Metadata  string
	IconPath  string
	KeyPath   string
	CertPath  string
	APKSigner string
	AAPT2     string
	// Keep is the number of newest versions to keep in the index (and on
	// disk). 0 keeps every version.
	Keep int
	// Timestamp overrides the index timestamp (unix milliseconds); 0 uses the
	// current time. Useful for reproducible builds and tests.
	Timestamp int64
	// Out receives the human-readable summary (nil discards it).
	Out io.Writer
}

// Add adds or updates an APK in the repository directory at opts.RepoDir.
// The directory is created when missing. An existing index-v2.json is read so
// earlier versions are preserved (subject to opts.Keep).
func Add(opts AddOptions) error {
	out := opts.Out

	if out == nil {
		out = io.Discard
	}

	if err := opts.validate(); err != nil {
		return err
	}

	// Fail before touching the repository if the signing material is
	// missing: signing only happens after all the index files are built.
	for _, f := range []struct {
		name  string
		path  string
		isKey bool
	}{
		{"--key", opts.KeyPath, true},
		{"--cert", opts.CertPath, false},
	} {
		st, err := os.Stat(f.path)

		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}

		if st.IsDir() {
			return fmt.Errorf("%s: %s is a directory", f.name, f.path)
		}

		if f.isKey && st.Mode().Perm()&0o077 != 0 {
			return fmt.Errorf("%s: %s is accessible by group or others (mode %v); private keys must be mode 0600 or stricter", f.name, f.path, st.Mode().Perm())
		}
	}

	apkSignerBin, aapt2Bin, err := resolveTools(opts.APKSigner, opts.AAPT2)

	if err != nil {
		return err
	}

	info, err := ReadAPKInfo(opts.APKPath, aapt2Bin, apkSignerBin)

	if err != nil {
		return err
	}

	meta, err := LoadMetadata(opts.Metadata)

	if err != nil {
		return err
	}

	pkg := meta.PackageName

	if pkg == "" {
		pkg = info.PackageName
	} else if pkg != info.PackageName {
		return fmt.Errorf("metadata packageName %q does not match the APK package %q", pkg, info.PackageName)
	}

	iconData, err := os.ReadFile(opts.IconPath)

	if err != nil {
		return fmt.Errorf("icon: %w", err)
	}

	if !bytes.HasPrefix(iconData, []byte("\x89PNG\r\n\x1a\n")) {
		return fmt.Errorf("icon %s is not a PNG file", opts.IconPath)
	}

	// Decode the whole image, not just the IHDR: DecodeConfig alone
	// accepts a truncated file that has a valid header but no pixel data.
	if _, err := png.Decode(bytes.NewReader(iconData)); err != nil {
		return fmt.Errorf("icon %s is not a valid PNG file", opts.IconPath)
	}

	iconName := pkg + ".png"
	iconSHA := sha256Hex(iconData)
	iconSize := int64(len(iconData))

	repoDir := filepath.Clean(opts.RepoDir)

	// Serialize concurrent adds to the same repository directory.
	unlock, err := acquireRepoLock(repoDir)

	if err != nil {
		return err
	}

	defer unlock()

	state, err := loadRepoState(repoDir, pkg)

	if err != nil {
		return err
	}

	apkName := filepath.Base(opts.APKPath)

	// Version codes must increase, and a file name must not be reused for
	// a different APK: versions are keyed by hash, but the file on disk is
	// shared by name, so reuse would leave older index entries pointing at
	// bytes that no longer match their recorded hash.
	var oldNames []string

	for _, v := range state.versions {
		if baseName(v.File.Name) == apkName && v.File.SHA256 != info.SHA256 {
			return fmt.Errorf("APK file name %q is already used by a different version in the repository (sha256 %s). Use a distinct file name for the new APK", apkName, v.File.SHA256)
		}

		if v.Manifest.VersionCode > info.VersionCode {
			return fmt.Errorf("versionCode %d is not greater than existing versionCode %d (%s). VersionCode must increase", info.VersionCode, v.Manifest.VersionCode, v.File.Name)
		}

		if v.Manifest.VersionCode == info.VersionCode && v.File.SHA256 != info.SHA256 {
			return fmt.Errorf("versionCode %d already exists with a different APK (sha256 %s). VersionCode must increase", info.VersionCode, v.File.SHA256)
		}

		if v.File.SHA256 == info.SHA256 && baseName(v.File.Name) != apkName {
			oldNames = append(oldNames, baseName(v.File.Name))
		}

		if v.Manifest.Signer != nil && len(v.Manifest.Signer.SHA256) > 0 && len(info.Signers) > 0 &&
			!signerSetsEqual(v.Manifest.Signer.SHA256, info.Signers) {
			return fmt.Errorf("APK signer changed: existing version %s (%s) was signed by %s, new APK is signed by %s. The APK signing key must stay the same across updates", v.File.Name, v.Manifest.VersionName, strings.Join(v.Manifest.Signer.SHA256, ", "), strings.Join(info.Signers, ", "))
		}
	}

	timestamp := opts.Timestamp

	if timestamp == 0 {
		timestamp = time.Now().UnixMilli()
	}

	const maxTimestamp = int64(1<<63 - 1)

	if timestamp >= maxTimestamp || state.timestamp >= maxTimestamp {
		return fmt.Errorf("index timestamp %d would overflow when bumped above previous timestamp %d", timestamp, state.timestamp)
	}

	// The client ignores an index whose entry timestamp is not newer than
	// the one it already has.
	if timestamp <= state.timestamp {
		timestamp = state.timestamp + 1
	}

	added := state.metadataAdded

	if added == 0 {
		added = timestamp
	}

	versions := make(map[string]versionV2, len(state.versions)+1)

	for k, v := range state.versions {
		versions[k] = v
	}

	versions[info.SHA256] = newVersionV2(info, apkName, timestamp)

	var pruned []versionV2

	if opts.Keep > 0 {
		sorted := sortedVersions(versions)

		if len(sorted) > opts.Keep {
			pruned = sorted[opts.Keep:]

			for _, v := range pruned {
				delete(versions, v.File.SHA256)
			}
		}
	}

	// Build the complete new repository state in a staging directory
	// inside repoDir, including signing and verifying both JARs. Only
	// when every step has succeeded are the staged files renamed over
	// the live ones, so a signing failure leaves the previous, working
	// repository untouched. Staging inside repoDir keeps every rename
	// on the same filesystem.
	staging, err := os.MkdirTemp(repoDir, ".easy-fdroid-repo-*")

	if err != nil {
		return err
	}

	defer os.RemoveAll(staging)

	stagedAPK := filepath.Join(staging, apkName)

	if n, hash, err := copyFileAtomic(opts.APKPath, stagedAPK, 0o644); err != nil {
		return fmt.Errorf("copy APK: %w", err)
	} else if n != info.Size || hash != info.SHA256 {
		return fmt.Errorf("APK changed while copying (%d bytes, sha256 %s, want %d bytes, sha256 %s). Retry", n, hash, info.Size, info.SHA256)
	}

	stagedIcon := filepath.Join(staging, "icons", iconName)

	if err := writeFileAtomic(stagedIcon, iconData, 0o644); err != nil {
		return fmt.Errorf("write icon: %w", err)
	}

	address := strings.TrimRight(opts.Address, "/")

	index2 := buildIndexV2(meta, address, pkg, iconName, iconSHA, iconSize, added, timestamp, versions)
	index2Bytes, err := marshalJSON(index2)
	
	if err != nil {
		return err
	}

	if err := writeFileAtomic(filepath.Join(staging, "index-v2.json"), index2Bytes, 0o644); err != nil {
		return err
	}

	index1, err := buildIndexV1(meta, address, pkg, iconName, added, timestamp, versions)
	
	if err != nil {
		return err
	}
	
	index1Bytes, err := marshalJSON(index1)
	
	if err != nil {
		return err
	}

	if err := writeFileAtomic(filepath.Join(staging, "index-v1.json"), index1Bytes, 0o644); err != nil {
		return err
	}

	entry := entryJSON{
		Timestamp: timestamp,
		Version:   metadataVersion,
		Index: entryIndex{
			Name:        "/index-v2.json",
			SHA256:      sha256Hex(index2Bytes),
			Size:        int64(len(index2Bytes)),
			NumPackages: 1,
		},
		Diffs: map[string]fileRef{},
	}

	entryBytes, err := marshalJSON(entry)
	
	if err != nil {
		return err
	}

	if err := writeFileAtomic(filepath.Join(staging, "entry.json"), entryBytes, 0o644); err != nil {
		return err
	}

	jars := []struct {
		jarPath   string
		innerName string
		data      []byte
	}{
		{"entry.jar", "entry.json", entryBytes},
		{"index-v1.jar", "index-v1.json", index1Bytes},
	}

	for _, j := range jars {
		jarPath := filepath.Join(staging, j.jarPath)

		if err := writeUnsignedJar(jarPath, j.innerName, j.data); err != nil {
			return err
		}

		if err := signJar(apkSignerBin, jarPath, opts.KeyPath, opts.CertPath); err != nil {
			return err
		}

		if err := verifySignedJar(jarPath, j.innerName, j.data); err != nil {
			return err
		}
	}

	// Commit: rename every staged file over its live counterpart. A
	// multi-file rename cannot be made fully atomic, but live files are
	// backed up first so a rename error rolls the repository back to
	// its previous, working state instead of leaving a torn mixture.
	if err := os.MkdirAll(filepath.Join(repoDir, "icons"), 0o755); err != nil {
		return err
	}

	commit := []struct {
		src string
		dst string
	}{
		{stagedAPK, filepath.Join(repoDir, apkName)},
		{stagedIcon, filepath.Join(repoDir, "icons", iconName)},
		{filepath.Join(staging, "index-v2.json"), filepath.Join(repoDir, "index-v2.json")},
		{filepath.Join(staging, "index-v1.json"), filepath.Join(repoDir, "index-v1.json")},
		{filepath.Join(staging, "entry.json"), filepath.Join(repoDir, "entry.json")},
		{filepath.Join(staging, "entry.jar"), filepath.Join(repoDir, "entry.jar")},
		{filepath.Join(staging, "index-v1.jar"), filepath.Join(repoDir, "index-v1.jar")},
	}

	if err := commitStagedFiles(staging, commit); err != nil {
		return err
	}

	// Delete APK files of versions that were pruned from the index. Only
	// plain file names inside the repo directory are removed.
	for _, v := range pruned {
		name := baseName(v.File.Name)

		if name == "" || name == apkName || !strings.HasSuffix(strings.ToLower(name), ".apk") {
			continue
		}

		path := filepath.Join(repoDir, name)

		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove pruned APK %s: %w", name, err)
		}

		fmt.Fprintf(out, "pruned: %s (versionCode %d)\n", name, v.Manifest.VersionCode)
	}

	// A re-added APK under a new file name supersedes its old file.
	for _, name := range oldNames {
		if name == "" || name == apkName || !strings.HasSuffix(strings.ToLower(name), ".apk") {
			continue
		}

		if err := os.Remove(filepath.Join(repoDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove superseded APK %s: %w", name, err)
		}
	}

	fmt.Fprintf(out, "F-Droid repository updated: %s\n", repoDir)
	fmt.Fprintf(out, "  package:  %s\n", pkg)
	fmt.Fprintf(out, "  version:  %s (versionCode %d)\n", info.VersionName, info.VersionCode)
	fmt.Fprintf(out, "  apk:      %s (%d bytes, sha256 %s)\n", apkName, info.Size, info.SHA256)
	fmt.Fprintf(out, "  signer:   %s\n", strings.Join(info.Signers, ", "))
	fmt.Fprintf(out, "  address:  %s\n", address)
	fmt.Fprintf(out, "  versions: %d\n", len(versions))

	return nil
}

func (o *AddOptions) validate() error {
	required := []struct {
		name  string
		value string
	}{
		{"--repo-dir", o.RepoDir},
		{"--address", o.Address},
		{"--apk", o.APKPath},
		{"--metadata", o.Metadata},
		{"--icon", o.IconPath},
		{"--key", o.KeyPath},
		{"--cert", o.CertPath},
	}

	for _, r := range required {
		if strings.TrimSpace(r.value) == "" {
			return usageError{fmt.Errorf("%s is required", r.name)}
		}
	}

	if o.Keep < 0 {
		return usageError{fmt.Errorf("--keep must not be negative")}
	}

	if o.Timestamp < 0 {
		return usageError{fmt.Errorf("--timestamp must not be negative")}
	}

	if !strings.HasSuffix(strings.ToLower(o.APKPath), ".apk") {
		return usageError{fmt.Errorf("--apk must name a .apk file, got %q", o.APKPath)}
	}

	u, err := url.Parse(o.Address)

	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("--address must be an http(s) URL, got %q", o.Address)
	}

	if u.User != nil {
		return fmt.Errorf("--address must not contain user info, got %q", o.Address)
	}

	if u.Scheme == "http" {
		host := u.Hostname()

		if host != "localhost" && host != "127.0.0.1" && host != "::1" && !strings.HasSuffix(host, ".onion") {
			return fmt.Errorf("--address must use https for remote hosts, got %q", o.Address)
		}
	}

	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("--address must not contain a query or fragment, got %q", o.Address)
	}

	return nil
}

// repoState is what is carried over from an existing index-v2.json.
type repoState struct {
	versions      map[string]versionV2
	metadataAdded int64
	timestamp     int64
}

func isLowerHex(s string) bool {
	if len(s) == 0 {
		return false
	}

	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}

	return true
}

func signerSetsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	seen := map[string]int{}

	for _, s := range a {
		seen[s]++
	}

	for _, s := range b {
		if seen[s] == 0 {
			return false
		}

		seen[s]--
	}

	return true
}

func validatePreservedVersion(repoDir, sha string, v versionV2) error {
	if len(sha) != 64 || !isLowerHex(sha) || v.File.SHA256 != sha {
		return fmt.Errorf("preserved version has an invalid file SHA-256 %q (key %q)", v.File.SHA256, sha)
	}

	if !strings.HasPrefix(v.File.Name, "/") || strings.Contains(v.File.Name[1:], "/") ||
		!strings.HasSuffix(strings.ToLower(v.File.Name), ".apk") {
		return fmt.Errorf("preserved version %s has an invalid file name %q", sha, v.File.Name)
	}

	if v.File.Size <= 0 {
		return fmt.Errorf("preserved version %s has an invalid file size %d", sha, v.File.Size)
	}

	if v.Manifest.VersionCode <= 0 || v.Manifest.VersionName == "" {
		return fmt.Errorf("preserved version %s has an invalid manifest (versionCode %d, versionName %q)", sha, v.Manifest.VersionCode, v.Manifest.VersionName)
	}

	if v.Manifest.Signer == nil || len(v.Manifest.Signer.SHA256) == 0 {
		return fmt.Errorf("preserved version %s has no signer information", sha)
	}

	for _, s := range v.Manifest.Signer.SHA256 {
		if len(s) != 64 || !isLowerHex(s) {
			return fmt.Errorf("preserved version %s has an invalid signer SHA-256 %q", sha, s)
		}
	}

	size, hash, err := fileSizeAndSHA256(filepath.Join(repoDir, baseName(v.File.Name)))

	if err != nil {
		return fmt.Errorf("preserved version %s: APK file %s is missing or unreadable: %w", sha, v.File.Name, err)
	}

	if size != v.File.Size || hash != v.File.SHA256 {
		return fmt.Errorf("preserved version %s: APK file %s on disk (%d bytes, sha256 %s) does not match the recorded index entry (%d bytes, sha256 %s). Refusing to re-sign a tampered index", sha, v.File.Name, size, hash, v.File.Size, v.File.SHA256)
	}

	return nil
}

func loadRepoState(repoDir, pkg string) (repoState, error) {
	state := repoState{versions: map[string]versionV2{}}

	// The entry timestamp is what the client compares against. Read it
	// independently of index-v2.json so a missing index cannot let a new
	// index regress below a previously published entry.
	entryPath := filepath.Join(repoDir, "entry.json")
	
	if entryData, err := os.ReadFile(entryPath); err == nil {
		var entry entryJSON

		if err := json.Unmarshal(entryData, &entry); err != nil {
			return state, fmt.Errorf("%s: %w", entryPath, err)
		}

		if entry.Timestamp < 0 {
			return state, fmt.Errorf("%s: invalid negative timestamp %d", entryPath, entry.Timestamp)
		}

		state.timestamp = entry.Timestamp
	} else if !errors.Is(err, os.ErrNotExist) {
		return state, err
	}

	path := filepath.Join(repoDir, "index-v2.json")

	data, err := os.ReadFile(path)

	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	} else if err != nil {
		return state, err
	}

	var idx indexV2

	if err := json.Unmarshal(data, &idx); err != nil {
		return state, fmt.Errorf("%s: %w", path, err)
	}

	for name := range idx.Packages {
		if name != pkg {
			return state, fmt.Errorf("%s: repository directory already contains package %q. One repository directory hosts a single app (use a separate --repo-dir)", path, name)
		}
	}

	if idx.Repo.Timestamp > state.timestamp {
		state.timestamp = idx.Repo.Timestamp
	}

	if p, ok := idx.Packages[pkg]; ok {
		state.metadataAdded = p.Metadata.Added

		for sha, v := range p.Versions {
			if err := validatePreservedVersion(repoDir, sha, v); err != nil {
				return state, fmt.Errorf("%s: %w", path, err)
			}

			state.versions[sha] = v
		}
	}

	return state, nil
}

// commitStagedFiles renames staged files over their live counterparts,
// backing up any existing live files first so a rename failure can roll
// back to the previous repository state.
func commitStagedFiles(staging string, files []struct{ src, dst string }) error {
	backupDir := filepath.Join(staging, ".backup")

	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return err
	}

	backups := make([]string, len(files))

	for i, f := range files {
		st, err := os.Stat(f.dst)

		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}

			return err
		}

		if st.IsDir() {
			return fmt.Errorf("install %s: destination is a directory", filepath.Base(f.dst))
		}

		backups[i] = filepath.Join(backupDir, fmt.Sprintf("%d-%s", i, filepath.Base(f.dst)))

		if _, _, err := copyFileAtomic(f.dst, backups[i], 0o644); err != nil {
			return fmt.Errorf("back up %s: %w", filepath.Base(f.dst), err)
		}
	}

	installed := []int{}

	for i, f := range files {
		if err := os.Rename(f.src, f.dst); err != nil {
			for _, j := range installed {
				if backups[j] != "" {
					_ = os.Rename(backups[j], files[j].dst)
				} else {
					_ = os.Remove(files[j].dst)
				}
			}

			return fmt.Errorf("install %s: %w", filepath.Base(f.dst), err)
		}

		installed = append(installed, i)
	}

	for _, f := range files {
		syncDir(filepath.Dir(f.dst))
	}

	return nil
}

func marshalJSON(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	
	if err != nil {
		return nil, err
	}

	return append(data, '\n'), nil
}
