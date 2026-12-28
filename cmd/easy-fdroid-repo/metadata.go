package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// Metadata describes the app (and optionally the repository) in the index.
// It is stored as a JSON file and passed to "easy-fdroid-repo add --metadata".
type Metadata struct {
	// PackageName is optional: when set it must match the APK's package name.
	// When empty the APK's package name is used.
	PackageName   string   `json:"packageName,omitempty"`
	Name          string   `json:"name"`
	Summary       string   `json:"summary"`
	Description   string   `json:"description"`
	License       string   `json:"license"`
	SourceCode    string   `json:"sourceCode,omitempty"`
	IssueTracker  string   `json:"issueTracker,omitempty"`
	WebSite       string   `json:"webSite,omitempty"`
	Categories    []string `json:"categories,omitempty"`
	AuthorName    string   `json:"authorName,omitempty"`
	AuthorEmail   string   `json:"authorEmail,omitempty"`
	AuthorWebSite string   `json:"authorWebSite,omitempty"`
	Donate        string   `json:"donate,omitempty"`
	// RepoName and RepoDescription are shown for the repository itself in the
	// F-Droid client. They default to Name and Summary.
	RepoName        string `json:"repoName,omitempty"`
	RepoDescription string `json:"repoDescription,omitempty"`
}

var packageNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// SPDX license identifiers accepted in a license expression. This is a
// curated allowlist of widely used identifiers. A syntactic check alone
// would accept any word (e.g. "FooBar") as a license.
var spdxLicenseIDs = map[string]bool{
	"0BSD": true, "AFL-1.1": true, "AFL-2.0": true, "AFL-2.1": true, "AFL-3.0": true,
	"AGPL-1.0-only": true, "AGPL-1.0-or-later": true, "AGPL-3.0-only": true, "AGPL-3.0-or-later": true,
	"Apache-1.0": true, "Apache-1.1": true, "Apache-2.0": true,
	"Artistic-1.0": true, "Artistic-1.0-Perl": true, "Artistic-2.0": true,
	"BSD-1-Clause": true, "BSD-2-Clause": true, "BSD-2-Clause-Patent": true, "BSD-3-Clause": true,
	"BSD-3-Clause-Clear": true, "BSD-3-Clause-Modification": true, "BSD-4-Clause": true,
	"BSL-1.0":   true,
	"CC-BY-1.0": true, "CC-BY-2.0": true, "CC-BY-2.5": true, "CC-BY-3.0": true, "CC-BY-4.0": true,
	"CC-BY-NC-1.0": true, "CC-BY-NC-2.0": true, "CC-BY-NC-2.5": true, "CC-BY-NC-3.0": true, "CC-BY-NC-4.0": true,
	"CC-BY-NC-ND-1.0": true, "CC-BY-NC-ND-2.0": true, "CC-BY-NC-ND-2.5": true, "CC-BY-NC-ND-3.0": true, "CC-BY-NC-ND-4.0": true,
	"CC-BY-NC-SA-1.0": true, "CC-BY-NC-SA-2.0": true, "CC-BY-NC-SA-2.5": true, "CC-BY-NC-SA-3.0": true, "CC-BY-NC-SA-4.0": true,
	"CC-BY-ND-1.0": true, "CC-BY-ND-2.0": true, "CC-BY-ND-2.5": true, "CC-BY-ND-3.0": true, "CC-BY-ND-4.0": true,
	"CC-BY-SA-1.0": true, "CC-BY-SA-2.0": true, "CC-BY-SA-2.5": true, "CC-BY-SA-3.0": true, "CC-BY-SA-4.0": true,
	"CC0-1.0": true, "CDDL-1.0": true, "CDDL-1.1": true, "CPL-1.0": true,
	"ECL-1.0": true, "ECL-2.0": true, "EUPL-1.1": true, "EUPL-1.2": true,
	"GFDL-1.1-only": true, "GFDL-1.1-or-later": true, "GFDL-1.2-only": true, "GFDL-1.2-or-later": true,
	"GFDL-1.3-only": true, "GFDL-1.3-or-later": true,
	"GPL-1.0-only": true, "GPL-1.0-or-later": true, "GPL-2.0-only": true, "GPL-2.0-or-later": true,
	"GPL-3.0-only": true, "GPL-3.0-or-later": true,
	"ISC": true, "LGPL-2.0-only": true, "LGPL-2.0-or-later": true, "LGPL-2.1-only": true, "LGPL-2.1-or-later": true,
	"LGPL-3.0-only": true, "LGPL-3.0-or-later": true,
	"MIT": true, "MIT-0": true, "MIT-CMU": true, "MIT-open-group": true,
	"MPL-1.0": true, "MPL-1.1": true, "MPL-2.0": true, "MPL-2.0-no-copyleft-exception": true,
	"MS-PL": true, "MS-RL": true, "NCSA": true, "OFL-1.0": true, "OFL-1.0-RFN": true, "OFL-1.1": true,
	"PHP-3.0": true, "PHP-3.01": true, "PostgreSQL": true, "Python-2.0": true,
	"Unicode-DFS-2016": true, "Unlicense": true, "WTFPL": true, "Zlib": true, "ZPL-2.1": true,
}

