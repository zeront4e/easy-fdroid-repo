package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zeront4e/easy-fdroid-repo/internal/version"
)

const testMetadataJSON = `{
  "packageName": "io.example.app",
  "name": "Example",
  "summary": "An example app",
  "description": "A longer description.",
  "license": "MIT",
  "sourceCode": "https://example.com/src",
  "issueTracker": "https://example.com/issues",
  "categories": ["Internet"],
  "authorName": "Example Author",
  "repoName": "Example repo",
  "repoDescription": "Example builds"
}`

func jarEntries(t *testing.T, path string) map[string][]byte {
	t.Helper()

	zr, err := zip.OpenReader(path)

	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}

	defer zr.Close()

	out := map[string][]byte{}

	for _, f := range zr.File {
		rc, err := f.Open()

		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}

		data, err := io.ReadAll(rc)

		rc.Close()

		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}

		out[f.Name] = data
	}

	return out
}

func mustStat(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be absent, got err=%v", path, err)
	}
}

func TestAddCreatesRepository(t *testing.T) {
	tmp := t.TempDir()

	aapt2, apksigner := fakeTools(t)

	apkContent := "fake apk v1 bytes"

	apk := fixtureAPK(t, tmp, "example-v1.apk", 1, "1.0.0", apkContent, testSigner)

	metadata := writeTestMetadata(t, tmp, testMetadataJSON)

	icon := writeTestIcon(t, tmp)

	repoDir := filepath.Join(tmp, "repo")

	opts := addOptions(t, repoDir, apk, metadata, icon, aapt2, apksigner)
	opts.Timestamp = 1000

	var out bytes.Buffer

	opts.Out = &out

	if err := Add(opts); err != nil {
		t.Fatalf("Add: %v", err)
	}

	for _, name := range []string{
		"index-v2.json", "index-v1.json", "entry.json", "entry.jar", "index-v1.jar",
		"example-v1.apk", filepath.Join("icons", "io.example.app.png"),
	} {
		mustStat(t, filepath.Join(repoDir, name))
	}

	if !strings.Contains(out.String(), "F-Droid repository updated") {
		t.Errorf("summary missing: %q", out.String())
	}

	var idx indexV2

	index2Bytes := readJSONFile(t, filepath.Join(repoDir, "index-v2.json"), &idx)

	if idx.Repo.Address != "https://example.github.io/app/fdroid/repo" {
		t.Errorf("repo address = %q", idx.Repo.Address)
	}

	if idx.Repo.Timestamp != 1000 {
		t.Errorf("repo timestamp = %d", idx.Repo.Timestamp)
	}

	if idx.Repo.Name[defaultLocale] != "Example repo" || idx.Repo.Description[defaultLocale] != "Example builds" {
		t.Errorf("repo name/description = %v / %v", idx.Repo.Name, idx.Repo.Description)
	}

	if got := idx.Repo.Icon[defaultLocale]; got.Name != "/icons/io.example.app.png" || got.SHA256 == "" || got.Size == 0 {
		t.Errorf("repo icon = %+v", got)
	}

	pkg, ok := idx.Packages["io.example.app"]

	if !ok || len(idx.Packages) != 1 {
		t.Fatalf("packages = %v", idx.Packages)
	}

	meta := pkg.Metadata

	if meta.Name[defaultLocale] != "Example" || meta.Summary[defaultLocale] != "An example app" ||
		meta.Description[defaultLocale] != "A longer description." {

		t.Errorf("metadata texts = %+v", meta)
	}

	if meta.Added != 1000 || meta.LastUpdated != 1000 {
		t.Errorf("metadata timestamps = %d / %d", meta.Added, meta.LastUpdated)
	}

	if meta.License != "MIT" || meta.SourceCode != "https://example.com/src" || meta.IssueTracker != "https://example.com/issues" {
		t.Errorf("metadata fields = %+v", meta)
	}

	if meta.PreferredSigner != testSigner {
		t.Errorf("preferredSigner = %q", meta.PreferredSigner)
	}

	if len(meta.Categories) != 1 || meta.Categories[0] != "Internet" {
		t.Errorf("categories = %v", meta.Categories)
	}

	if got := meta.Icon[defaultLocale]; got.Name != "/icons/io.example.app.png" || got.SHA256 == "" || got.Size == 0 {
		t.Errorf("metadata icon = %+v", got)
	}

	apkSHA := sha256Hex([]byte(apkContent))

	ver, ok := pkg.Versions[apkSHA]

	if !ok || len(pkg.Versions) != 1 {
		t.Fatalf("versions = %v (want key %s)", pkg.Versions, apkSHA)
	}

	if ver.File.Name != "/example-v1.apk" || ver.File.SHA256 != apkSHA || ver.File.Size != int64(len(apkContent)) {
		t.Errorf("version file = %+v", ver.File)
	}

	if ver.Added != 1000 {
		t.Errorf("version added = %d", ver.Added)
	}

	m := ver.Manifest

	if m.VersionCode != 1 || m.VersionName != "1.0.0" {
		t.Errorf("version = %d %q", m.VersionCode, m.VersionName)
	}

	if m.UsesSdk == nil || m.UsesSdk.MinSDKVersion != 23 || m.UsesSdk.TargetSDKVersion != 35 {
		t.Errorf("usesSdk = %+v", m.UsesSdk)
	}

	if m.Signer == nil || len(m.Signer.SHA256) != 1 || m.Signer.SHA256[0] != testSigner || m.Signer.HasMultipleSigners {
		t.Errorf("signer = %+v", m.Signer)
	}

	if strings.Join(m.NativeCode, ",") != "arm64-v8a,armeabi-v7a" {
		t.Errorf("nativecode = %v", m.NativeCode)
	}

	if len(m.UsesPermission) != 2 || m.UsesPermission[0].Name != "android.permission.INTERNET" ||
		m.UsesPermission[0].MaxSDKVersion != nil ||

		m.UsesPermission[1].Name != "android.permission.WRITE_EXTERNAL_STORAGE" ||
		m.UsesPermission[1].MaxSDKVersion == nil || *m.UsesPermission[1].MaxSDKVersion != 28 {
		
			t.Errorf("usesPermission = %+v", m.UsesPermission)
	}

	if len(m.UsesPermissionSDK23) != 1 || m.UsesPermissionSDK23[0].Name != "android.permission.ACCESS_FINE_LOCATION" {
		t.Errorf("usesPermissionSdk23 = %+v", m.UsesPermissionSDK23)
	}

	if len(m.Features) != 1 || m.Features[0].Name != "android.hardware.camera" {
		t.Errorf("features = %+v", m.Features)
	}

	var entry entryJSON

	readJSONFile(t, filepath.Join(repoDir, "entry.json"), &entry)

	if entry.Timestamp != 1000 || entry.Version != metadataVersion {
		t.Errorf("entry timestamp/version = %d/%d", entry.Timestamp, entry.Version)
	}

	if entry.Index.Name != "/index-v2.json" || entry.Index.NumPackages != 1 ||
		entry.Index.SHA256 != sha256Hex(index2Bytes) || entry.Index.Size != int64(len(index2Bytes)) {

		t.Errorf("entry index = %+v", entry.Index)
	}

	if entry.Diffs == nil || len(entry.Diffs) != 0 {
		t.Errorf("entry diffs = %v", entry.Diffs)
	}

	// index-v1: check field names and the [name, maxSdk] permission shape.
	var rawV1 map[string]any

	readJSONFile(t, filepath.Join(repoDir, "index-v1.json"), &rawV1)

	repoV1Raw := rawV1["repo"].(map[string]any)

	if repoV1Raw["icon"] != "io.example.app.png" || repoV1Raw["address"] != "https://example.github.io/app/fdroid/repo" {
		t.Errorf("v1 repo = %v", repoV1Raw)
	}

	apps := rawV1["apps"].([]any)

	app := apps[0].(map[string]any)

	if app["suggestedVersionCode"] != "1" || app["suggestedVersionName"] != "1.0.0" ||
		app["license"] != "MIT" || app["icon"] != "io.example.app.png" {

		t.Errorf("v1 app = %v", app)
	}

	if _, has := app["description"]; !has {
		t.Errorf("v1 app missing description: %v", app)
	}

	pkgsRaw := rawV1["packages"].(map[string]any)

	list := pkgsRaw["io.example.app"].([]any)

	entryV1 := list[0].(map[string]any)

	if entryV1["apkName"] != "example-v1.apk" || entryV1["hash"] != apkSHA || entryV1["hashType"] != "sha256" ||
		entryV1["versionCode"] != float64(1) || entryV1["versionName"] != "1.0.0" ||
		entryV1["signer"] != testSigner {

		t.Errorf("v1 package = %v", entryV1)
	}

	perms := entryV1["uses-permission"].([]any)

	if len(perms) != 2 {
		t.Fatalf("v1 permissions = %v", perms)
	}

	first := perms[0].([]any)
	second := perms[1].([]any)

	if first[0] != "android.permission.INTERNET" || first[1] != nil {
		t.Errorf("v1 permission 0 = %v", first)
	}

	if second[0] != "android.permission.WRITE_EXTERNAL_STORAGE" || second[1] != float64(28) {
		t.Errorf("v1 permission 1 = %v", second)
	}

	// The signed JARs contain the exact JSON files on disk.
	entryJar := jarEntries(t, filepath.Join(repoDir, "entry.jar"))

	entryBytes, _ := os.ReadFile(filepath.Join(repoDir, "entry.json"))

	if !bytes.Equal(entryJar["entry.json"], entryBytes) {
		t.Errorf("entry.jar entry.json does not match entry.json on disk")
	}

	if _, ok := entryJar["META-INF/CERT.RSA"]; !ok {
		t.Errorf("entry.jar is not signed: %v", keysOf(entryJar))
	}

	v1Bytes, _ := os.ReadFile(filepath.Join(repoDir, "index-v1.json"))
	
	v1Jar := jarEntries(t, filepath.Join(repoDir, "index-v1.jar"))
	
	if !bytes.Equal(v1Jar["index-v1.json"], v1Bytes) {
		t.Errorf("index-v1.jar index-v1.json does not match index-v1.json on disk")
	}

	if _, ok := v1Jar["META-INF/CERT.SF"]; !ok {
		t.Errorf("index-v1.jar is not signed: %v", keysOf(v1Jar))
	}

	copied, err := os.ReadFile(filepath.Join(repoDir, "example-v1.apk"))
	
	if err != nil || string(copied) != apkContent {
		t.Errorf("copied APK mismatch: %v", err)
	}
}

