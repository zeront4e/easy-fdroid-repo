package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

// buildApksignerStyleSF returns a MANIFEST.MF and a .SF in the form real
// signers produce: the main section carries the whole-manifest digest as
// SHA-256-Digest-Manifest (not a plain SHA-256-Digest).
func buildApksignerStyleSF(t *testing.T) (manifest, sf []byte, sections []manifestSection) {
	t.Helper()

	entry := []byte(`{"test":1}`)
	sum := sha256.Sum256(entry)
	sec := fmt.Sprintf("Name: entry.json\nSHA-256-Digest: %s\n\n", base64.StdEncoding.EncodeToString(sum[:]))
	manifest = []byte("Manifest-Version: 1.0\nCreated-By: 1.0 (Android)\n\n" + sec)

	manifestSum := sha256.Sum256(manifest)
	secSum := sha256.Sum256([]byte(sec))
	sf = []byte(fmt.Sprintf(
		"Signature-Version: 1.0\nCreated-By: 1.0 (Android)\nSHA-256-Digest-Manifest: %s\n\nName: entry.json\nSHA-256-Digest: %s\n\n",
		base64.StdEncoding.EncodeToString(manifestSum[:]),
		base64.StdEncoding.EncodeToString(secSum[:])))

	var err error
	sections, err = parseManifestSections(manifest)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return manifest, sf, sections
}

func TestVerifySFSectionsAcceptsDigestManifest(t *testing.T) {
	manifest, sf, sections := buildApksignerStyleSF(t)
	if err := verifySFSections("test.jar", "entry.json", sf, manifest, sections); err != nil {
		t.Fatalf("verifySFSections: %v", err)
	}
}

// SHA-256-Digest-Manifest-Main-Attributes covers only the main attributes,
// not the whole manifest, so it must not be accepted as the manifest digest.
func TestVerifySFSectionsRejectsMainAttributesOnly(t *testing.T) {
	manifest, sf, sections := buildApksignerStyleSF(t)
	// Rename the whole-manifest header to the main-attributes form (the
	// digest value no longer covers the manifest, and the key is not one
	// of the accepted manifest-digest keys).
	sf = []byte(strings.Replace(string(sf), "SHA-256-Digest-Manifest:", "SHA-256-Digest-Manifest-Main-Attributes:", 1))
	if err := verifySFSections("test.jar", "entry.json", sf, manifest, sections); err == nil {
		t.Fatal("expected an error when only the main-attributes digest is present")
	}
}
