package domain

import "testing"

func TestValidNPMPackageNameDistinguishesScopedCoordinates(t *testing.T) {
	for _, name := range []string{"simple", "@scope/package"} {
		if !ValidNPMPackageName(name) {
			t.Errorf("valid npm coordinate rejected: %q", name)
		}
	}
	for _, name := range []string{"@scope", "scope/package"} {
		if ValidNPMPackageName(name) {
			t.Errorf("invalid npm coordinate accepted: %q", name)
		}
	}
}

func TestVersionlessCanonicalPURLPreservesPlainIdentity(t *testing.T) {
	if got := VersionlessCanonicalPURL("sample-dep"); got != "sample-dep" {
		t.Fatalf("expected the existing plain identity fallback, got %q", got)
	}
}

func TestCompareSemanticVersionsRequiresBothVersions(t *testing.T) {
	if _, ok := CompareSemanticVersions("", "1.2.3"); ok {
		t.Fatal("an absent version has no semantic ordering")
	}
}

func TestCanonicalizePURLVersionPreservesInvalidEscape(t *testing.T) {
	if got := canonicalizePURLVersion("1.0%zz"); got != "@1.0%zz" {
		t.Fatalf("canonicalizePURLVersion() should preserve an invalid escape for its caller to reject, got %q", got)
	}
}

func TestCanonicalizePURLPathPreservesUnvalidatedInput(t *testing.T) {
	for _, tc := range []struct {
		ecosystem string
		path      string
	}{
		{ecosystem: "npm", path: ""},
		{ecosystem: "npm", path: "/%xx"},
		{ecosystem: "npm", path: "/@unpaired"},
		{ecosystem: "pypi", path: "/invalid/namespace"},
	} {
		if got := canonicalizePURLPath(tc.ecosystem, tc.path); got != tc.path {
			t.Errorf("canonicalizePURLPath(%q, %q) = %q, want unchanged input", tc.ecosystem, tc.path, got)
		}
	}
}

func TestBuildCanonicalPURL(t *testing.T) {
	for _, testCase := range []struct {
		ecosystem, namespace, name, version, want string
	}{
		{"npm", "", "@scope/package", "1.0.0", "pkg:npm/%40scope/package@1.0.0"},
		{"npm", "@scope", "package", "1.0.0", "pkg:npm/%40scope/package@1.0.0"},
		{"npm", "", "package", "release@stable", "pkg:npm/package@release%40stable"},
		{"composer", "", "acme/library", "1.0.0", "pkg:composer/acme/library@1.0.0"},
		{"packagist", "", "acme/library", "1.0.0", "pkg:composer/acme/library@1.0.0"},
		{"maven", "org.example", "library", "1.0.0", "pkg:maven/org.example/library@1.0.0"},
		{"golang", "", "example.com/acme/library", "v1.0.0", "pkg:golang/example.com/acme/library@v1.0.0"},
		{"pypi", "", "My_Package.Name", "1.0.0", "pkg:pypi/my-package-name@1.0.0"},
		{"npm", "", "", "1.0.0", ""},
		{"npm", "", "@scope", "1.0.0", ""},
		{"npm", "", "@scope/package/extra", "1.0.0", ""},
		{"npm", "@scope", "package/extra", "1.0.0", ""},
		{"npm", "", "package/extra", "1.0.0", ""},
		{"npm", "", "@/package", "1.0.0", ""},
		{"npm", "@", "package", "1.0.0", ""},
		{"npm", "", "@scope/package@extra", "1.0.0", ""},
		{"npm", "@scope", "package@extra", "1.0.0", ""},
		{"npm", "@scope", "package extra", "1.0.0", ""},
		{"npm", "scope", "package", "1.0.0", ""},
		{"pypi", "namespace", "package", "1.0.0", ""},
		{"composer", "", "acme", "1.0.0", ""},
		{"invalid_type", "", "library", "1.0.0", ""},
	} {
		got := BuildCanonicalPURL(testCase.ecosystem, testCase.namespace, testCase.name, testCase.version)
		if got != testCase.want {
			t.Fatalf("BuildCanonicalPURL(%q, %q, %q, %q) = %q, want %q", testCase.ecosystem, testCase.namespace, testCase.name, testCase.version, got, testCase.want)
		}
		if got != "" && CanonicalPURL(got) != got {
			t.Fatalf("BuildCanonicalPURL(%q, %q, %q, %q) did not produce a canonical PURL: %q", testCase.ecosystem, testCase.namespace, testCase.name, testCase.version, got)
		}
	}
}