var spdxExceptionIDs = map[string]bool{
	"389-exception": true, "Bison-exception-2.2": true, "Bootloader-exception": true,
	"Classpath-exception-2.0": true, "CLISP-exception-2.0": true, "D-FSL-1.0-exception": true,
	"DigiRule-FOSS-exception": true, "eCos-exception-2.0": true, "Fawkes-Runtime-exception": true,
	"FLTK-exception": true, "Font-exception-2.0": true, "freertos-exception-2.0": true,
	"GCC-exception-2.0": true, "GCC-exception-3.1": true, "GPL-3.0-interface-exception": true,
	"GPL-CC-1.0": true, "i2p-gpl-java-exception": true, "LGPL-3.0-linking-exception": true,
	"Linux-syscall-note": true, "LWN-Linux-linker-exception": true, "Mif-exception": true,
	"OCCT-exception-1.0": true, "OpenJDK-assembly-exception-1.0": true,
	"PS-or-PDF-font-exception-20170817": true, "QPL-1.0-inconsistencies-with-GPL-2.0-exception": true,
	"Qt-GPL-exception-1.0": true, "Qt-LGPL-exception-1.1": true,
	"SHL-2.0": true, "SHL-2.1": true, "Swift-exception": true, "Texinfo-exception": true,
	"Universal-FOSS-exception-1.0": true, "WxWindows-exception-3.1": true,
	"x11vnc-openssl-exception": true, "xft-exception": true, "XORP-exception-2.1": true,
}

// validateLicenseExpression parses an SPDX license expression: identifiers
// joined by AND/OR, optionally grouped with parentheses, and optionally
// suffixed with WITH <exception>.
func validateLicenseExpression(s string) error {
	tokens := licenseTokens(s)

	if len(tokens) == 0 {
		return fmt.Errorf("empty license expression")
	}

	pos := 0

	if err := parseLicenseExpr(tokens, &pos); err != nil {
		return err
	}

	if pos != len(tokens) {
		return fmt.Errorf("unexpected token %q in license expression", tokens[pos])
	}

	return nil
}

func licenseTokens(s string) []string {
	var tokens []string

	for _, field := range strings.Fields(s) {
		for strings.HasPrefix(field, "(") {
			tokens = append(tokens, "(")

			field = field[1:]
		}

		closing := 0

		for strings.HasSuffix(field, ")") {
			closing++

			field = field[:len(field)-1]
		}

		if field != "" {
			tokens = append(tokens, field)
		}

		for i := 0; i < closing; i++ {
			tokens = append(tokens, ")")
		}
	}

	return tokens
}

func parseLicenseExpr(tokens []string, pos *int) error {
	if err := parseLicenseTerm(tokens, pos); err != nil {
		return err
	}

	for *pos < len(tokens) && (tokens[*pos] == "AND" || tokens[*pos] == "OR") {
		*pos++

		if err := parseLicenseTerm(tokens, pos); err != nil {
			return err
		}
	}

	return nil
}

func parseLicenseTerm(tokens []string, pos *int) error {
	if *pos >= len(tokens) {
		return fmt.Errorf("license expression ends unexpectedly")
	}

	if tokens[*pos] == "(" {
		*pos++

		if err := parseLicenseExpr(tokens, pos); err != nil {
			return err
		}

		if *pos >= len(tokens) || tokens[*pos] != ")" {
			return fmt.Errorf("unbalanced parentheses in license expression")
		}

		*pos++
		
		return nil
	}

	id := tokens[*pos]

	if !spdxLicenseIDs[id] {
		return fmt.Errorf("unknown SPDX license identifier %q", id)
	}

	*pos++

	if *pos < len(tokens) && tokens[*pos] == "WITH" {
		*pos++

		if *pos >= len(tokens) || !spdxExceptionIDs[tokens[*pos]] {
			return fmt.Errorf("unknown SPDX exception identifier in license expression")
		}

		*pos++
	}

	return nil
}

// LoadMetadata reads and validates a metadata JSON file. Unknown fields are
// rejected so a typo cannot silently drop a value.
func LoadMetadata(path string) (Metadata, error) {
	var m Metadata

	data, err := os.ReadFile(path)

	if err != nil {
		return m, err
	}

	if err := rejectDuplicateJSONKeys(data); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	
	if err := dec.Decode(&m); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}

	// Reject trailing garbage after the JSON document.
	var extra any
	
	if err := dec.Decode(&extra); err != io.EOF {
		return m, fmt.Errorf("%s: unexpected data after the JSON object", path)
	}

	if err := m.Validate(); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}

	return m, nil
}

