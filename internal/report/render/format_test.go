package render

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/report/internal/domain"

	reportbaseline "github.com/ben-ranford/lopper/internal/report/baseline"

	"github.com/ben-ranford/lopper/internal/report/model"
	"github.com/ben-ranford/lopper/internal/report/scoring"
)

const (
	unexpectedErrFmt         = "unexpected error: %v"
	formatTestGPL30OnlyUpper = "GPL-3.0-ONLY"
)

func assertOutputContains(t *testing.T, output string, values ...string) {
	t.Helper()
	for _, value := range values {
		if !strings.Contains(output, value) {
			t.Fatalf("expected output to contain %q", value)
		}
	}
}

func assertOutputNotContains(t *testing.T, output string, values ...string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(output, value) {
			t.Fatalf("expected output not to contain %q", value)
		}
	}
}

func sampleEffectivePolicy(source string, failOnIncrease, lowConfidence, minUsage int, usageWeight, impactWeight, confidenceWeight float64) *model.EffectivePolicy {
	return &model.EffectivePolicy{
		Sources: []string{source},
		Thresholds: model.EffectiveThresholds{
			FailOnIncreasePercent:             failOnIncrease,
			LowConfidenceWarningPercent:       lowConfidence,
			MinUsagePercentForRecommendations: minUsage,
		},
		RemovalCandidateWeights: model.RemovalCandidateWeights{
			Usage:      usageWeight,
			Impact:     impactWeight,
			Confidence: confidenceWeight,
		},
	}
}

func TestFormatTable(t *testing.T) {
	reportData := model.Report{
		UsageUncertainty: &model.UsageUncertainty{ConfirmedImportUses: 5, UncertainImportUses: 1},
		Scope: &model.ScopeMetadata{
			Mode:     "package",
			Packages: []string{".", "packages/a"},
		},
		EffectiveThresholds: &model.EffectiveThresholds{
			FailOnIncreasePercent:             2,
			LowConfidenceWarningPercent:       35,
			MinUsagePercentForRecommendations: 45,
			MaxUncertainImportCount:           1,
		},
		EffectivePolicy: sampleEffectivePolicy("repo", 2, 35, 45, 0.6, 0.2, 0.2),
		LanguageBreakdown: []model.LanguageSummary{
			{Language: "js-ts", DependencyCount: 1, UsedExportsCount: 2, TotalExportsCount: 10, UsedPercent: 20.0},
		},
		Dependencies: []model.DependencyReport{
			{
				Language:             "js-ts",
				Name:                 "lodash",
				UsedExportsCount:     2,
				TotalExportsCount:    10,
				EstimatedUnusedBytes: 1024,
				RuntimeUsage: &model.RuntimeUsage{
					LoadCount:   3,
					Correlation: model.RuntimeCorrelationOverlap,
				},
				TopUsedSymbols: []model.SymbolUsage{
					{Name: "map", Count: 3},
				},
			},
		},
	}
	reportData.EffectivePolicy.Sources = []string{"repo", "defaults"}

	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	expected := []string{
		"lodash",
		"Language",
		"Languages:",
		"Effective thresholds:",
		"Usage certainty: confirmed imports=5, uncertain imports=1",
		"Effective policy:",
		"Scope:",
		"mode: package",
		"packages: ., packages/a",
		"sources: repo > defaults",
		"map",
		"Runtime",
		"overlap (3 loads)",
	}
	assertOutputContains(t, output, expected...)
}