func TestCanonicalPURLNormalizesComposerAliasesAndLegacyEscapedSlashPaths(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "packagist alias",
			input: "pkg:packagist/acme/lib@1.2.3",
			want:  "pkg:composer/acme/lib@1.2.3",
		},
		{
			name:  "legacy escaped slash preserves version qualifiers and fragment",
			input: "pkg:composer/acme%2Flib@1.2.3?repository_url=https://repo.example/pkg#docs",
			want:  "pkg:composer/acme/lib@1.2.3?repository_url=https://repo.example/pkg#docs",
		},
		{
			name:  "npm scope remains encoded",
			input: "pkg:npm/@scope/lib@1.0.0",
			want:  "pkg:npm/%40scope/lib@1.0.0",
		},
		{
			name:  "literal plus remains build metadata",
			input: "pkg:golang/example.com/acme/lib@v1.2.3+incompatible",
			want:  "pkg:golang/example.com/acme/lib@v1.2.3%2Bincompatible",
		},
		{
			name:  "encoded plus remains canonical",
			input: "pkg:golang/example.com/acme/lib@v1.2.3%2Bincompatible",
			want:  "pkg:golang/example.com/acme/lib@v1.2.3%2Bincompatible",
		},
	} {
		if got := CanonicalPURL(tc.input); got != tc.want {
			t.Fatalf("CanonicalPURL(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCanonicalPackageNameForEcosystemNormalizesPEP503Names(t *testing.T) {
	for _, input := range []string{"My_Package", "my.package", "my-package"} {
		if got := CanonicalPackageNameForEcosystem("pypi", input); got != "my-package" {
			t.Fatalf("CanonicalPackageNameForEcosystem(pypi, %q) = %q, want %q", input, got, "my-package")
		}
	}
	if got := CanonicalPackageNameForEcosystem("npm", "My_Package"); got != "my_package" {
		t.Fatalf("expected non-PyPI ecosystems to keep package separators, got %q", got)
	}
	if got := CanonicalPackageNameForEcosystem("pypi", " \t "); got != "" {
		t.Fatalf("expected blank package names to stay empty after normalization, got %q", got)
	}
}

func TestCanonicalPackageEcosystemNormalizesRubyAndElixirAliases(t *testing.T) {
	for _, alias := range []string{"ruby", "rubygems", "gem"} {
		if got := CanonicalPackageEcosystem(alias); got != "gem" {
			t.Fatalf("CanonicalPackageEcosystem(%q) = %q, want gem", alias, got)
		}
	}
	for _, alias := range []string{"elixir", "hex"} {
		if got := CanonicalPackageEcosystem(alias); got != "hex" {
			t.Fatalf("CanonicalPackageEcosystem(%q) = %q, want hex", alias, got)
		}
	}
}

func TestVersionlessCanonicalPURLRemovesVersionsButKeepsQualifiers(t *testing.T) {
	if got := VersionlessCanonicalPURL("pkg:composer/acme%2Flib@1.2.3?repository_url=https://repo.example/pkg#docs"); got != "pkg:composer/acme/lib?repository_url=https://repo.example/pkg#docs" {
		t.Fatalf("VersionlessCanonicalPURL() should drop the version while preserving canonical path, query, and fragment, got %q", got)
	}
	if got := VersionlessCanonicalPURL(" \t "); got != "" {
		t.Fatalf("expected blank PURLs to stay blank after version stripping, got %q", got)
	}
}

func TestInvalidPURLInputsRemainUnchanged(t *testing.T) {
	cases := []struct {
		name, input, wantCanonical, wantVersionless, wantVersion string
	}{
		{
			name:            "missing type",
			input:           "pkg:/foo@1",
			wantCanonical:   "pkg:/foo@1",
			wantVersionless: "pkg:/foo@1",
			wantVersion:     "",
		},
		{
			name:            "missing name after type",
			input:           "pkg:npm",
			wantCanonical:   "pkg:npm",
			wantVersionless: "pkg:npm",
			wantVersion:     "",
		},
		{
			name:            "missing name after slash",
			input:           "pkg:npm/",
			wantCanonical:   "pkg:npm/",
			wantVersionless: "pkg:npm/",
			wantVersion:     "",
		},
		{
			name:            "double slash malformed separator",
			input:           "pkg:npm//foo@1",
			wantCanonical:   "pkg:npm//foo@1",
			wantVersionless: "pkg:npm//foo@1",
			wantVersion:     "",
		},
		{
			name:            "invalid percent escape in name",
			input:           "pkg:npm/%zz@1",
			wantCanonical:   "pkg:npm/%zz@1",
			wantVersionless: "pkg:npm/%zz@1",
			wantVersion:     "",
		},
		{
			name:            "invalid percent escape in version",
			input:           "pkg:npm/foo@1%zz",
			wantCanonical:   "pkg:npm/foo@1%zz",
			wantVersionless: "pkg:npm/foo@1%zz",
			wantVersion:     "",
		},
		{
			name:            "invalid percent escape in query",
			input:           "pkg:npm/foo@1?key=%zz",
			wantCanonical:   "pkg:npm/foo@1?key=%zz",
			wantVersionless: "pkg:npm/foo@1?key=%zz",
			wantVersion:     "",
		},
		{
			name:            "invalid percent escape in fragment",
			input:           "pkg:npm/foo@1#frag=%zz",
			wantCanonical:   "pkg:npm/foo@1#frag=%zz",
			wantVersionless: "pkg:npm/foo@1#frag=%zz",
			wantVersion:     "",
		},
		{
			name:            "type starts with digit",
			input:           "pkg:1npm/foo@1.0.0",
			wantCanonical:   "pkg:1npm/foo@1.0.0",
			wantVersionless: "pkg:1npm/foo@1.0.0",
			wantVersion:     "",
		},
		{
			name:            "type starts with punctuation",
			input:           "pkg:-npm/foo@1.0.0",
			wantCanonical:   "pkg:-npm/foo@1.0.0",
			wantVersionless: "pkg:-npm/foo@1.0.0",
			wantVersion:     "",
		},
		{
			name:            "type contains underscore",
			input:           "pkg:np_m/foo@1.0.0",
			wantCanonical:   "pkg:np_m/foo@1.0.0",
			wantVersionless: "pkg:np_m/foo@1.0.0",
			wantVersion:     "",
		},
		{
			name:            "type contains illegal character",
			input:           "pkg:np!m/foo@1.0.0",
			wantCanonical:   "pkg:np!m/foo@1.0.0",
			wantVersionless: "pkg:np!m/foo@1.0.0",
			wantVersion:     "",
		},
		{
			name:            "type too short",
			input:           "pkg:p/foo@1.0.0",
			wantCanonical:   "pkg:p/foo@1.0.0",
			wantVersionless: "pkg:p/foo@1.0.0",
			wantVersion:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanonicalPURL(tc.input); got != tc.wantCanonical {
				t.Errorf("canonical PURL for %q = %q, want %q", tc.input, got, tc.wantCanonical)
			}
			if got := VersionlessCanonicalPURL(tc.input); got != tc.wantVersionless {
				t.Errorf("versionless canonical PURL for %q = %q, want %q", tc.input, got, tc.wantVersionless)
			}
			if got := PURLVersion(tc.input); got != tc.wantVersion {
				t.Errorf("version in PURL %q = %q, want %q", tc.input, got, tc.wantVersion)
			}
		})
	}
}

func TestInvalidPURLInputsRemainDistinct(t *testing.T) {
	for _, pair := range []struct {
		name  string
		left  string
		right string
	}{
		{name: "missing type collision pair", left: "pkg:/foo@1", right: "pkg:/foo@2"},
		{name: "invalid escape collision pair", left: "pkg:npm/%zz@1", right: "pkg:npm/%2G@1"},
		{name: "invalid suffix collision pair", left: "pkg:npm/foo@1?key=%zz", right: "pkg:npm/foo@2?key=%zz"},
	} {
		t.Run(pair.name, func(t *testing.T) {
			if got := VersionlessCanonicalPURL(pair.left); got != pair.left {
				t.Fatalf("VersionlessCanonicalPURL(%q) = %q, want unchanged invalid input", pair.left, got)
			}
			if got := VersionlessCanonicalPURL(pair.right); got != pair.right {
				t.Fatalf("VersionlessCanonicalPURL(%q) = %q, want unchanged invalid input", pair.right, got)
			}
			if VersionlessCanonicalPURL(pair.left) == VersionlessCanonicalPURL(pair.right) {
				t.Fatalf("expected invalid PURL collision pair to remain distinct: %q vs %q", pair.left, pair.right)
			}
		})
	}
}

func TestCompareSemanticVersionsRejectsInvalidValues(t *testing.T) {
	if got, ok := CompareSemanticVersions("V1.2.3", "1.2.3"); !ok || got != 0 {
		t.Fatalf("expected uppercase semantic versions to normalize and compare equal, got (%d, %t)", got, ok)
	}
	if got, ok := CompareSemanticVersions("version-one", "1.2.3"); ok || got != 0 {
		t.Fatalf("expected invalid semantic versions to be rejected, got (%d, %t)", got, ok)
	}
}
