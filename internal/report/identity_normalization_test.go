package report

import "testing"

type identityNormalizationStringCase struct {
	name            string
	input           string
	wantCanonical   string
	wantVersionless string
	wantVersion     string
}

var sharedIdentityNormalizationCases = []identityNormalizationStringCase{
	{
		name:            "blank stays blank",
		input:           " \t ",
		wantCanonical:   "",
		wantVersionless: "",
		wantVersion:     "",
	},
	{
		name:            "non package URL stays trimmed",
		input:           " https://example.com/pkg ",
		wantCanonical:   "https://example.com/pkg",
		wantVersionless: "https://example.com/pkg",
		wantVersion:     "",
	},
	{
		name:            "ecosystem only packagist remains invalid",
		input:           "pkg:packagist",
		wantCanonical:   "pkg:packagist",
		wantVersionless: "pkg:packagist",
		wantVersion:     "",
	},
	{
		name:            "incomplete npm scope is preserved instead of mangled",
		input:           "pkg:npm/@scope",
		wantCanonical:   "pkg:npm/@scope",
		wantVersionless: "pkg:npm/@scope",
		wantVersion:     "",
	},
	{
		name:            "pep503 package name",
		input:           "pkg:pypi/My_Package.Name@1.2.3",
		wantCanonical:   "pkg:pypi/my-package-name@1.2.3",
		wantVersionless: "pkg:pypi/my-package-name",
		wantVersion:     "1.2.3",
	},
	{
		name:            "legacy encoded npm scope",
		input:           "pkg:npm/%40scope/lib@1.2.3",
		wantCanonical:   "pkg:npm/%40scope/lib@1.2.3",
		wantVersionless: "pkg:npm/%40scope/lib",
		wantVersion:     "1.2.3",
	},
	{
		name:            "incomplete scoped npm remains distinct",
		input:           "pkg:npm/@other",
		wantCanonical:   "pkg:npm/@other",
		wantVersionless: "pkg:npm/@other",
		wantVersion:     "",
	},
	{
		name:            "malformed non purl containing at remains trimmed",
		input:           " custom@value ",
		wantCanonical:   "custom@value",
		wantVersionless: "custom@value",
		wantVersion:     "",
	},
	{
		name:            "valid scoped npm version strips",
		input:           "pkg:npm/@scope/lib@1.2.3",
		wantCanonical:   "pkg:npm/%40scope/lib@1.2.3",
		wantVersionless: "pkg:npm/%40scope/lib",
		wantVersion:     "1.2.3",
	},
	{
		name:            "different incomplete scoped npm stays distinct",
		input:           "pkg:npm/@other",
		wantCanonical:   "pkg:npm/@other",
		wantVersionless: "pkg:npm/@other",
		wantVersion:     "",
	},
	{
		name:            "non purl string with at stays intact",
		input:           "name@not-a-purl",
		wantCanonical:   "name@not-a-purl",
		wantVersionless: "name@not-a-purl",
		wantVersion:     "",
	},
}

func runIdentityNormalizationStringCases(t *testing.T, fnName string, fn func(string) string, want func(identityNormalizationStringCase) string, cases []identityNormalizationStringCase) {
	t.Helper()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fn(tc.input); got != want(tc) {
				t.Fatalf("%s(%s) = %q, want %q", fnName, tc.name, got, want(tc))
			}
		})
	}
}

func wantCanonicalNormalizationCase(tc identityNormalizationStringCase) string {
	return tc.wantCanonical
}

func wantVersionlessNormalizationCase(tc identityNormalizationStringCase) string {
	return tc.wantVersionless
}

func wantPURLVersionNormalizationCase(tc identityNormalizationStringCase) string {
	return tc.wantVersion
}

func TestCanonicalPURLHandlesBlankNonPackageAndEcosystemOnlyValues(t *testing.T) {
	runIdentityNormalizationStringCases(t, "CanonicalPURL", CanonicalPURL, wantCanonicalNormalizationCase, sharedIdentityNormalizationCases[:4])
}

func TestCanonicalPURLNormalizesPypiNamesWithoutCollapsingMalformedInputs(t *testing.T) {
	runIdentityNormalizationStringCases(t, "CanonicalPURL", CanonicalPURL, wantCanonicalNormalizationCase, sharedIdentityNormalizationCases[4:8])
}

func TestVersionlessCanonicalPURLOnlyStripsSyntacticVersions(t *testing.T) {
	runIdentityNormalizationStringCases(t, "VersionlessCanonicalPURL", VersionlessCanonicalPURL, wantVersionlessNormalizationCase, sharedIdentityNormalizationCases[8:])
}

func TestPURLVersionOnlyReadsSyntacticVersions(t *testing.T) {
	runIdentityNormalizationStringCases(t, "PURLVersion", PURLVersion, wantPURLVersionNormalizationCase, sharedIdentityNormalizationCases)
}