func TestFormatterFinalizesStaleDerivedState(t *testing.T) {
	reportData := model.Report{
		Dependencies: []model.DependencyReport{{Name: "dep", Language: "go", UsedExportsCount: 1, TotalExportsCount: 2}},
		Summary:      &model.Summary{DependencyCount: 99},
		LanguageBreakdown: []model.LanguageSummary{
			{Language: "preserved", DependencyCount: 77},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatJSON)
	if err != nil {
		t.Fatalf("format JSON: %v", err)
	}
	var serialized model.Report
	if err := json.Unmarshal([]byte(output), &serialized); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if serialized.Summary == nil || serialized.Summary.DependencyCount != 1 {
		t.Fatalf("expected serialized summary to be finalized, got %#v", serialized.Summary)
	}
	if len(serialized.LanguageBreakdown) != 1 || serialized.LanguageBreakdown[0].Language != "go" {
		t.Fatalf("expected serialized language breakdown to be finalized, got %#v", serialized.LanguageBreakdown)
	}
}

func TestFormatTableRuntimeUsageIncludesModuleContext(t *testing.T) {
	reportData := model.Report{
		Dependencies: []model.DependencyReport{
			{
				Language: "js-ts",
				Name:     "lodash",
				RuntimeUsage: &model.RuntimeUsage{
					LoadCount:   2,
					Correlation: model.RuntimeCorrelationOverlap,
					ParentModules: []model.RuntimeModuleUsage{
						{Module: "src/app.ts", Count: 2},
					},
					Entrypoints: []model.RuntimeModuleUsage{
						{Module: "src/main.ts", Count: 1},
					},
				},
			},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	assertOutputContains(t, output, "overlap (2 loads); parents: src/app.ts (2); entrypoints: src/main.ts")
}

func TestFormatJSON(t *testing.T) {
	reportData := model.Report{RepoPath: "."}
	output, err := NewFormatter().Format(reportData, FormatJSON)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	assertOutputContains(t, output, "repoPath")
}

func TestFormatJSONOmitsHiddenBaselineLocators(t *testing.T) {
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			Dependencies: []model.DependencyDelta{{
				Kind:            model.DependencyDeltaChanged,
				Name:            "duplicate",
				DependencyKey:   "hidden-key",
				CurrentOrdinal:  3,
				BaselineOrdinal: 1,
			}},
			NewReachableVulnerabilities: []model.VulnerabilityDelta{{
				Name:           "duplicate",
				AdvisoryID:     "GHSA-hidden",
				DependencyKey:  "hidden-key",
				CurrentOrdinal: 4,
			}},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatJSON)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if strings.Contains(output, "DependencyKey") || strings.Contains(output, "CurrentOrdinal") || strings.Contains(output, "BaselineOrdinal") || strings.Contains(output, "hidden-key") {
		t.Fatalf("expected internal baseline locators to stay out of public JSON, got %s", output)
	}
}

func TestFormatTableIncludesCodemodApplySummary(t *testing.T) {
	reportData := model.Report{
		Dependencies: []model.DependencyReport{
			{
				Name:              "lodash",
				UsedExportsCount:  1,
				TotalExportsCount: 1,
				UsedPercent:       100,
				Codemod: &model.CodemodReport{
					Mode: "apply",
					Apply: &model.CodemodApplyReport{
						AppliedFiles:   1,
						AppliedPatches: 2,
						SkippedFiles:   1,
						SkippedPatches: 1,
						FailedFiles:    1,
						FailedPatches:  1,
						BackupPath:     ".artifacts/lopper-codemod-backups/lodash.json",
						Results: []model.CodemodApplyResult{
							{File: "src/index.js", Status: "applied", PatchCount: 2},
							{File: "src/unsafe.js", Status: "skipped", PatchCount: 1, Message: "reason codes: alias-conflict"},
							{File: "src/bad.js", Status: "failed", PatchCount: 1, Message: "source line mismatch at src/bad.js:1"},
						},
					},
				},
			},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	expected := []string{
		"Codemod apply:",
		"dependency: lodash",
		"applied: 1 file(s), 2 patch(es)",
		"skipped: 1 file(s), 1 patch(es)",
		"failed: 1 file(s), 1 patch(es)",
		"backup: .artifacts/lopper-codemod-backups/lodash.json",
		"applied src/index.js (2 patch(es))",
	}
	assertOutputContains(t, output, expected...)
}

func TestFormatSARIF(t *testing.T) {
	reportData := sampleSARIFReport()

	output, err := NewFormatter().Format(reportData, FormatSARIF)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	assertOutputContains(t, output, "\"version\": \"2.1.0\"", "lopper/waste/unused-import", "src/main.ts")

	var payload map[string]any
	if err := json.Unmarshal([]byte(output), &payload); err != nil {
		t.Fatalf("expected valid SARIF JSON: %v", err)
	}
	if payload["version"] != "2.1.0" {
		t.Fatalf("expected SARIF version 2.1.0, got %#v", payload["version"])
	}
}

func TestFormatPRComment(t *testing.T) {
	runtimeDelta := &model.RuntimeDelta{
		Comparable:            true,
		BaselinePresent:       true,
		CurrentPresent:        true,
		BaselineLoadCount:     new(0),
		CurrentLoadCount:      new(2),
		LoadCountDelta:        new(2),
		BaselineCorrelation:   model.RuntimeCorrelationStaticOnly,
		CurrentCorrelation:    model.RuntimeCorrelationRuntimeOnly,
		NewRuntimeLoads:       true,
		RuntimeOnlyRegression: true,
	}
	runtimeRegression := model.DependencyDelta{Kind: model.DependencyDeltaChanged, Name: "runtime-only", Language: "js-ts", RuntimeDelta: runtimeDelta}
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			SummaryDelta: model.SummaryDelta{
				DependencyCountDelta: 2,
				UsedPercentDelta:     -1.2,
				WastePercentDelta:    1.2,
				UnusedBytesDelta:     1024,
			},
			Dependencies: []model.DependencyDelta{
				{Kind: model.DependencyDeltaChanged, Name: "lodash", Language: "js-ts", UsedPercentDelta: -2.5, UsedExportsCountDelta: -1, TotalExportsCountDelta: 0, EstimatedUnusedBytesDelta: 512},
			},
			Regressions: []model.DependencyDelta{
				{Kind: model.DependencyDeltaChanged, Name: "lodash", Language: "js-ts", WastePercentDelta: 2.5},
			},
			RuntimeRegressions: []model.DependencyDelta{runtimeRegression},
			UnchangedRows:      3,
		},
	}
	output, err := NewFormatter().Format(reportData, FormatPRComment)
	if err != nil {
		t.Fatalf("format pr-comment: %v", err)
	}
	assertOutputContains(t, output, "## Lopper (Delta)", "| Dependency count | +2 |", "| Estimated unused bytes | +1.0 KB |", "| Runtime regressions | 1 |", "### Runtime regressions", "runtime-only regression", "### Dependency deltas", "`lodash`", "+512.0 B")
}

func TestFormatPRCommentZeroDeltasAreUnsigned(t *testing.T) {
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			SummaryDelta: model.SummaryDelta{},
			Dependencies: []model.DependencyDelta{
				{Kind: model.DependencyDeltaChanged, Name: "same", Language: "js-ts"},
			},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatPRComment)
	if err != nil {
		t.Fatalf("format pr-comment with zero deltas: %v", err)
	}

	assertOutputContains(t, output, "| Dependency count | 0 |", "| Used percent | 0.0% |", "| Waste percent | 0.0% |", "| Estimated unused bytes | 0 B |", "| Known licenses | 0 |", "| Unknown licenses | 0 |", "| Denied licenses | 0 |", "| 1 | changed | `same` | js-ts | 0.0% | 0 | 0 | 0 B |")
	if strings.Contains(output, "+0") {
		t.Fatalf("expected zero deltas to render without a leading plus, got %q", output)
	}
}

func TestFormatPRCommentSanitizesDependencyAndLanguageMarkdown(t *testing.T) {
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			SummaryDelta: model.SummaryDelta{
				DependencyCountDelta: 1,
				UsedPercentDelta:     0,
			},
			Dependencies: []model.DependencyDelta{
				{
					Kind:                  model.DependencyDeltaAdded,
					Name:                  "safe`name\nwith|new-line\t<img src=x>\x1b[31m[link](https://example.com)",
					Language:              "js-ts\r\n<script>alert(1)</script>\t![img](https://example.com/img.png)",
					UsedPercentDelta:      0.1,
					UsedExportsCountDelta: 0,
				},
			},
			NewDeniedLicenses: []model.DeniedLicenseDelta{
				{
					Name:     "deny|dep",
					Language: "lang\x07",
					SPDX:     "GPL-3.0\n![badge](https://example.com/badge.svg)",
				},
			},
			RuntimeRegressions: []model.DependencyDelta{
				{
					Kind:     model.DependencyDeltaChanged,
					Name:     "runtime<dep>",
					Language: "lang[rt]",
					RuntimeDelta: &model.RuntimeDelta{
						Comparable:            true,
						BaselinePresent:       true,
						CurrentPresent:        true,
						RuntimeOnlyRegression: true,
					},
				},
			},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatPRComment)
	if err != nil {
		t.Fatalf("format pr-comment sanitizes dependency and language markdown: %v", err)
	}

	expectedContains := []string{
		"`safe'name\\nwith\\|new-line\\t<img src=x>\\x1b[31m[link](https://example.com)`",
		"js-ts\\n&lt;script&gt;alert(1)&lt;/script&gt;\\t!\\[img\\](https://example.com/img.png)",
		"| 1 | added | `safe'name\\nwith\\|new-line\\t<img src=x>\\x1b[31m[link](https://example.com)` | js-ts\\n&lt;script&gt;alert(1)&lt;/script&gt;\\t!\\[img\\](https://example.com/img.png) |",
		"| 1 | `deny\\|dep` | lang\\x07 | GPL-3.0\\n!\\[badge\\](https://example.com/badge.svg) |",
		"| 1 | `runtime<dep>` | lang\\[rt\\] | runtime-only regression |",
	}
	assertOutputContains(t, output, expectedContains...)
	assertOutputNotContains(t, output, "<script>", "![img](https://example.com/img.png)", "\x1b[31m", "safe'name\nwith")
}

