package report

import (
	"slices"
	"testing"
	"time"
)

func TestReportIdentityFacade(t *testing.T) {
	ecosystem := CanonicalPackageEcosystem(" npm ")
	name := CanonicalPackageNameForEcosystem(ecosystem, "sample-dep")
	purl := BuildCanonicalPURL(ecosystem, "", name, "1.0.0")
	if !ValidNPMPackageName(name) || CanonicalPURL(purl) != purl || purl != "pkg:npm/sample-dep@1.0.0" {
		t.Fatalf("expected a canonical npm identity, got %q", purl)
	}
	if got := VersionlessCanonicalPURL(purl); got != "pkg:npm/sample-dep" {
		t.Fatalf("expected an identity without a version, got %q", got)
	}
	if cmp, ok := CompareSemanticVersions(PURLVersion(purl), "1.1.0"); !ok || cmp >= 0 {
		t.Fatalf("expected the fixture version to precede 1.1.0, got %d and %t", cmp, ok)
	}
}

func TestReportLicenseFacade(t *testing.T) {
	dependencies := []DependencyReport{{Name: "known", License: &DependencyLicense{SPDX: "MIT"}}, {Name: "unknown"}}
	NormalizeDependencyLicenses(dependencies)
	deny := SortedDenyList([]string{"mit", NormalizeSPDXID(" mit ")})
	ApplyLicensePolicy(dependencies, deny)
	if !slices.Equal(deny, []string{"MIT"}) || CountDeniedLicenses(dependencies) != 1 || !dependencies[1].License.Unknown {
		t.Fatalf("expected normalized policy and one denied license, got %v and %#v", deny, dependencies)
	}
}

func TestReportCollectionFacade(t *testing.T) {
	warnings := SortedUniqueTrimmedStrings([]string{" second ", "first", "first"})
	if !slices.Equal(warnings, []string{"first", "second"}) {
		t.Fatalf("unexpected canonical warnings: %v", warnings)
	}
	SortByStringKeys(warnings, func(value string) string { return value })
	if !slices.Equal(warnings, []string{"first", "second"}) {
		t.Fatalf("unexpected ordering: %v", warnings)
	}
	items := []RuntimeSymbolUsage{{Symbol: "first", Count: 1}, {Symbol: "second", Count: 2}}
	top := TopRuntimeSymbols(items, func(left, right RuntimeSymbolUsage) bool { return left.Symbol < right.Symbol })
	if len(top) != 2 || top[0].Symbol != "second" || RecommendationPriorityRank("high") >= RecommendationPriorityRank("low") {
		t.Fatalf("unexpected runtime symbol or recommendation ordering: %v", top)
	}
	gaps := StableCoverageGaps([]CoverageGap{{Code: " fixture ", Path: "."}})
	if len(gaps) != 1 || gaps[0].Code != "fixture" {
		t.Fatalf("expected one normalized gap, got %v", gaps)
	}
}

func TestReportAdvisoryFacade(t *testing.T) {
	fixture := Report{Dependencies: []DependencyReport{{Name: "sample-dep", Language: "js-ts"}}}
	AnnotateVulnerabilities(&fixture, []VulnerabilityAdvisory{{ID: "LOCAL-FIXTURE", Package: "sample-dep", Ecosystem: "npm", Severity: "high"}})
	if got := ApplyVulnerabilityExceptions(&fixture, nil, time.Unix(0, 0).UTC()); len(got) != 0 {
		t.Fatalf("expected absent exceptions to leave findings without diagnostics, got %v", got)
	}
	findings := fixture.Dependencies[0].Vulnerabilities
	if len(findings) != 1 || FindingSuppressedByException(findings[0]) {
		t.Fatalf("expected one visible advisory finding, got %#v", findings)
	}
	priority := NormalizeVulnerabilityPriorityThreshold(" HIGH ")
	if priority != VulnerabilityPriorityHigh || !ValidVulnerabilityPriorityThreshold(priority) || !VulnerabilityPriorityMeetsThreshold(priority, VulnerabilityPriorityMedium) {
		t.Fatalf("expected the high priority to meet a medium threshold, got %q", priority)
	}
}

func TestReportSummaryFacade(t *testing.T) {
	fixture := Report{Dependencies: []DependencyReport{{Language: "go", Name: "sample", UsedExportsCount: 1, TotalExportsCount: 2}}}
	FinalizeDerivedState(&fixture)
	if fixture.Summary == nil || *fixture.Summary != *ComputeSummary(fixture.Dependencies) {
		t.Fatalf("unexpected derived summary: %#v", fixture.Summary)
	}
	if got := ComputeLanguageBreakdown(fixture.Dependencies); !slices.Equal(got, fixture.LanguageBreakdown) || len(got) != 1 {
		t.Fatalf("unexpected derived language breakdown: %#v", got)
	}
}