// Validate checks the required fields and normalizes optional ones.
func (m *Metadata) Validate() error {
	required := []struct {
		name  string
		value *string
	}{
		{"name", &m.Name},
		{"summary", &m.Summary},
		{"description", &m.Description},
		{"license", &m.License},
	}

	for _, r := range required {
		*r.value = strings.TrimSpace(*r.value)

		if *r.value == "" {
			return fmt.Errorf("missing required field %q", r.name)
		}
	}

	m.PackageName = strings.TrimSpace(m.PackageName)

	if m.PackageName != "" && !packageNameRe.MatchString(m.PackageName) {
		return fmt.Errorf("invalid packageName %q", m.PackageName)
	}

	seenCategories := map[string]bool{}

	for i, c := range m.Categories {
		m.Categories[i] = strings.TrimSpace(c)

		if m.Categories[i] == "" {
			return fmt.Errorf("categories must not contain empty entries")
		}

		if seenCategories[m.Categories[i]] {
			return fmt.Errorf("duplicate category %q", m.Categories[i])
		}

		seenCategories[m.Categories[i]] = true
	}

	if err := validateLicenseExpression(m.License); err != nil {
		return fmt.Errorf("invalid license %q (expected an SPDX identifier or expression, e.g. MIT, Apache-2.0): %w", m.License, err)
	}

	m.SourceCode = strings.TrimSpace(m.SourceCode)
	m.IssueTracker = strings.TrimSpace(m.IssueTracker)
	m.WebSite = strings.TrimSpace(m.WebSite)
	m.AuthorName = strings.TrimSpace(m.AuthorName)
	m.AuthorEmail = strings.TrimSpace(m.AuthorEmail)
	m.AuthorWebSite = strings.TrimSpace(m.AuthorWebSite)
	m.Donate = strings.TrimSpace(m.Donate)

	for _, f := range []struct {
		name  string
		value string
	}{
		{"sourceCode", m.SourceCode},
		{"issueTracker", m.IssueTracker},
		{"webSite", m.WebSite},
		{"authorWebSite", m.AuthorWebSite},
		{"donate", m.Donate},
	} {
		if f.value != "" {
			if err := validateHTTPSURL(f.name, f.value); err != nil {
				return err
			}
		}
	}

	if m.AuthorEmail != "" && !isValidEmail(m.AuthorEmail) {
		return fmt.Errorf("invalid authorEmail %q", m.AuthorEmail)
	}

	m.RepoName = strings.TrimSpace(m.RepoName)

	if m.RepoName == "" {
		m.RepoName = m.Name
	}

	m.RepoDescription = strings.TrimSpace(m.RepoDescription)

	if m.RepoDescription == "" {
		m.RepoDescription = m.Summary
	}

	return nil
}

func validateHTTPSURL(name, value string) error {
	u, err := url.Parse(value)

	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("invalid %s %q (expected an https URL)", name, value)
	}

	return nil
}

func isValidEmail(s string) bool {
	if strings.ContainsAny(s, " \t\r\n") || strings.Count(s, "@") != 1 {
		return false
	}

	local, domain, _ := strings.Cut(s, "@")

	if local == "" || domain == "" || !strings.Contains(domain, ".") {
		return false
	}

	for _, label := range strings.Split(domain, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}

	tld := domain[strings.LastIndex(domain, ".")+1:]
	
	return len(tld) >= 2
}

// rejectDuplicateJSONKeys walks the top-level object and rejects repeated
// keys, which encoding/json would otherwise silently resolve last-wins.
func rejectDuplicateJSONKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))

	t, err := dec.Token()
	
	if err != nil {
		return err
	}

	d, ok := t.(json.Delim)
	
	if !ok || d != '{' {
		return fmt.Errorf("metadata must be a JSON object")
	}

	seen := map[string]bool{}
	
	for dec.More() {
		kt, err := dec.Token()

		if err != nil {
			return err
		}

		key, ok := kt.(string)

		if !ok {
			return fmt.Errorf("unexpected JSON token %v", kt)
		}

		if seen[key] {
			return fmt.Errorf("duplicate field %q", key)
		}

		seen[key] = true

		if err := skipJSONValue(dec); err != nil {
			return err
		}
	}

	_, err = dec.Token()

	return err
}

func skipJSONValue(dec *json.Decoder) error {
	t, err := dec.Token()

	if err != nil {
		return err
	}

	d, ok := t.(json.Delim)

	if !ok {
		return nil
	}

	switch d {
	case '{':
		for dec.More() {
			if _, err := dec.Token(); err != nil {
				return err
			}

			if err := skipJSONValue(dec); err != nil {
				return err
			}
		}

		_, err := dec.Token()

		return err
	case '[':
		for dec.More() {
			if err := skipJSONValue(dec); err != nil {
				return err
			}
		}

		_, err := dec.Token()
		
		return err
	default:
		return fmt.Errorf("unexpected delimiter %q", d)
	}
}