func keysOf(m map[string][]byte) []string {
	out := make([]string, 0, len(m))

	for k := range m {
		out = append(out, k)
	}

	return out
}

func TestAddPreservesVersionsAndPrunes(t *testing.T) {
	tmp := t.TempDir()

	aapt2, apksigner := fakeTools(t)

	metadata := writeTestMetadata(t, tmp, testMetadataJSON)

	icon := writeTestIcon(t, tmp)

	repoDir := filepath.Join(tmp, "repo")

	apk1 := fixtureAPK(t, tmp, "example-v1.apk", 1, "1.0.0", "apk v1", testSigner)
	apk2 := fixtureAPK(t, tmp, "example-v2.apk", 2, "2.0.0", "apk v2", testSigner)
	apk3 := fixtureAPK(t, tmp, "example-v3.apk", 3, "3.0.0", "apk v3", testSigner)
	apk4 := fixtureAPK(t, tmp, "example-v4.apk", 4, "4.0.0", "apk v4", testSigner)

	add := func(apk string, keep int, ts int64) string {
		t.Helper()

		opts := addOptions(t, repoDir, apk, metadata, icon, aapt2, apksigner)
		opts.Keep = keep
		opts.Timestamp = ts

		var out bytes.Buffer

		opts.Out = &out

		if err := Add(opts); err != nil {
			t.Fatalf("Add(%s): %v", apk, err)
		}

		return out.String()
	}

	add(apk1, 0, 1000)
	add(apk2, 0, 2000)

	var idx indexV2

	readJSONFile(t, filepath.Join(repoDir, "index-v2.json"), &idx)

	if n := len(idx.Packages["io.example.app"].Versions); n != 2 {
		t.Fatalf("versions after 2 adds = %d, want 2", n)
	}

	if added := idx.Packages["io.example.app"].Metadata.Added; added != 1000 {
		t.Errorf("metadata added = %d, want 1000 (carried over)", added)
	}

	if updated := idx.Packages["io.example.app"].Metadata.LastUpdated; updated != 2000 {
		t.Errorf("metadata lastUpdated = %d, want 2000", updated)
	}

	mustStat(t, filepath.Join(repoDir, "example-v1.apk"))

	// Adding v3 while keeping only the 2 newest versions prunes v1.
	out := add(apk3, 2, 3000)

	if !strings.Contains(out, "pruned: example-v1.apk") {
		t.Errorf("expected pruning notice, got %q", out)
	}

	idx = indexV2{}

	readJSONFile(t, filepath.Join(repoDir, "index-v2.json"), &idx)

	versions := idx.Packages["io.example.app"].Versions

	if len(versions) != 2 {
		t.Fatalf("versions after prune = %d, want 2", len(versions))
	}

	if _, ok := versions[sha256Hex([]byte("apk v2"))]; !ok {
		t.Errorf("v2 missing from index: %v", versions)
	}

	if _, ok := versions[sha256Hex([]byte("apk v3"))]; !ok {
		t.Errorf("v3 missing from index: %v", versions)
	}

	mustNotExist(t, filepath.Join(repoDir, "example-v1.apk"))
	mustStat(t, filepath.Join(repoDir, "example-v2.apk"))
	mustStat(t, filepath.Join(repoDir, "example-v3.apk"))

	// The index timestamp must always advance, even if asked for the same
	// timestamp again (clients ignore an index that is not newer).
	add(apk4, 0, 3000)

	var entry entryJSON
	
	readJSONFile(t, filepath.Join(repoDir, "entry.json"), &entry)
	
	if entry.Timestamp != 3001 {
		t.Errorf("entry timestamp = %d, want 3001", entry.Timestamp)
	}

	// index-v1 lists the versions newest first.
	var rawV1 map[string]any
	
	readJSONFile(t, filepath.Join(repoDir, "index-v1.json"), &rawV1)
	
	list := rawV1["packages"].(map[string]any)["io.example.app"].([]any)
	
	if len(list) != 3 {
		t.Fatalf("v1 versions = %d, want 3", len(list))
	}

	codes := make([]float64, len(list))
	
	for i, item := range list {
		codes[i] = item.(map[string]any)["versionCode"].(float64)
	}

	if codes[0] != 4 || codes[1] != 3 || codes[2] != 2 {
		t.Errorf("v1 order = %v", codes)
	}

	app := rawV1["apps"].([]any)[0].(map[string]any)
	
	if app["suggestedVersionCode"] != "4" || app["suggestedVersionName"] != "4.0.0" {
		t.Errorf("v1 suggested version = %v/%v", app["suggestedVersionCode"], app["suggestedVersionName"])
	}
}

