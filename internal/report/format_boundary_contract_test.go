package report_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ben-ranford/lopper/internal/report"
	"github.com/xeipuuv/gojsonschema"
)

func TestReportTableViewRetainsCallerAggregates(t *testing.T) {
	formatter := report.NewFormatter()
	fixture := reportFormatBoundaryFixture(t)
	fixture.Summary = &report.Summary{DependencyCount: 9, UsedExportsCount: 8, TotalExportsCount: 10, UsedPercent: 80}
	page, err := formatter.FormatTableView(fixture)
	if err != nil || !strings.Contains(page, "Summary: 9 deps, Used/Total: 8/10 (80.0%)") {
		t.Fatalf("expected the supplied aggregate summary in the table view, got %q (%v)", page, err)
	}
	ordinary, err := formatter.Format(fixture, report.FormatTable)
	if err != nil || !strings.Contains(ordinary, "Summary: 1 deps, Used/Total: 1/3 (33.3%)") {
		t.Fatalf("expected the ordinary formatter to refresh the report summary, got %q (%v)", ordinary, err)
	}
}

func TestReportVEXJustificationFacadeRetainsCanonicalValues(t *testing.T) {
	if got := report.CycloneDXVEXJustification(" CODE_NOT_REACHABLE "); got != "code_not_reachable" {
		t.Fatalf("unexpected canonical justification %q", got)
	}
}

func TestReportFormatByteCompatibility(t *testing.T) {
	fixture := reportFormatBoundaryFixture(t)
	formatter := report.NewFormatter()
	for _, tc := range []struct {
		format report.Format
		want   string
	}{
		{report.FormatJSON, "1c8bd612ca884f67588c09b406e13d059b16d363fd2b3c93de60a841b740edc7"},
		{report.FormatCSV, "ad482cf1950d2d427b34ddff40096ce524df1f049ee073b0a50ae78d8ff176df"},
		{report.FormatSARIF, "dfe0de2cd1ee4f3efcdc93ae861bc17a557f2e4f73a1feabf249eb7e0e167839"},
		{report.FormatPRComment, "7970620c207f83d9c1afbc5710a7c5ceebbfe0bb28c2a3784052c1c2c6d9387c"},
		{report.FormatTable, "8ef1fe7be004c977bfda05221909473f67b107f7368b5d3e7f81ef1873c5b623"},
		{report.FormatCycloneDX, "f89c0a5cc2eda3866ad8086d0c06e8608cac7c778952142a3fb50b5aa4e2a46b"},
		{report.FormatSPDX, "f747968c41932786da8659b5f84e9181f908a982aa11d57696ae9a4da31f1ba7"},
		{report.FormatVEX, "3cd447ee805b6d2fb30ff10ac90c34087ec50a2e01a7700b97932d230a8ee0b5"},
	} {
		t.Run(string(tc.format), func(t *testing.T) {
			output, err := formatter.Format(fixture, tc.format)
			if err != nil {
				t.Fatalf("format report: %v", err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(output))); got != tc.want {
				t.Fatalf("serialized fixture digest = %s, want %s\n%s", got, tc.want, output)
			}
		})
	}
}

func TestFormatSARIFValidatesAgainstSchema(t *testing.T) {
	formatted, err := report.NewFormatter().Format(reportFormatBoundaryFixture(t), report.FormatSARIF)
	if err != nil {
		t.Fatalf("format sarif: %v", err)
	}

	schema, err := os.ReadFile(filepath.Join("..", "..", "testdata", "report", "sarif-2.1.0.schema.json"))
	if err != nil {
		t.Fatalf("read pinned SARIF schema: %v", err)
	}
	result, err := gojsonschema.Validate(gojsonschema.NewBytesLoader(schema), gojsonschema.NewStringLoader(formatted))
	if err != nil {
		t.Fatalf("validate sarif schema: %v", err)
	}
	if !result.Valid() {
		t.Fatalf("sarif output failed schema validation: %v", result.Errors())
	}
}

func reportFormatBoundaryFixture(t *testing.T) report.Report {
	t.Helper()
	dependency := report.DependencyReport{
		Language: "js-ts", Name: "sample-dep", UsedExportsCount: 1, TotalExportsCount: 3,
		UsedPercent: 100.0 / 3, EstimatedUnusedBytes: 160,
		Identity: &report.DependencyIdentity{
			Ecosystem: "npm", Name: "sample-dep", Version: "1.0.0",
			PURL: "pkg:npm/sample-dep@1.0.0", Source: "lockfile", Confidence: "high",
		},
		UnusedImports: []report.ImportUse{{
			Name: "other", Module: "sample-dep",
			Locations: []report.Location{{File: "src/index.js", Line: 2, Column: 5}},
		}},
		RuntimeUsage: &report.RuntimeUsage{LoadCount: 1, Correlation: report.RuntimeCorrelationOverlap},
		License:      &report.DependencyLicense{SPDX: "MIT", Source: "package.json"},
		Vulnerabilities: []report.VulnerabilityFinding{{
			AdvisoryID: "LOCAL-REPORT-FIXTURE", Package: "sample-dep", Source: "fixture",
			Severity: "high", Priority: "high", PriorityScore: 90, Reachable: true,
		}},
	}
	current := report.Report{
		SchemaVersion: report.SchemaVersion,
		GeneratedAt:   time.Date(2025, 3, 5, 10, 15, 0, 0, time.UTC),
		RepoPath:      ".",
		Scope:         &report.ScopeMetadata{Mode: "repo", Packages: []string{"."}},
		Dependencies:  []report.DependencyReport{dependency},
		Warnings:      []string{"fixture warning"},
		CoverageGaps:  []report.CoverageGap{{Code: "fixture-gap", Language: "js-ts", Path: "."}},
	}
	baseline := current
	previous := dependency
	previous.UsedExportsCount = 2
	previous.UsedPercent = 200.0 / 3
	previous.EstimatedUnusedBytes = 80
	previous.Vulnerabilities = nil
	baseline.Dependencies = []report.DependencyReport{previous}
	baseline.CoverageGaps = nil
	compared, err := report.ApplyBaselineWithKeys(current, baseline, "fixture-base", "fixture-head")
	if err != nil {
		t.Fatalf("apply baseline: %v", err)
	}
	return compared
}