func TestFormatPRCommentSanitizesAdvisoryMarkdownFields(t *testing.T) {
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			SummaryDelta: model.SummaryDelta{},
			NewReachableVulnerabilities: []model.VulnerabilityDelta{
				{
					Language:      "go|lang",
					Name:          "example.com/lib",
					AdvisoryID:    "GHSA-1234\n[click](https://example.com)",
					Severity:      "high<script>alert(1)</script>",
					VersionStatus: domain.VulnerabilityVersionUnknown,
					FixedVersion:  "1.2.3\t![badge](https://example.com/badge.svg)",
					Source:        "repo<details>boom</details>\x1f",
					Priority:      "critical",
					PriorityScore: 9.7,
				},
			},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatPRComment)
	if err != nil {
		t.Fatalf("format pr-comment sanitizes advisory fields: %v", err)
	}

	expectedContains := []string{
		"| 1 | `example.com/lib` | GHSA-1234\\n\\[click\\](https://example.com) | high&lt;script&gt;alert(1)&lt;/script&gt; | critical (9.7) | unevaluable | 1.2.3\\t!\\[badge\\](https://example.com/badge.svg) | repo&lt;details&gt;boom&lt;/details&gt;\\x1f |",
	}
	assertOutputContains(t, output, expectedContains...)
	assertOutputNotContains(t, output, "[click](https://example.com)", "![badge](https://example.com/badge.svg)", "<script>", "<details>", "\x1f")
}

func TestMarkdownCellsPreserveReadableContentAndRenderEmptyValues(t *testing.T) {
	t.Parallel()

	if got := markdownCodeCell(""); got != "-" {
		t.Fatalf("empty Markdown code cell = %q, want dash", got)
	}
	if got := escapeMarkdownTable(" \t "); got != "-" {
		t.Fatalf("blank Markdown table cell = %q, want dash", got)
	}
	if got := markdownCodeCell("lang[rt] <script> (9.7)"); got != "`lang[rt] <script> (9.7)`" {
		t.Fatalf("readable Markdown code cell = %q", got)
	}
	if got := escapeMarkdownTable("critical (9.7)"); got != "critical (9.7)" {
		t.Fatalf("readable Markdown table cell = %q", got)
	}
}

func TestFormatPRCommentNoBaseline(t *testing.T) {
	output, err := NewFormatter().Format(model.Report{}, FormatPRComment)
	if err != nil {
		t.Fatalf("format pr-comment without baseline: %v", err)
	}
	assertOutputContains(t, output, "## Lopper (Delta)", "_No baseline comparison available.")
}

func TestFormatPRCommentNoDependencyDeltas(t *testing.T) {
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			SummaryDelta:  model.SummaryDelta{},
			Dependencies:  nil,
			Regressions:   nil,
			Progressions:  nil,
			Added:         nil,
			Removed:       nil,
			UnchangedRows: 4,
		},
	}
	output, err := NewFormatter().Format(reportData, FormatPRComment)
	if err != nil {
		t.Fatalf("format pr-comment with no deltas: %v", err)
	}
	assertOutputContains(t, output, "_No dependency-surface deltas detected._")
}