func TestAddRejectsBadInput(t *testing.T) {
	tmp := t.TempDir()
	
	aapt2, apksigner := fakeTools(t)

	apk := fixtureAPK(t, tmp, "example-v1.apk", 1, "1.0.0", "apk v1", testSigner)
	metadata := writeTestMetadata(t, tmp, testMetadataJSON)
	icon := writeTestIcon(t, tmp)
	repoDir := filepath.Join(tmp, "repo")

	// Metadata package mismatch.
	wrongMeta := writeTestMetadata(t, t.TempDir(), `{
  "packageName": "io.other.app",
  "name": "Example", "summary": "s", "description": "d", "license": "MIT"
}`)

	opts := addOptions(t, repoDir, apk, wrongMeta, icon, aapt2, apksigner)

	if err := Add(opts); err == nil || !strings.Contains(err.Error(), "does not match the APK package") {
		t.Errorf("package mismatch err = %v", err)
	}

	// Invalid address.
	opts = addOptions(t, repoDir, apk, metadata, icon, aapt2, apksigner)
	opts.Address = "ftp://example.com/repo"

	if err := Add(opts); err == nil {
		t.Errorf("expected error for non-http address")
	}

	// Non-PNG icon.

	notPNG := writeFile(t, filepath.Join(tmp, "not.png"), "not a png")

	opts = addOptions(t, repoDir, apk, metadata, notPNG, aapt2, apksigner)

	if err := Add(opts); err == nil || !strings.Contains(err.Error(), "PNG") {
		t.Errorf("non-PNG icon err = %v", err)
	}

	// Missing required flag.
	opts = addOptions(t, repoDir, apk, metadata, icon, aapt2, apksigner)

	opts.RepoDir = ""

	if err := Add(opts); err == nil {
		t.Errorf("expected error for missing repo dir")
	}

	// A repo directory cannot host a second package.
	if err := Add(addOptions(t, repoDir, apk, metadata, icon, aapt2, apksigner)); err != nil {
		t.Fatalf("seed repo: %v", err)
	}

	otherAPK := fixtureAPK(t, tmp, "other-v1.apk", 1, "1.0.0", "other apk", testSigner)

	otherMeta := writeTestMetadata(t, tmp, `{
  "packageName": "io.other.app",
  "name": "Other", "summary": "s", "description": "d", "license": "MIT"
}`)

	// Make the fake APK report the io.other.app package instead.
	badging, err := os.ReadFile(otherAPK + ".badging")

	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(otherAPK+".badging", []byte(strings.Replace(string(badging), "io.example.app", "io.other.app", 1)), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Add(addOptions(t, repoDir, otherAPK, otherMeta, icon, aapt2, apksigner)); err == nil {
		t.Errorf("expected error when adding a second package to the same repo directory")
	}
}

func TestMetadataValidation(t *testing.T) {
	dir := t.TempDir()

	// Defaults for the repository name/description.
	m, err := LoadMetadata(writeTestMetadata(t, dir, `{
  "name": "Example", "summary": "An example app", "description": "d", "license": "MIT"
}`))
	if err != nil {
		t.Fatalf("LoadMetadata: %v", err)
	}

	if m.RepoName != "Example" || m.RepoDescription != "An example app" {
		t.Errorf("repo defaults = %q / %q", m.RepoName, m.RepoDescription)
	}

	cases := map[string]string{
		"unknown field":   `{"name":"E","summary":"s","description":"d","license":"MIT","bogus":1}`,
		"missing license": `{"name":"E","summary":"s","description":"d"}`,
		"missing summary": `{"name":"E","description":"d","license":"MIT"}`,
		"bad package":     `{"packageName":"nodot","name":"E","summary":"s","description":"d","license":"MIT"}`,
	}

	for name, content := range cases {
		path := writeFile(t, filepath.Join(t.TempDir(), "m.json"), content)

		if _, err := LoadMetadata(path); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestParseBadging(t *testing.T) {
	sample := `package: name='io.example.app' versionCode='42' versionName='1.2.3' platformBuildVersionName='14'
sdkVersion:'21'
targetSdkVersion:'36'
application-label:'Example'
uses-permission: name='android.permission.INTERNET'
uses-permission: name='android.permission.WRITE_EXTERNAL_STORAGE' maxSdkVersion='28'
uses-permission-sdk-23: name='android.permission.ACCESS_FINE_LOCATION'
  uses-feature: name='android.hardware.camera'
  uses-implied-feature: name='android.hardware.camera' reason='default'
native-code: 'arm64-v8a' 'armeabi-v7a'
`

	info, err := parseBadging([]byte(sample))

	if err != nil {
		t.Fatalf("parseBadging: %v", err)
	}

	if info.PackageName != "io.example.app" || info.VersionCode != 42 || info.VersionName != "1.2.3" {
		t.Errorf("package = %+v", info)
	}

	if info.MinSDKVersion != 21 || info.TargetSDKVersion != 36 || info.Label != "Example" {
		t.Errorf("sdk/label = %d/%d/%q", info.MinSDKVersion, info.TargetSDKVersion, info.Label)
	}

	if len(info.Permissions) != 2 || info.Permissions[1].MaxSDKVersion == nil || *info.Permissions[1].MaxSDKVersion != 28 {
		t.Errorf("permissions = %+v", info.Permissions)
	}

	if len(info.PermissionsSDK23) != 1 || len(info.Features) != 1 {
		t.Errorf("sdk23/features = %+v / %+v", info.PermissionsSDK23, info.Features)
	}

	if strings.Join(info.NativeCode, ",") != "arm64-v8a,armeabi-v7a" {
		t.Errorf("nativecode = %v", info.NativeCode)
	}

	if _, err := parseBadging([]byte("nothing useful\n")); err == nil {
		t.Errorf("expected error for badging without a package")
	}

	// Minimal badging: targetSdk defaults to minSdk.
	info, err = parseBadging([]byte("package: name='io.min.app' versionCode='1' versionName='1.0'\nsdkVersion:'23'\n"))

	if err != nil {
		t.Fatalf("parseBadging minimal: %v", err)
	}

	if info.VersionName != "1.0" || info.TargetSDKVersion != 23 || info.MinSDKVersion != 23 {
		t.Errorf("minimal = %+v", info)
	}
}

func TestParseSignerDigests(t *testing.T) {
	out := `Verifies
Verified using v1 scheme (JAR signing): false
Signer #1 certificate DN: CN=gomobile
Signer #1 certificate SHA-256 digest: 7406E14B77B33749BDD9A52204F99C25BA1E88563A75EBF9C9F4C853E6973846
Signer #1 certificate SHA-1 digest: fe616cd98cebea6455508b6055400dae88f83f22
Signer #1 certificate MD5 digest: b7e6e91bea6693b34ecda0204831418d
`

	got := parseSignerDigests([]byte(out))

	if len(got) != 1 || got[0] != testSigner {
		t.Errorf("digests = %v", got)
	}

	if got := parseSignerDigests([]byte("no signer here\n")); len(got) != 0 {
		t.Errorf("digests on junk = %v", got)
	}
}

func TestCLI(t *testing.T) {
	tmp := t.TempDir()
	
	aapt2, apksigner := fakeTools(t)
	
	apk := fixtureAPK(t, tmp, "example-v1.apk", 1, "1.0.0", "apk v1", testSigner)

	var stdout, stderr bytes.Buffer

	// init-metadata without --apk is a usage error.
	if code := run([]string{"init-metadata"}, &stdout, &stderr); code != 2 {
		t.Errorf("init-metadata without --apk exit = %d", code)
	}

	// init-metadata prints a metadata skeleton.
	stdout.Reset()
	stderr.Reset()

	code := run([]string{"init-metadata", "--apk", apk, "--aapt2", aapt2, "--apksigner", apksigner}, &stdout, &stderr)
	
	if code != 0 {
		t.Fatalf("init-metadata exit = %d: %s", code, stderr.String())
	}

	var skeleton map[string]any
	
	if err := json.Unmarshal(stdout.Bytes(), &skeleton); err != nil {
		t.Fatalf("init-metadata output is not JSON: %v (%q)", err, stdout.String())
	}

	if skeleton["packageName"] != "io.example.app" || skeleton["name"] != "Example" {
		t.Errorf("skeleton = %v", skeleton)
	}

	// Version prints the stamped version.
	stdout.Reset()
	stderr.Reset()
	
	if code := run([]string{"version"}, &stdout, &stderr); code != 0 {
		t.Errorf("version exit = %d", code)
	}
	
	want := version.Name + " " + version.Version + "\n"
	
	if got := stdout.String(); got != want {
		t.Errorf("version output = %q, want %q", got, want)
	}

	// Help and unknown commands.
	stdout.Reset()
	stderr.Reset()
	
	if code := run([]string{"help"}, &stdout, &stderr); code != 0 {
		t.Errorf("help exit = %d", code)
	}

	if code := run([]string{"bogus"}, &stdout, &stderr); code != 2 {
		t.Errorf("unknown command exit = %d", code)
	}

	// add over the CLI.
	metadata := writeTestMetadata(t, tmp, testMetadataJSON)
	icon := writeTestIcon(t, tmp)
	key := writeKeyFile(t, filepath.Join(tmp, "key.pk8"), "key")
	cert := writeFile(t, filepath.Join(tmp, "cert.pem"), "cert")
	repoDir := filepath.Join(tmp, "repo")

	stdout.Reset()
	stderr.Reset()

	code = run([]string{
		"add",
		"--repo-dir", repoDir,
		"--address", "https://example.github.io/app/fdroid/repo",
		"--apk", apk,
		"--metadata", metadata,
		"--icon", icon,
		"--key", key,
		"--cert", cert,
		"--apksigner", apksigner,
		"--aapt2", aapt2,
		"--timestamp", "1234",
	}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("add exit = %d: %s", code, stderr.String())
	}

	mustStat(t, filepath.Join(repoDir, "entry.jar"))

	// Missing flags exit 2.
	stderr.Reset()

	code = run([]string{"add", "--repo-dir", repoDir}, &stdout, &stderr)
	
	if code != 2 {
		t.Errorf("add without flags exit = %d", code)
	}
}

func TestAddRejectsDowngradeDuplicateVersionCodeAndBasenameReuse(t *testing.T) {
	tmp := t.TempDir()
	aapt2, apksigner := fakeTools(t)
	metadata := writeTestMetadata(t, tmp, testMetadataJSON)
	icon := writeTestIcon(t, tmp)
	repoDir := filepath.Join(tmp, "repo")

	apkV2 := fixtureAPK(t, tmp, "app-v2.apk", 2, "2.0.0", "apk v2", testSigner)
	
	if err := Add(addOptions(t, repoDir, apkV2, metadata, icon, aapt2, apksigner)); err != nil {
		t.Fatalf("seed v2: %v", err)
	}

	// Downgrade: lower versionCode than the existing one.
	apkV1 := fixtureAPK(t, tmp, "app-v1.apk", 1, "1.0.0", "apk v1", testSigner)
	
	if err := Add(addOptions(t, repoDir, apkV1, metadata, icon, aapt2, apksigner)); err == nil || !strings.Contains(err.Error(), "must increase") {
		t.Errorf("downgrade err = %v", err)
	}

	// Same versionCode, different APK.
	apkV2Other := fixtureAPK(t, tmp, "app-v2-alt.apk", 2, "2.0.0", "apk v2 different bytes", testSigner)
	
	if err := Add(addOptions(t, repoDir, apkV2Other, metadata, icon, aapt2, apksigner)); err == nil || !strings.Contains(err.Error(), "must increase") {
		t.Errorf("duplicate versionCode err = %v", err)
	}

	// Re-adding the identical APK is idempotent.
	if err := Add(addOptions(t, repoDir, apkV2, metadata, icon, aapt2, apksigner)); err != nil {
		t.Errorf("re-add identical APK: %v", err)
	}

	// Same file name, different APK (different source directory).
	d2 := filepath.Join(tmp, "elsewhere")
	
	if err := os.MkdirAll(d2, 0o755); err != nil {
		t.Fatal(err)
	}

	apkV3SameName := fixtureAPK(t, d2, "app-v2.apk", 3, "3.0.0", "apk v3 same name", testSigner)
	
	if err := Add(addOptions(t, repoDir, apkV3SameName, metadata, icon, aapt2, apksigner)); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Errorf("basename reuse err = %v", err)
	}
}

func TestAddMissingKeyDoesNotMutateRepo(t *testing.T) {
	tmp := t.TempDir()
	
	aapt2, apksigner := fakeTools(t)
	
	apk := fixtureAPK(t, tmp, "app.apk", 1, "1.0.0", "apk v1", testSigner)
	
	metadata := writeTestMetadata(t, tmp, testMetadataJSON)
	
	icon := writeTestIcon(t, tmp)
	
	repoDir := filepath.Join(tmp, "repo")

	opts := addOptions(t, repoDir, apk, metadata, icon, aapt2, apksigner)
	opts.KeyPath = filepath.Join(tmp, "missing.pk8")
	
	if err := Add(opts); err == nil {
		t.Fatal("expected error for missing key")
	}

	if _, err := os.Stat(filepath.Join(repoDir, "index-v2.json")); !os.IsNotExist(err) {
		t.Errorf("failed add left an index behind (err=%v)", err)
	}
}

func TestAddRejectsTruncatedIcon(t *testing.T) {
	tmp := t.TempDir()

	aapt2, apksigner := fakeTools(t)
	
	apk := fixtureAPK(t, tmp, "app.apk", 1, "1.0.0", "apk v1", testSigner)
	
	metadata := writeTestMetadata(t, tmp, testMetadataJSON)
	
	icon := writeTestIcon(t, tmp)

	// Keep only the signature + IHDR chunk: DecodeConfig would accept
	// this, but there is no pixel data.
	data, err := os.ReadFile(icon)
	
	if err != nil {
		t.Fatal(err)
	}

	truncated := writeFile(t, filepath.Join(tmp, "truncated.png"), string(data[:33]))

	opts := addOptions(t, filepath.Join(tmp, "repo"), apk, metadata, truncated, aapt2, apksigner)
	
	if err := Add(opts); err == nil || !strings.Contains(err.Error(), "PNG") {
		t.Errorf("truncated icon err = %v", err)
	}
}

func TestAddRejectsHTTPAddressForRemoteHost(t *testing.T) {
	tmp := t.TempDir()
	
	aapt2, apksigner := fakeTools(t)
	
	apk := fixtureAPK(t, tmp, "app.apk", 1, "1.0.0", "apk v1", testSigner)
	
	metadata := writeTestMetadata(t, tmp, testMetadataJSON)
	
	icon := writeTestIcon(t, tmp)

	opts := addOptions(t, filepath.Join(tmp, "repo"), apk, metadata, icon, aapt2, apksigner)
	opts.Address = "http://example.com/fdroid/repo"
	
	if err := Add(opts); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("http address err = %v", err)
	}

	opts.Address = "https://user:pass@example.com/fdroid/repo"
	
	if err := Add(opts); err == nil || !strings.Contains(err.Error(), "user info") {
		t.Errorf("userinfo address err = %v", err)
	}
}

func TestInitMetadataWithoutAPKSigner(t *testing.T) {
	tmp := t.TempDir()

	aapt2, _ := fakeTools(t)

	apk := fixtureAPK(t, tmp, "app.apk", 1, "1.0.0", "apk v1", testSigner)

	var stdout, stderr bytes.Buffer

	code := run([]string{"init-metadata", "--apk", apk, "--aapt2", aapt2}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("init-metadata without apksigner exit = %d: %s", code, stderr.String())
	}

	var skeleton map[string]any

	if err := json.Unmarshal(stdout.Bytes(), &skeleton); err != nil {
		t.Fatalf("skeleton is not JSON: %v", err)
	}

	if skeleton["packageName"] != "io.example.app" {
		t.Errorf("skeleton packageName = %v", skeleton["packageName"])
	}

	if _, ok := skeleton["authorWebSite"]; !ok {
		t.Errorf("skeleton missing authorWebSite: %v", skeleton)
	}

	if _, ok := skeleton["donate"]; !ok {
		t.Errorf("skeleton missing donate: %v", skeleton)
	}
}

func TestParseBadgingRejectsInvalidInput(t *testing.T) {
	cases := map[string]string{
		"versionCode zero":    "package: name='io.x.app' versionCode='0' versionName='1.0'\nsdkVersion:'23'\n",
		"versionCode neg":     "package: name='io.x.app' versionCode='-1' versionName='1.0'\nsdkVersion:'23'\n",
		"bad package":         "package: name='nodot' versionCode='1'\nsdkVersion:'23'\n",
		"traversal package":   "package: name='../evil' versionCode='1'\nsdkVersion:'23'\n",
		"bad sdk":             "package: name='io.x.app' versionCode='1'\nsdkVersion:'abc'\n",
		"nameless permission": "package: name='io.x.app' versionCode='1'\nsdkVersion:'23'\nuses-permission: maxSdkVersion='28'\n",
		"bad maxSdk":          "package: name='io.x.app' versionCode='1'\nsdkVersion:'23'\nuses-permission: name='android.permission.INTERNET' maxSdkVersion='x'\n",
		"missing versionName": "package: name='io.x.app' versionCode='1'\nsdkVersion:'23'\n",
		"empty versionName":   "package: name='io.x.app' versionCode='1' versionName=''\nsdkVersion:'23'\n",
		"target below min":    "package: name='io.x.app' versionCode='1' versionName='1.0'\nsdkVersion:'35'\ntargetSdkVersion:'23'\n",
	}

	for name, sample := range cases {
		if _, err := parseBadging([]byte(sample)); err == nil {
			t.Errorf("%s: expected parseBadging error", name)
		}
	}
}

func TestMetadataValidationStrict(t *testing.T) {
	cases := map[string]string{
		"duplicate key":  `{"name":"E","name":"E2","summary":"s","description":"d","license":"MIT"}`,
		"empty category": `{"name":"E","summary":"s","description":"d","license":"MIT","categories":[""]}`,
		"bad email":      `{"name":"E","summary":"s","description":"d","license":"MIT","authorEmail":"not-an-email"}`,
		"bad url":        `{"name":"E","summary":"s","description":"d","license":"MIT","webSite":"ftp://example.com"}`,
		"bad license":    `{"name":"E","summary":"s","description":"d","license":"MIT!!"}`,
	}

	for name, content := range cases {
		path := writeFile(t, filepath.Join(t.TempDir(), "m.json"), content)

		if _, err := LoadMetadata(path); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}

	// A license expression and a valid email/URL still pass.
	path := writeFile(t, filepath.Join(t.TempDir(), "m.json"),
		`{"name":"E","summary":"s","description":"d","license":"MIT OR Apache-2.0","authorEmail":"a@example.com","webSite":"https://example.com"}`)

	if _, err := LoadMetadata(path); err != nil {
		t.Errorf("valid metadata rejected: %v", err)
	}
}

func TestVerifySignedJarRejectsWeakDigestsAndMultipleSigners(t *testing.T) {
	tmp := t.TempDir()

	jarPath := filepath.Join(tmp, "entry.jar")

	if err := writeUnsignedJar(jarPath, "entry.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}

	// A realistic signature passes.
	if err := fakeSignJar(jarPath); err != nil {
		t.Fatal(err)
	}

	if err := verifySignedJar(jarPath, "entry.json", []byte("{}")); err != nil {
		t.Errorf("realistic fake signature rejected: %v", err)
	}

	// A manifest using only an MD5 digest is rejected.
	var buf bytes.Buffer

	zw := zip.NewWriter(&buf)

	for _, e := range []struct{ name, data string }{
		{"entry.json", "{}"},
		{"META-INF/MANIFEST.MF", "Manifest-Version: 1.0\n\nName: entry.json\nMD5-Digest: abc\n"},
		{"META-INF/CERT.SF", "Signature-Version: 1.0\nSHA-256-Digest: abc\n"},
		{"META-INF/CERT.RSA", "fake"},
	} {
		w, err := zw.Create(e.name)

		if err != nil {
			t.Fatal(err)
		}

		if _, err := w.Write([]byte(e.data)); err != nil {
			t.Fatal(err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	weakPath := filepath.Join(tmp, "weak.jar")

	if err := os.WriteFile(weakPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := verifySignedJar(weakPath, "entry.json", []byte("{}")); err == nil || !strings.Contains(err.Error(), "MD5") {
		t.Errorf("weak-digest jar err = %v", err)
	}
}

func TestBuildIndexV2PreferredSignerDeterministicOnVersionCodeTie(t *testing.T) {
	m, err := LoadMetadata(writeTestMetadata(t, t.TempDir(), testMetadataJSON))

	if err != nil {
		t.Fatal(err)
	}

	versions := map[string]versionV2{
		"bbbb": {File: fileRef{SHA256: "bbbb"}, Manifest: manifestV2{VersionCode: 2, Signer: &signerV2{SHA256: []string{"bbbb"}}}},
		"aaaa": {File: fileRef{SHA256: "aaaa"}, Manifest: manifestV2{VersionCode: 2, Signer: &signerV2{SHA256: []string{"aaaa"}}}},
	}

	for i := 0; i < 10; i++ {
		idx := buildIndexV2(m, "https://example.com/repo", "io.example.app", "io.example.app.png", "x", 1, 1, 1, versions)

		if got := idx.Packages["io.example.app"].Metadata.PreferredSigner; got != "aaaa" {
			t.Fatalf("preferredSigner = %q, want deterministic smallest-SHA tie-break aaaa", got)
		}
	}
}

func TestVerifySignedJarRejectsTamperedDataAndSignature(t *testing.T) {
	tmp := t.TempDir()

	// Tampered inner data: the manifest digest no longer matches.
	jarPath := filepath.Join(tmp, "tampered-data.jar")

	if err := writeUnsignedJar(jarPath, "entry.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}

	if err := fakeSignJar(jarPath); err != nil {
		t.Fatal(err)
	}

	// Rewrite the jar with different entry bytes, keeping the signature.
	entries := jarEntries(t, jarPath)

	entries["entry.json"] = []byte("{} ")

	var buf bytes.Buffer

	zw := zip.NewWriter(&buf)

	for name, data := range entries {
		w, err := zw.Create(name)

		if err != nil {
			t.Fatal(err)
		}

		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(jarPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := verifySignedJar(jarPath, "entry.json", []byte("{} ")); err == nil {
		t.Errorf("tampered entry data was accepted")
	}

	// Forged signature block.
	jarPath = filepath.Join(tmp, "forged.jar")

	if err := writeUnsignedJar(jarPath, "entry.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}

	if err := fakeSignJar(jarPath); err != nil {
		t.Fatal(err)
	}

	entries = jarEntries(t, jarPath)
	entries["META-INF/CERT.RSA"] = []byte("forged")

	buf.Reset()
	
	zw = zip.NewWriter(&buf)
	
	for name, data := range entries {
		w, err := zw.Create(name)

		if err != nil {
			t.Fatal(err)
		}

		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(jarPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := verifySignedJar(jarPath, "entry.json", []byte("{}")); err == nil {
		t.Errorf("forged signature block was accepted")
	}
}

func TestBuildIndexV1EmptyVersions(t *testing.T) {
	m, err := LoadMetadata(writeTestMetadata(t, t.TempDir(), testMetadataJSON))

	if err != nil {
		t.Fatal(err)
	}

	if _, err := buildIndexV1(m, "https://example.com/repo", "io.example.app", "io.example.app.png", 1, 1, map[string]versionV2{}); err == nil {
		t.Errorf("expected error for empty versions")
	}
}

func TestAddRejectsSignerChange(t *testing.T) {
	tmp := t.TempDir()

	aapt2, apksigner := fakeTools(t)

	metadata := writeTestMetadata(t, tmp, testMetadataJSON)

	icon := writeTestIcon(t, tmp)

	repoDir := filepath.Join(tmp, "repo")

	apkV1 := fixtureAPK(t, tmp, "app-v1.apk", 1, "1.0.0", "apk v1", testSigner)

	if err := Add(addOptions(t, repoDir, apkV1, metadata, icon, aapt2, apksigner)); err != nil {
		t.Fatalf("seed: %v", err)
	}

	otherSigner := strings.Repeat("a", 64)

	apkV2 := fixtureAPK(t, tmp, "app-v2.apk", 2, "2.0.0", "apk v2", otherSigner)

	if err := Add(addOptions(t, repoDir, apkV2, metadata, icon, aapt2, apksigner)); err == nil || !strings.Contains(err.Error(), "signer changed") {
		t.Errorf("signer change err = %v", err)
	}
}

func TestAddRejectsTamperedPreservedIndex(t *testing.T) {
	tmp := t.TempDir()

	aapt2, apksigner := fakeTools(t)

	metadata := writeTestMetadata(t, tmp, testMetadataJSON)

	icon := writeTestIcon(t, tmp)

	repoDir := filepath.Join(tmp, "repo")

	apkV1 := fixtureAPK(t, tmp, "app-v1.apk", 1, "1.0.0", "apk v1", testSigner)

	if err := Add(addOptions(t, repoDir, apkV1, metadata, icon, aapt2, apksigner)); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Rewrite the recorded file hash in index-v2.json without touching
	// the APK on disk.
	indexPath := filepath.Join(repoDir, "index-v2.json")

	data, err := os.ReadFile(indexPath)

	if err != nil {
		t.Fatal(err)
	}

	tampered := strings.Replace(string(data), sha256Hex([]byte("apk v1")), strings.Repeat("0", 64), 1)

	if tampered == string(data) {
		t.Fatal("failed to tamper index")
	}

	if err := os.WriteFile(indexPath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}

	apkV2 := fixtureAPK(t, tmp, "app-v2.apk", 2, "2.0.0", "apk v2", testSigner)

	if err := Add(addOptions(t, repoDir, apkV2, metadata, icon, aapt2, apksigner)); err == nil {
		t.Errorf("expected error for tampered preserved index")
	}
}

func TestAddUsesEntryTimestampWhenIndexMissing(t *testing.T) {
	tmp := t.TempDir()

	aapt2, apksigner := fakeTools(t)

	metadata := writeTestMetadata(t, tmp, testMetadataJSON)

	icon := writeTestIcon(t, tmp)

	repoDir := filepath.Join(tmp, "repo")

	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(repoDir, "entry.json"), []byte(`{"timestamp":5000,"version":30000,"index":{"name":"/index-v2.json","sha256":"x","size":1,"numPackages":1},"diffs":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	apk := fixtureAPK(t, tmp, "app-v1.apk", 1, "1.0.0", "apk v1", testSigner)

	opts := addOptions(t, repoDir, apk, metadata, icon, aapt2, apksigner)
	opts.Timestamp = 1000
	
	if err := Add(opts); err != nil {
		t.Fatalf("Add: %v", err)
	}

	var entry entryJSON

	readJSONFile(t, filepath.Join(repoDir, "entry.json"), &entry)

	if entry.Timestamp != 5001 {
		t.Errorf("entry timestamp = %d, want 5001", entry.Timestamp)
	}
}

func TestAddRejectsGroupReadableKey(t *testing.T) {
	tmp := t.TempDir()

	aapt2, apksigner := fakeTools(t)

	apk := fixtureAPK(t, tmp, "app.apk", 1, "1.0.0", "apk v1", testSigner)

	metadata := writeTestMetadata(t, tmp, testMetadataJSON)

	icon := writeTestIcon(t, tmp)

	opts := addOptions(t, filepath.Join(tmp, "repo"), apk, metadata, icon, aapt2, apksigner)

	if err := os.Chmod(opts.KeyPath, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Add(opts); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Errorf("group-readable key err = %v", err)
	}
}

func TestParseBadgingSkipsOptionalFeatures(t *testing.T) {
	info, err := parseBadging([]byte("package: name='io.x.app' versionCode='1' versionName='1.0'\nsdkVersion:'23'\nuses-feature: name='android.hardware.camera' required='false'\nuses-feature: name='android.hardware.nfc'\n"))

	if err != nil {
		t.Fatal(err)
	}

	if len(info.Features) != 1 || info.Features[0] != "android.hardware.nfc" {
		t.Errorf("features = %v", info.Features)
	}
}

func TestParseBadgingRejectsNegativeSDK(t *testing.T) {
	if _, err := parseBadging([]byte("package: name='io.x.app' versionCode='1' versionName='1.0'\nsdkVersion:'-5'\ntargetSdkVersion:'23'\n")); err == nil {
		t.Errorf("expected error for negative sdkVersion")
	}
}

func TestMetadataValidationLicenseAndURLs(t *testing.T) {
	dir := t.TempDir()

	for _, license := range []string{
		"(MIT OR Apache-2.0)",
		"((MIT))",
		"((MIT OR Apache-2.0))",
		"(MIT OR (Apache-2.0 OR GPL-3.0-only))",
	} {
		ok := `{"name":"E","summary":"s","description":"d","license":"` + license + `","webSite":"https://example.com"}`

		if _, err := LoadMetadata(writeTestMetadata(t, dir, ok)); err != nil {
			t.Errorf("license %q rejected: %v", license, err)
		}
	}

	for name, content := range map[string]string{
		"unknown license":    `{"name":"E","summary":"s","description":"d","license":"FooBar"}`,
		"http webSite":       `{"name":"E","summary":"s","description":"d","license":"MIT","webSite":"http://example.com"}`,
		"duplicate category": `{"name":"E","summary":"s","description":"d","license":"MIT","categories":["Internet","Internet"]}`,
		"bad email domain":   `{"name":"E","summary":"s","description":"d","license":"MIT","authorEmail":"a@.com"}`,
	} {
		if _, err := LoadMetadata(writeTestMetadata(t, dir, content)); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestExampleMetadataFilesInSync(t *testing.T) {
	// Repo root is two levels above this package directory.
	root := filepath.Join("..", "..")

	a, err := os.ReadFile(filepath.Join(root, "examples", "metadata.example.json"))

	if err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(filepath.Join(root, "skill", "assets", "metadata.example.json"))
	
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(a, b) {
		t.Errorf("examples/metadata.example.json and skill/assets/metadata.example.json have diverged")
	}
}