func TestFormatPRCommentIncludesNewDeniedLicenses(t *testing.T) {
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			SummaryDelta: model.SummaryDelta{},
			NewDeniedLicenses: []model.DeniedLicenseDelta{
				{Name: "left-pad", Language: "js-ts", SPDX: formatTestGPL30OnlyUpper},
			},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatPRComment)
	if err != nil {
		t.Fatalf("format pr-comment denied licenses: %v", err)
	}
	assertOutputContains(t, output, "### Newly denied licenses", "left-pad", formatTestGPL30OnlyUpper)
}

func TestFormatEmptyAndWarnings(t *testing.T) {
	reportData := model.Report{
		Warnings: []string{"warning-1"},
		Scope:    &model.ScopeMetadata{Mode: "repo", Packages: []string{"."}},
		EffectiveThresholds: &model.EffectiveThresholds{
			FailOnIncreasePercent:             1,
			LowConfidenceWarningPercent:       40,
			MinUsagePercentForRecommendations: 35,
		},
		EffectivePolicy: sampleEffectivePolicy("defaults", 1, 40, 35, 0.5, 0.3, 0.2),
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	assertOutputContains(t, output, "No dependencies to report.", "Scope:", "mode: repo", "Warnings:", "fail_on_increase_percent", "Effective policy:")
}

func TestFormatTableEscapesMultilineWarnings(t *testing.T) {
	reportData := model.Report{
		Warnings: []string{"warning-line-1\nwarning-line-2", "warning-line-3\r\nwarning-line-4", "warning\twith\ttab"},
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	assertOutputContains(t, output, "- warning-line-1\\nwarning-line-2", "- warning-line-3\\nwarning-line-4", "- warning\\twith\\ttab")
}

func TestFormatTableSanitizesTerminalControlCharacters(t *testing.T) {
	reportData := model.Report{
		Scope: &model.ScopeMetadata{
			Mode:     "repo\x1b[31m",
			Packages: []string{"pkg\x1b[31m", "safe"},
		},
		Cache: &model.CacheMetadata{
			Enabled: true,
			Path:    "cache\x1b[31m",
			Invalidations: []model.CacheInvalidation{
				{Key: "key\x1b[31m", Reason: "reason\x1b[31m"},
			},
		},
		EffectivePolicy: &model.EffectivePolicy{
			Sources: []string{"policy\x1b[31m"},
			Thresholds: model.EffectiveThresholds{
				FailOnIncreasePercent:             1,
				LowConfidenceWarningPercent:       2,
				MinUsagePercentForRecommendations: 3,
				MaxUncertainImportCount:           4,
			},
			RemovalCandidateWeights: model.RemovalCandidateWeights{Usage: 0.5, Impact: 0.3, Confidence: 0.2},
			License: model.LicensePolicy{
				Deny: []string{"GPL\x1b[31m"},
			},
		},
		LanguageBreakdown: []model.LanguageSummary{
			{Language: "js\x1b[31m", DependencyCount: 1, UsedExportsCount: 1, TotalExportsCount: 1, UsedPercent: 100},
		},
		BaselineComparison: &model.BaselineComparison{
			BaselineKey: "base\x1b[31m",
			CurrentKey:  "cur\x1b[31m",
			NewDeniedLicenses: []model.DeniedLicenseDelta{
				{Language: "lang\x1b[31m", Name: "dep\x1b[31m", SPDX: "MIT\x1b[31m"},
			},
			Dependencies: []model.DependencyDelta{
				{Kind: model.DependencyDeltaChanged, Language: "delta\x1b[31m", Name: "dep\x1b[31m"},
			},
		},
		Dependencies: []model.DependencyReport{
			{
				Language:             "go\x1b[31m",
				Name:                 "dep\x1b[31m",
				UsedExportsCount:     1,
				TotalExportsCount:    2,
				UsedPercent:          50,
				EstimatedUnusedBytes: 1024,
				License:              &model.DependencyLicense{SPDX: "MIT\x1b[31m", Denied: true},
				Provenance:           &model.DependencyProvenance{Source: "manifest\x1b[31m", Signals: []string{"signal\x1b[31m"}},
				TopUsedSymbols:       []model.SymbolUsage{{Name: "sym\x1b[31m", Count: 2}},
				Codemod: &model.CodemodReport{
					Apply: &model.CodemodApplyReport{
						BackupPath: "backup\x1b[31m",
						Results: []model.CodemodApplyResult{
							{Status: "applied", File: "file\x1b[31m", Message: "msg\x1b[31m", PatchCount: 1},
						},
					},
				},
			},
		},
		Warnings: []string{"warn\x1b[31m"},
	}

	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf(unexpectedErrFmt, err)
	}
	if strings.Contains(output, "\x1b") {
		t.Fatalf("expected table output to strip terminal control characters, got %q", output)
	}
	assertOutputContains(t, output, `\x1b[31m`, "pkg\\x1b[31m", "cache\\x1b[31m", "warn\\x1b[31m")
}

func TestFormattingHelpersBytesAndSymbols(t *testing.T) {
	if got := formatBytes(0); got != "0 B" {
		t.Fatalf("unexpected 0-byte format: %q", got)
	}
	if got := formatBytes(1024); !strings.Contains(got, "KB") {
		t.Fatalf("expected KB format, got %q", got)
	}
	if got := formatBytes(-1024 * 1024); !strings.HasPrefix(got, "-") || !strings.Contains(got, "MB") {
		t.Fatalf("expected negative MB format, got %q", got)
	}
	if got := formatTopSymbols(nil); got != "-" {
		t.Fatalf("expected top symbols dash for empty list, got %q", got)
	}
	if got := formatTopSymbols([]model.SymbolUsage{{Name: "map", Count: 2}}); !strings.Contains(got, "map (2)") {
		t.Fatalf("expected symbol count annotation, got %q", got)
	}
}

func TestFormattingHelpersColumnSelection(t *testing.T) {
	if hasLanguageColumn([]model.DependencyReport{{Name: "x"}}) {
		t.Fatalf("did not expect language column without language values")
	}
	if hasRuntimeColumn([]model.DependencyReport{{Name: "x"}}) {
		t.Fatalf("did not expect runtime column without runtime data")
	}
	if !hasRuntimeColumn([]model.DependencyReport{{Name: "x", RuntimeUsage: &model.RuntimeUsage{LoadCount: 1}}}) {
		t.Fatalf("expected runtime column with runtime data")
	}
}

func TestFormattingHelpersLicenseFields(t *testing.T) {
	if got := formatDependencyLicense(nil); got != "unknown" {
		t.Fatalf("expected unknown license fallback, got %q", got)
	}
	if got := formatDependencyLicense(&model.DependencyLicense{SPDX: "MIT", Denied: true}); !strings.Contains(got, "denied") {
		t.Fatalf("expected denied license marker, got %q", got)
	}
	if got := formatDependencyLicense(&model.DependencyLicense{Unknown: true, Denied: true}); !strings.Contains(got, "denied") {
		t.Fatalf("expected denied marker for unknown denied license, got %q", got)
	}
}

func TestFormattingHelpersProvenanceFields(t *testing.T) {
	if got := formatDependencyProvenance(nil); got != "-" {
		t.Fatalf("expected dash for nil provenance, got %q", got)
	}
	if got := formatDependencyProvenance(&model.DependencyProvenance{Source: "local", Signals: []string{"manifest"}}); !strings.Contains(got, "manifest") {
		t.Fatalf("expected provenance signal rendering, got %q", got)
	}
	if got := formatDependencyProvenance(&model.DependencyProvenance{Source: "local"}); got != "local" {
		t.Fatalf("expected source-only provenance, got %q", got)
	}
	if got := formatDependencyProvenance(&model.DependencyProvenance{}); got != "-" {
		t.Fatalf("expected empty provenance to render dash, got %q", got)
	}
}

func TestFormatRuntimeUsageBranches(t *testing.T) {
	if got := formatRuntimeUsage(&model.RuntimeUsage{Correlation: model.RuntimeCorrelationRuntimeOnly}); !strings.Contains(got, "runtime-only") {
		t.Fatalf("expected runtime-only correlation, got %q", got)
	}
	if got := formatRuntimeUsage(&model.RuntimeUsage{}); !strings.Contains(got, "- (0 loads)") {
		t.Fatalf("expected missing correlation placeholder, got %q", got)
	}
}

func TestFormatUnknownFormat(t *testing.T) {
	if _, err := NewFormatter().Format(model.Report{}, Format("weird")); err == nil {
		t.Fatalf("expected unknown format error")
	}
}

func TestFormatTableUsesModelUsedPercentAndNoLanguageColumn(t *testing.T) {
	reportData := model.Report{
		Dependencies: []model.DependencyReport{
			{
				Name:              "dep",
				UsedExportsCount:  1,
				TotalExportsCount: 4,
				UsedPercent:       25,
			},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf("format table: %v", err)
	}
	if strings.Contains(output, "Language\tDependency") {
		t.Fatalf("did not expect language column for single-language anonymous rows")
	}
	if !strings.Contains(output, "25.0") {
		t.Fatalf("expected model used percent in output, got %q", output)
	}
}

func TestFormatBytesGB(t *testing.T) {
	value := int64(1024 * 1024 * 1024)
	if got := formatBytes(value); !strings.Contains(got, "GB") {
		t.Fatalf("expected GB output, got %q", got)
	}
}

func TestTopDependencyDeltasAndSignedBytesBranches(t *testing.T) {
	deltas := []model.DependencyDelta{
		{Name: "a", Language: "js", EstimatedUnusedBytesDelta: -200},
		{Name: "b", Language: "go", EstimatedUnusedBytesDelta: 100},
	}
	if got := topDependencyDeltas(deltas, 0); len(got) != 0 {
		t.Fatalf("expected nil deltas when limit <= 0, got %#v", got)
	}
	got := topDependencyDeltas(deltas, 10)
	if len(got) != 2 {
		t.Fatalf("expected full delta set when limit exceeds length, got %#v", got)
	}
	if got[0].Name != "a" {
		t.Fatalf("expected magnitude sort to prioritize biggest absolute delta, got %#v", got)
	}
	if signedBytes(-1024) != "-1.0 KB" {
		t.Fatalf("expected negative byte formatting branch")
	}
}

func TestSignedDeltaHelpersRenderZeroUnsigned(t *testing.T) {
	if got := signedInt(0); got != "0" {
		t.Fatalf("signedInt(0) = %q, want 0", got)
	}
	if got := signedPct(0); got != "0.0%" {
		t.Fatalf("signedPct(0) = %q, want 0.0%%", got)
	}
	if got := signedPct(math.Copysign(0, -1)); got != "0.0%" {
		t.Fatalf("signedPct(-0) = %q, want 0.0%%", got)
	}
	if got := signedPct(0.04); got != "0.0%" {
		t.Fatalf("signedPct(0.04) = %q, want 0.0%%", got)
	}
	if got := signedPct(-0.04); got != "0.0%" {
		t.Fatalf("signedPct(-0.04) = %q, want 0.0%%", got)
	}
	if got := signedPct(1.25); got != "+1.2%" {
		t.Fatalf("signedPct(1.25) = %q, want +1.2%%", got)
	}
	if got := signedPct(-1.25); got != "-1.2%" {
		t.Fatalf("signedPct(-1.25) = %q, want -1.2%%", got)
	}
	if got := signedBytes(0); got != "0 B" {
		t.Fatalf("signedBytes(0) = %q, want 0 B", got)
	}
}

func TestTopDependencyDeltasTieBreakers(t *testing.T) {
	deltas := []model.DependencyDelta{
		{Name: "b", Language: "z", EstimatedUnusedBytesDelta: 100},
		{Name: "a", Language: "a", EstimatedUnusedBytesDelta: -100},
		{Name: "c", Language: "a", EstimatedUnusedBytesDelta: 100},
	}
	got := topDependencyDeltas(deltas, 2)
	if len(got) != 2 {
		t.Fatalf("expected limited tie-breaker slice, got %#v", got)
	}
	if got[0].Language != "a" || got[0].Name != "a" {
		t.Fatalf("expected language/name tie-break ordering, got %#v", got)
	}
}

func TestFormatCandidateFields(t *testing.T) {
	candidate := &model.RemovalCandidate{
		Score:      87.34,
		Usage:      91.2,
		Impact:     45.6,
		Confidence: 78.9,
	}
	if got := formatCandidateScore(candidate); got != "87.3" {
		t.Fatalf("unexpected candidate score format: %q", got)
	}
	if got := formatScoreComponents(candidate); got != "U:91.2 I:45.6 C:78.9" {
		t.Fatalf("unexpected score components format: %q", got)
	}
}

func TestFormatReachabilityConfidence(t *testing.T) {
	if got := formatReachabilityConfidence(nil); got != "-" {
		t.Fatalf("expected nil reachability confidence to render as -, got %q", got)
	}
	if got := formatReachabilityConfidence(&model.ReachabilityConfidence{Score: 83.2}); got != "83.2" {
		t.Fatalf("unexpected score-only reachability confidence format: %q", got)
	}
	if got := formatReachabilityConfidence(&model.ReachabilityConfidence{Score: 83.2, Summary: "runtime overlap; export inventory"}); got != "83.2 (runtime overlap; export inventory)" {
		t.Fatalf("unexpected reachability confidence format: %q", got)
	}
}

func TestFormatTopSymbolsSingleCountOmitsCounter(t *testing.T) {
	if got := formatTopSymbols([]model.SymbolUsage{{Name: "uniq", Count: 1}}); got != "uniq" {
		t.Fatalf("expected single-count symbol without annotation, got %q", got)
	}
}

func TestFormatTableIncludesSummary(t *testing.T) {
	reportData := model.Report{
		Summary: &model.Summary{
			DependencyCount:   1,
			UsedExportsCount:  2,
			TotalExportsCount: 4,
			UsedPercent:       50,
			Reachability:      &model.ReachabilityRollup{Model: scoring.ReachabilityConfidenceModelV2, AverageScore: 88.2, LowestScore: 88.2, HighestScore: 88.2},
		},
		Dependencies: []model.DependencyReport{
			{Name: "dep", UsedExportsCount: 2, TotalExportsCount: 4, UsedPercent: 50, ReachabilityConfidence: &model.ReachabilityConfidence{Score: 88.2, Summary: "runtime overlap; export inventory"}},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf("format table with summary: %v", err)
	}
	if !strings.Contains(output, "Summary: 1 deps, Used/Total: 2/4 (50.0%)") {
		t.Fatalf("expected summary header in output, got %q", output)
	}
	if !strings.Contains(output, "Reachability confidence: avg=88.2 range=88.2-88.2 (reachability-v2)") {
		t.Fatalf("expected reachability rollup in output, got %q", output)
	}
	if !strings.Contains(output, "Reachability") || !strings.Contains(output, "88.2 (runtime overlap; export inventory)") {
		t.Fatalf("expected reachability column in output, got %q", output)
	}
}

func TestFormatTableIncludesCacheMetadata(t *testing.T) {
	reportData := model.Report{
		Cache: &model.CacheMetadata{
			Enabled:  true,
			Path:     "/tmp/lopper-cache",
			ReadOnly: true,
			Hits:     3,
			Misses:   1,
			Writes:   0,
			Invalidations: []model.CacheInvalidation{
				{Key: "js-ts:/repo", Reason: "input-changed"},
			},
		},
		Dependencies: []model.DependencyReport{
			{Name: "dep", UsedExportsCount: 2, TotalExportsCount: 4, UsedPercent: 50},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf("format table with cache metadata: %v", err)
	}
	if !strings.Contains(output, "Cache:") || !strings.Contains(output, "hits: 3") || !strings.Contains(output, "invalidation: js-ts:/repo (input-changed)") {
		t.Fatalf("expected cache metadata in output, got %q", output)
	}
}

func TestFormatTableIncludesBaselineComparison(t *testing.T) {
	runtimeRegression := model.DependencyDelta{
		Kind:     model.DependencyDeltaChanged,
		Language: "js-ts",
		Name:     "lodash",
		RuntimeDelta: &model.RuntimeDelta{
			Comparable:            true,
			BaselinePresent:       true,
			CurrentPresent:        true,
			LoadCountDelta:        new(2),
			NewRuntimeLoads:       true,
			RuntimeOnlyRegression: true,
		},
	}
	runtimeImprovement := model.DependencyDelta{
		Kind:     model.DependencyDeltaChanged,
		Language: "go",
		Name:     "zap",
		RuntimeDelta: &model.RuntimeDelta{
			Comparable:             true,
			BaselinePresent:        true,
			CurrentPresent:         true,
			LoadCountDelta:         new(-1),
			RemovedRuntimeLoads:    true,
			RuntimeOnlyImprovement: true,
		},
	}
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			BaselineKey: "commit:abc123",
			CurrentKey:  "commit:def456",
			SummaryDelta: model.SummaryDelta{
				WastePercentDelta: 1.5,
			},
			Dependencies: []model.DependencyDelta{
				{Kind: model.DependencyDeltaChanged, Language: "js-ts", Name: "lodash", WastePercentDelta: 3.5, UsedPercentDelta: -3.5},
			},
			Regressions: []model.DependencyDelta{
				{Kind: model.DependencyDeltaChanged, Language: "js-ts", Name: "lodash", WastePercentDelta: 3.5, UsedPercentDelta: -3.5},
			},
			RuntimeRegressions:  []model.DependencyDelta{runtimeRegression},
			RuntimeImprovements: []model.DependencyDelta{runtimeImprovement},
		},
		Dependencies: []model.DependencyReport{
			{Name: "lodash", Language: "js-ts", UsedExportsCount: 2, TotalExportsCount: 10, UsedPercent: 20},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf("format table with baseline comparison: %v", err)
	}
	if !strings.Contains(output, "Baseline comparison:") {
		t.Fatalf("expected baseline comparison section, got %q", output)
	}
	if !strings.Contains(output, "baseline_key: commit:abc123") {
		t.Fatalf("expected baseline key in output, got %q", output)
	}
	if !strings.Contains(output, "regression js-ts/lodash") {
		t.Fatalf("expected regression line in output, got %q", output)
	}
	assertOutputContains(t, output, "runtime_trace_delta: regressions 1, improvements 1", "runtime regression js-ts/lodash", "runtime improvement go/zap")
}

func TestFormatTableIncludesDeniedLicenseBaselineLines(t *testing.T) {
	reportData := model.Report{
		BaselineComparison: &model.BaselineComparison{
			SummaryDelta: model.SummaryDelta{
				KnownLicenseCountDelta:   1,
				UnknownLicenseCountDelta: -1,
				DeniedLicenseCountDelta:  1,
			},
			NewDeniedLicenses: []model.DeniedLicenseDelta{
				{Name: "pkg-a", Language: "js-ts", SPDX: formatTestGPL30OnlyUpper},
			},
		},
		Dependencies: []model.DependencyReport{
			{Name: "pkg-a", Language: "js-ts", UsedExportsCount: 1, TotalExportsCount: 1, UsedPercent: 100},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf("format table denied baseline lines: %v", err)
	}
	assertOutputContains(t, output, "license_delta:", "new denied license js-ts/pkg-a")
}

func TestFormatTableIncludesPolicyMergeTrace(t *testing.T) {
	reportData := model.Report{
		EffectivePolicy: &model.EffectivePolicy{
			Sources: []string{"cli", "repo", "defaults"},
			MergeTrace: []model.PolicyMergeTrace{
				{Field: "thresholds.fail_on_increase_percent", Source: "cli"},
				{Field: "license.fail_on_deny", Source: "repo"},
			},
			Thresholds: model.EffectiveThresholds{
				FailOnIncreasePercent: 5,
			},
			RemovalCandidateWeights: model.RemovalCandidateWeights{
				Usage: 0.5, Impact: 0.3, Confidence: 0.2,
			},
			License: model.LicensePolicy{FailOnDenied: true, IncludeRegistryProvenance: false},
		},
		Dependencies: []model.DependencyReport{
			{Name: "dep", UsedExportsCount: 1, TotalExportsCount: 1, UsedPercent: 100},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf("format table with policy merge trace: %v", err)
	}
	assertOutputContains(t, output, "merge_trace:", "thresholds.fail_on_increase_percent <= cli", "license.fail_on_deny <= repo")
}

func TestFormatJSONReturnsMarshalErrorForNonFiniteValue(t *testing.T) {
	reportData := model.Report{
		Dependencies: []model.DependencyReport{
			{
				Name: "dep",
				RemovalCandidate: &model.RemovalCandidate{
					Score: math.NaN(),
				},
			},
		},
	}
	if _, err := NewFormatter().Format(reportData, FormatJSON); err == nil {
		t.Fatalf("expected json marshal error for NaN candidate score")
	}
}

func TestFormatRuntimeUsageFallbacks(t *testing.T) {
	if got := formatRuntimeUsage(nil); got != "-" {
		t.Fatalf("expected runtime dash for nil usage, got %q", got)
	}
	if got := formatRuntimeUsage(&model.RuntimeUsage{LoadCount: 1, Correlation: model.RuntimeCorrelationOverlap}); !strings.Contains(got, "overlap") {
		t.Fatalf("expected explicit overlap correlation, got %q", got)
	}
	if got := formatRuntimeUsage(&model.RuntimeUsage{LoadCount: 0}); !strings.Contains(got, "- (0 loads)") {
		t.Fatalf("expected missing correlation placeholder, got %q", got)
	}
	if got := formatRuntimeDelta(&model.RuntimeDelta{BaselinePresent: false, CurrentPresent: true}); !strings.Contains(got, "baseline runtime data missing") {
		t.Fatalf("expected missing baseline runtime delta message, got %q", got)
	}
	if got := formatRuntimeDelta(nil); got != "-" {
		t.Fatalf("expected nil runtime delta placeholder, got %q", got)
	}
	if got := formatRuntimeDelta(&model.RuntimeDelta{BaselinePresent: true, CurrentPresent: false}); !strings.Contains(got, "current runtime data missing") {
		t.Fatalf("expected missing current runtime delta message, got %q", got)
	}
	if got := formatRuntimeDelta(&model.RuntimeDelta{}); got != "not comparable" {
		t.Fatalf("expected generic non-comparable runtime delta message, got %q", got)
	}
	if got := formatRuntimeDelta(&model.RuntimeDelta{
		Comparable:          true,
		BaselinePresent:     true,
		CurrentPresent:      true,
		LoadCountDelta:      new(1),
		BaselineCorrelation: model.RuntimeCorrelationStaticOnly,
		CurrentCorrelation:  model.RuntimeCorrelationOverlap,
		ModulesChanged:      []model.RuntimeModuleDelta{{Module: "module", BaselineCount: 1, CurrentCount: 2, CountDelta: 1}},
		ParentModulesAdded:  []model.RuntimeModuleDelta{{Module: "parent", CurrentCount: 1, CountDelta: 1}},
		EntrypointsChanged:  []model.RuntimeModuleDelta{{Module: "entry", BaselineCount: 1, CurrentCount: 2, CountDelta: 1}},
	}); !strings.Contains(got, "loads +1") || !strings.Contains(got, "correlation static-only -> overlap") || !strings.Contains(got, "modules changed") || !strings.Contains(got, "parent modules changed") || !strings.Contains(got, "entrypoints changed") {
		t.Fatalf("expected formatted runtime delta details, got %q", got)
	}
	if got := formatRuntimeDelta(&model.RuntimeDelta{
		Comparable:             true,
		BaselinePresent:        true,
		CurrentPresent:         true,
		RemovedRuntimeLoads:    true,
		RuntimeOnlyImprovement: true,
	}); !strings.Contains(got, "removed runtime loads") || !strings.Contains(got, "runtime-only improvement") {
		t.Fatalf("expected removed/improvement runtime delta details, got %q", got)
	}
	if got := formatRuntimeDelta(&model.RuntimeDelta{Comparable: true, BaselinePresent: true, CurrentPresent: true}); got != "no runtime delta" {
		t.Fatalf("expected no runtime delta message, got %q", got)
	}
}

func TestRuntimeDeltaSortingAndFormatting(t *testing.T) {
	if got := topRuntimeDeltas(nil, 3); len(got) != 0 {
		t.Fatalf("expected empty top runtime deltas for nil input, got %#v", got)
	}
	if got := topRuntimeDeltas([]model.DependencyDelta{{Name: "x"}}, 0); len(got) != 0 {
		t.Fatalf("expected empty top runtime deltas for zero limit, got %#v", got)
	}

	input := []model.DependencyDelta{
		{Name: "b", Language: "go", RuntimeDelta: &model.RuntimeDelta{LoadCountDelta: new(-5)}},
		{Name: "a", Language: "go", RuntimeDelta: &model.RuntimeDelta{LoadCountDelta: new(5)}},
		{Name: "c", Language: "js-ts", RuntimeDelta: &model.RuntimeDelta{LoadCountDelta: new(1)}},
	}
	got := topRuntimeDeltas(input, 2)
	if len(got) != 2 || got[0].Name != "a" || got[1].Name != "b" {
		t.Fatalf("expected runtime delta sorting by magnitude then name, got %#v", got)
	}
	if got := reportbaseline.RuntimeDeltaLoadCount(nil); got != 0 {
		t.Fatalf("expected nil runtime delta load count to be zero, got %d", got)
	}
}

func TestTopWasteDeltasSortingAndLimit(t *testing.T) {
	if got := topWasteDeltas(nil, 3); len(got) != 0 {
		t.Fatalf("expected nil for empty deltas, got %#v", got)
	}
	if got := topWasteDeltas([]model.DependencyDelta{{Name: "x", WastePercentDelta: 1}}, 0); len(got) != 0 {
		t.Fatalf("expected nil when limit is zero, got %#v", got)
	}

	input := []model.DependencyDelta{
		{Name: "c", Language: "js-ts", WastePercentDelta: 1},
		{Name: "a", Language: "go", WastePercentDelta: -5},
		{Name: "b", Language: "go", WastePercentDelta: 5},
		{Name: "d", Language: "python", WastePercentDelta: 2},
	}
	got := topWasteDeltas(input, 3)
	if len(got) != 3 {
		t.Fatalf("expected top 3 deltas, got %#v", got)
	}
	if got[0].Language != "go" || got[0].Name != "a" {
		t.Fatalf("expected tie-break by language/name for equal magnitudes, got %#v", got[0])
	}
	if got[1].Language != "go" || got[1].Name != "b" {
		t.Fatalf("expected second tie-break result to be go/b, got %#v", got[1])
	}
}

func TestFormatTableRuntimeColumnWithoutLanguage(t *testing.T) {
	reportData := model.Report{
		Dependencies: []model.DependencyReport{
			{
				Name:              "dep",
				UsedExportsCount:  1,
				TotalExportsCount: 2,
				UsedPercent:       50,
				RuntimeUsage: &model.RuntimeUsage{
					LoadCount:   1,
					Correlation: model.RuntimeCorrelationOverlap,
				},
			},
		},
	}
	output, err := NewFormatter().Format(reportData, FormatTable)
	if err != nil {
		t.Fatalf("format table: %v", err)
	}
	if !strings.Contains(output, "Runtime") {
		t.Fatalf("expected runtime column in table output, got %q", output)
	}
	if strings.Contains(output, "Language\tDependency") {
		t.Fatalf("did not expect language column in single-language runtime table")
	}
}
