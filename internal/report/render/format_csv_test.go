package render

import (
	"encoding/csv"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ben-ranford/lopper/internal/report/internal/domain"

	"github.com/ben-ranford/lopper/internal/report/model"
)

const testJSONEncodingModule = "encoding/json"

func TestFormatCSV(t *testing.T) {
	reportData := model.Report{
		SchemaVersion: model.SchemaVersion,
		GeneratedAt:   time.Date(2026, time.March, 30, 12, 34, 56, 0, time.UTC),
		RepoPath:      "/repo",
		Scope: &model.ScopeMetadata{
			Mode:     "package",
			Packages: []string{"packages/z", "packages/a"},
		},
		Dependencies: []model.DependencyReport{
			{
				Language:             "python",
				Name:                 "zeta",
				UsedExportsCount:     0,
				TotalExportsCount:    0,
				EstimatedUnusedBytes: 64,
			},
			{
				Language:             "go",
				Name:                 "alpha",
				UsedExportsCount:     2,
				TotalExportsCount:    4,
				UsedPercent:          50,
				EstimatedUnusedBytes: 2048,
				TopUsedSymbols: []model.SymbolUsage{
					{Name: "Println", Module: "fmt", Count: 2},
					{Name: "render", Count: 5},
				},
				UsedImports: []model.ImportUse{
					{Name: "Println", Module: "fmt"},
					{Name: "NewDecoder", Module: testJSONEncodingModule},
				},
				UnusedImports: []model.ImportUse{
					{Name: "Marshal", Module: testJSONEncodingModule},
				},
				UnusedExports: []model.SymbolRef{
					{Name: "Hidden", Module: "internal/alpha"},
				},
				RiskCues: []model.RiskCue{
					{Code: "deprecated-api", Severity: "medium"},
					{Code: "native-build", Severity: "high"},
				},
				Recommendations: []model.Recommendation{
					{Code: "trim-dependency", Priority: "medium"},
					{Code: "audit-runtime", Priority: "high"},
				},
				RuntimeUsage: &model.RuntimeUsage{
					LoadCount:   3,
					Correlation: model.RuntimeCorrelationOverlap,
					RuntimeOnly: true,
					Modules: []model.RuntimeModuleUsage{
						{Module: "alpha/runtime", Count: 1},
						{Module: "alpha/core", Count: 3},
					},
					TopSymbols: []model.RuntimeSymbolUsage{
						{Symbol: "New", Module: "alpha/core", Count: 2},
						{Symbol: "Run", Module: "alpha/runtime", Count: 1},
					},
				},
				ReachabilityConfidence: &model.ReachabilityConfidence{
					Model:          "v2",
					Score:          82.3,
					Summary:        "runtime overlap",
					RationaleCodes: []string{"runtime-correlation", "export-inventory"},
				},
				RemovalCandidate: &model.RemovalCandidate{
					Score:      77.1,
					Usage:      25.0,
					Impact:     60.0,
					Confidence: 82.3,
					Rationale:  []string{"low-usage", "runtime-overlap"},
				},
				License: &model.DependencyLicense{
					SPDX:       "MIT",
					Raw:        "MIT License",
					Source:     "go.mod",
					Confidence: "high",
					Denied:     true,
					Evidence:   []string{"license-file", "module-metadata"},
				},
				Provenance: &model.DependencyProvenance{
					Source:     "manifest",
					Confidence: "high",
					Signals:    []string{"checksum", "go-sum"},
				},
			},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatCSV)
	if err != nil {
		t.Fatalf("format csv: %v", err)
	}

	rows := readCSVRows(t, output)
	if len(rows) != 3 {
		t.Fatalf("expected header and two dependency rows, got %d rows", len(rows))
	}
	if !reflect.DeepEqual(rows[0], analyseCSVHeader) {
		t.Fatalf("unexpected csv header: %#v", rows[0])
	}

	first := csvRowMap(rows[0], rows[1])
	if first["language"] != "go" || first["dependency_name"] != "alpha" {
		t.Fatalf("expected stable language/name row ordering, got %#v", first)
	}
	assertCSVRowHasValues(t, first, map[string]string{
		"generated_at":                 "2026-03-30T12:34:56Z",
		"scope_packages":               "packages/a|packages/z",
		"used_percent":                 "50.0",
		"waste_percent":                "50.0",
		"top_used_symbols":             "render=5|fmt:Println=2",
		"used_imports":                 testJSONEncodingModule + ":NewDecoder|fmt:Println",
		"risk_cues":                    "deprecated-api:medium|native-build:high",
		"recommendations":              "audit-runtime:high|trim-dependency:medium",
		"runtime_modules":              "alpha/core=3|alpha/runtime=1",
		"runtime_top_symbols":          "alpha/core:New=2|alpha/runtime:Run=1",
		"reachability_rationale_codes": "export-inventory|runtime-correlation",
		"removal_candidate_rationale":  "low-usage|runtime-overlap",
		"license_spdx":                 "MIT",
		"license_source":               "go.mod",
		"license_unknown":              "false",
		"license_denied":               "true",
		"license_evidence":             "license-file|module-metadata",
		"provenance_source":            "manifest",
		"provenance_signals":           "checksum|go-sum",
	})

	second := csvRowMap(rows[0], rows[2])
	if second["language"] != "python" || second["dependency_name"] != "zeta" {
		t.Fatalf("unexpected second row ordering: %#v", second)
	}
	assertCSVRowHasValues(t, second, map[string]string{
		"license_source":     "unknown",
		"license_confidence": "low",
		"license_unknown":    "true",
	})
}

func TestFormatCSVDependencyNamesSanitizeFormulaPrefixes(t *testing.T) {
	reportData := model.Report{
		SchemaVersion: model.SchemaVersion,
		GeneratedAt:   time.Date(2026, time.March, 30, 12, 34, 56, 0, time.UTC),
		Dependencies: []model.DependencyReport{
			{Name: "=2+3", Language: "go"},
			{Name: "+cmd", Language: "go"},
			{Name: "-cmd", Language: "go"},
			{Name: "@cmd", Language: "go"},
			{Name: "\tcmd", Language: "go"},
			{Name: "\rcmd", Language: "go"},
		},
	}

	output, err := NewFormatter().Format(reportData, FormatCSV)
	if err != nil {
		t.Fatalf("format csv: %v", err)
	}

	rows := readCSVRows(t, output)
	if len(rows) != 7 {
		t.Fatalf("expected header and six dependency rows, got %d rows", len(rows))
	}

	rowByName := map[string]map[string]string{}
	for _, row := range rows[1:] {
		decoded := csvRowMap(rows[0], row)
		rowByName[decoded["dependency_name"]] = decoded
	}

	for _, name := range []string{"=2+3", "+cmd", "-cmd", "@cmd"} {
		if got, ok := rowByName["'"+name]; !ok {
			t.Fatalf("expected sanitized dependency name %q in csv rows, got %#v", "'"+name, rowByName)
		} else if got["dependency_name"] != "'"+name {
			t.Fatalf("expected dependency_name %q, got %q", "'"+name, got["dependency_name"])
		}
	}

	for _, name := range []string{"\tcmd", "\rcmd"} {
		if got, ok := rowByName["'"+name]; !ok {
			t.Fatalf("expected sanitized dependency name %q in csv rows, got %#v", "'"+name, rowByName)
		} else if got["dependency_name"] != "'"+name {
			t.Fatalf("expected dependency_name %q, got %q", "'"+name, got["dependency_name"])
		}
	}
}

func TestFormatCSVIncludesIdentityColumnsWhenPresent(t *testing.T) {
	reportData := model.Report{
		SchemaVersion: model.SchemaVersion,
		Dependencies: []model.DependencyReport{{
			Language: "go",
			Name:     "github.com/acme/lib",
			Identity: &model.DependencyIdentity{
				Ecosystem:     "golang",
				Name:          "github.com/acme/lib",
				Namespace:     "github.com/acme",
				Version:       "v1.2.3",
				VersionStatus: "resolved",
				PURL:          "pkg:golang/github.com%2Facme%2Flib@v1.2.3",
				PURLStatus:    "resolved",
				Source:        "go.mod",
				Confidence:    "high",
				Evidence:      []string{"go.mod", "go.sum"},
				Conflicts:     []string{"v1.2.2 from vendored metadata"},
			},
		}},
	}

	output, err := NewFormatter().Format(reportData, FormatCSV)
	if err != nil {
		t.Fatalf("format csv with identity: %v", err)
	}

	rows := readCSVRows(t, output)
	if len(rows) != 2 {
		t.Fatalf("expected header and one dependency row, got %d rows", len(rows))
	}
	header := append([]string{}, analyseCSVHeader...)
	header = append(header, analyseCSVIdentityHeader...)
	if !reflect.DeepEqual(rows[0], header) {
		t.Fatalf("unexpected identity csv header: %#v", rows[0])
	}
	row := csvRowMap(rows[0], rows[1])
	assertCSVRowHasValues(t, row, map[string]string{
		"identity_ecosystem":      "golang",
		"identity_name":           "github.com/acme/lib",
		"identity_namespace":      "github.com/acme",
		"identity_version":        "v1.2.3",
		"identity_version_status": "resolved",
		"identity_purl":           "pkg:golang/github.com%2Facme%2Flib@v1.2.3",
		"identity_purl_status":    "resolved",
		"identity_source":         "go.mod",
		"identity_confidence":     "high",
		"identity_evidence":       "go.mod|go.sum",
		"identity_conflicts":      "v1.2.2 from vendored metadata",
	})
}

func TestFormatCSVIncludesVulnerabilityVersionStatusInFindings(t *testing.T) {
	reportData := model.Report{
		SchemaVersion: model.SchemaVersion,
		Dependencies: []model.DependencyReport{{
			Language: "go",
			Name:     "github.com/acme/lib",
			Vulnerabilities: []model.VulnerabilityFinding{
				{
					AdvisoryID:    "GHSA-affected",
					Package:       "github.com/acme/lib",
					Severity:      "high",
					Priority:      domain.VulnerabilityPriorityHigh,
					PriorityScore: 80,
					Reachable:     true,
					VersionStatus: "affected",
					Source:        "osv",
				},
				{
					AdvisoryID:    "GHSA-unevaluable",
					Package:       "github.com/acme/lib",
					Severity:      "medium",
					Priority:      domain.VulnerabilityPriorityMedium,
					PriorityScore: 60,
					Reachable:     true,
					VersionStatus: domain.VulnerabilityVersionUnknown,
					FixedVersion:  "1.2.3",
					Source:        "osv",
				},
			},
		}},
	}

	output, err := NewFormatter().Format(reportData, FormatCSV)
	if err != nil {
		t.Fatalf("format csv with vulnerability version statuses: %v", err)
	}

	rows := readCSVRows(t, output)
	if len(rows) != 2 {
		t.Fatalf("expected header and one dependency row, got %d rows", len(rows))
	}
	row := csvRowMap(rows[0], rows[1])
	if !strings.Contains(row["vulnerability_findings"], "GHSA-affected:github.com/acme/lib:high:high:80.0:reachable:version_status=affected:source=osv") {
		t.Fatalf("expected affected version status in vulnerability CSV output, got %q", row["vulnerability_findings"])
	}
	if !strings.Contains(row["vulnerability_findings"], "GHSA-unevaluable:github.com/acme/lib:medium:medium:60.0:reachable:version_status=unevaluable:fixed=1.2.3:source=osv") {
		t.Fatalf("expected unevaluable version status in vulnerability CSV output, got %q", row["vulnerability_findings"])
	}
}

type failCSVRowWriter struct {
	call   int
	failOn int
}

func (f *failCSVRowWriter) Write(_ []string) error {
	f.call++
	if f.call == f.failOn {
		return errors.New("csv write failed")
	}
	return nil
}

func TestWriteCSVRowsPropagatesHeaderAndRowErrors(t *testing.T) {
	reportData := model.Report{
		Dependencies: []model.DependencyReport{{Language: "go", Name: "alpha"}},
	}

	if err := writeCSVRows((&failCSVRowWriter{failOn: 1}).Write, reportData); err == nil || !strings.Contains(err.Error(), "csv write failed") {
		t.Fatalf("expected header write error, got %v", err)
	}
	if err := writeCSVRows((&failCSVRowWriter{failOn: 2}).Write, reportData); err == nil || !strings.Contains(err.Error(), "csv write failed") {
		t.Fatalf("expected row write error, got %v", err)
	}
}

func TestFormatCSVOmitsExceptionSuppressedVulnerabilities(t *testing.T) {
	reportData := model.Report{Dependencies: []model.DependencyReport{{
		Language: "go",
		Name:     "lib",
		Vulnerabilities: []model.VulnerabilityFinding{
			{
				AdvisoryID: "GHSA-suppressed", Priority: domain.VulnerabilityPriorityCritical, Reachable: true,
				Decision: &model.VulnerabilityExceptionDecision{Status: "accepted-risk"},
			},
			{AdvisoryID: "GHSA-visible", Priority: domain.VulnerabilityPriorityLow},
		},
	}}}

	output, err := NewFormatter().Format(reportData, FormatCSV)
	if err != nil {
		t.Fatalf("format csv with vulnerability exception: %v", err)
	}
	rows := readCSVRows(t, output)
	row := csvRowMap(rows[0], rows[1])
	if strings.Contains(row["vulnerability_findings"], "GHSA-suppressed") || !strings.Contains(row["vulnerability_findings"], "GHSA-visible") {
		t.Fatalf("expected only active findings in CSV, got %q", row["vulnerability_findings"])
	}
	assertCSVRowHasValues(t, row, map[string]string{
		"vulnerability_highest_priority": "low",
		"vulnerability_reachable_count":  "0",
	})
}

func TestFormatCSVEmptyReport(t *testing.T) {
	output, err := NewFormatter().Format(model.Report{}, FormatCSV)
	if err != nil {
		t.Fatalf("format empty csv: %v", err)
	}

	rows := readCSVRows(t, output)
	if len(rows) != 1 {
		t.Fatalf("expected header-only csv for empty report, got %d rows", len(rows))
	}
	if !reflect.DeepEqual(rows[0], analyseCSVHeader) {
		t.Fatalf("unexpected csv header: %#v", rows[0])
	}
}

func TestFormatCSVTime(t *testing.T) {
	if got := formatCSVTime(time.Time{}); got != "" {
		t.Fatalf("expected empty zero time, got %q", got)
	}

	value := time.Date(2026, time.March, 30, 1, 2, 3, 0, time.UTC)
	if got := formatCSVTime(value); got != "2026-03-30T01:02:03Z" {
		t.Fatalf("unexpected formatted time: %q", got)
	}
}

func TestNormalizedDependencyLicenseCSV(t *testing.T) {
	got := normalizedDependencyLicenseCSV(&model.DependencyLicense{})
	if got.Source != domain.LicenseSourceUnknown || got.Confidence != "low" || !got.Unknown {
		t.Fatalf("expected normalized unknown license, got %#v", got)
	}
}

func TestSortedDependenciesForCSV(t *testing.T) {
	input := []model.DependencyReport{
		{Language: "ruby", Name: "zeta"},
		{Language: "go", Name: "beta"},
		{Language: "go", Name: "alpha"},
	}
	sorted := sortedDependenciesForCSV(input)
	if want := []string{"alpha", "beta", "zeta"}; sorted[0].Name != want[0] || sorted[1].Name != want[1] || sorted[2].Name != want[2] {
		t.Fatalf("unexpected sorted dependency order: %#v", sorted)
	}
	if input[0].Language != "ruby" || input[0].Name != "zeta" {
		t.Fatalf("expected input slice to remain unchanged, got %#v", input)
	}
}

func TestFormatCSVQualifiedValues(t *testing.T) {
	if got := formatCSVQualifiedName("", "plain"); got != "plain" {
		t.Fatalf("expected unqualified name, got %q", got)
	}
	if got := formatCSVSymbolRefs([]model.SymbolRef{{Name: "Visible"}, {Name: "Hidden", Module: "pkg"}}); got != "Visible|pkg:Hidden" {
		t.Fatalf("unexpected symbol refs formatting: %q", got)
	}
	if got := formatCSVImportUses([]model.ImportUse{{Name: "LocalOnly"}, {Name: "Decode", Module: testJSONEncodingModule}}); got != "LocalOnly|"+testJSONEncodingModule+":Decode" {
		t.Fatalf("unexpected import formatting: %q", got)
	}
}

func TestFormatCSVSortingHelpers(t *testing.T) {
	if got := formatCSVTopUsedSymbols([]model.SymbolUsage{
		{Name: "Beta", Module: "pkg", Count: 2},
		{Name: "Alpha", Module: "pkg", Count: 2},
		{Name: "Root", Count: 2},
	}); got != "Root=2|pkg:Alpha=2|pkg:Beta=2" {
		t.Fatalf("unexpected top symbol tie-break order: %q", got)
	}

	if got := formatCSVImportUses([]model.ImportUse{
		{Name: "Zulu", Module: "pkg"},
		{Name: "Alpha", Module: "pkg"},
	}); got != "pkg:Alpha|pkg:Zulu" {
		t.Fatalf("unexpected import tie-break order: %q", got)
	}

	if got := formatCSVRiskCues([]model.RiskCue{
		{Code: "same", Severity: "high"},
		{Code: "same", Severity: "low"},
	}); got != "same:high|same:low" {
		t.Fatalf("unexpected risk cue tie-break order: %q", got)
	}

	if got := formatCSVRecommendations([]model.Recommendation{
		{Code: "same", Priority: "medium"},
		{Code: "same", Priority: "high"},
	}); got != "same:high|same:medium" {
		t.Fatalf("unexpected recommendation tie-break order: %q", got)
	}

	if got := formatCSVRuntimeModules(&model.RuntimeUsage{Modules: []model.RuntimeModuleUsage{
		{Module: "zeta", Count: 2},
		{Module: "alpha", Count: 2},
	}}); got != "alpha=2|zeta=2" {
		t.Fatalf("unexpected runtime module tie-break order: %q", got)
	}

	if got := formatCSVRuntimeTopSymbols(&model.RuntimeUsage{TopSymbols: []model.RuntimeSymbolUsage{
		{Symbol: "Zulu", Module: "pkg", Count: 2},
		{Symbol: "Alpha", Module: "pkg", Count: 2},
		{Symbol: "Root", Count: 2},
	}}); got != "Root=2|pkg:Alpha=2|pkg:Zulu=2" {
		t.Fatalf("unexpected runtime symbol tie-break order: %q", got)
	}
}

func TestFormatCSVRuntimeCorrelationUsesModelField(t *testing.T) {
	assertCSVRuntimeCorrelation(t, nil, "")
	assertCSVRuntimeCorrelation(t, &model.RuntimeUsage{Correlation: model.RuntimeCorrelationRuntimeOnly}, string(model.RuntimeCorrelationRuntimeOnly))
	assertCSVRuntimeCorrelation(t, &model.RuntimeUsage{RuntimeOnly: true}, "")
	assertCSVRuntimeCorrelation(t, &model.RuntimeUsage{LoadCount: 2}, "")
	assertCSVRuntimeCorrelation(t, &model.RuntimeUsage{}, "")
}

func TestFormatCSVRemovalCandidateMetric(t *testing.T) {
	candidate := &model.RemovalCandidate{Usage: 1.5, Impact: 2.5, Confidence: 3.5}
	if got := formatCSVRemovalCandidateMetric(candidate, "usage"); got != "1.5" {
		t.Fatalf("unexpected usage metric: %q", got)
	}
	if got := formatCSVRemovalCandidateMetric(candidate, "impact"); got != "2.5" {
		t.Fatalf("unexpected impact metric: %q", got)
	}
	if got := formatCSVRemovalCandidateMetric(candidate, "confidence"); got != "3.5" {
		t.Fatalf("unexpected confidence metric: %q", got)
	}
	if got := formatCSVRemovalCandidateMetric(candidate, "mystery"); got != "" {
		t.Fatalf("expected empty metric for unknown field, got %q", got)
	}
}

func readCSVRows(t *testing.T, output string) [][]string {
	t.Helper()
	rows, err := csv.NewReader(strings.NewReader(output)).ReadAll()
	if err != nil {
		t.Fatalf("read csv output: %v", err)
	}
	return rows
}

func csvRowMap(header, row []string) map[string]string {
	result := make(map[string]string, len(header))
	for i, name := range header {
		result[name] = row[i]
	}
	return result
}

func assertCSVRowHasValues(t *testing.T, got, expected map[string]string) {
	t.Helper()
	for key, value := range expected {
		if got[key] != value {
			t.Fatalf("unexpected value for %q: got %q want %q", key, got[key], value)
		}
	}
}

func assertCSVRuntimeCorrelation(t *testing.T, usage *model.RuntimeUsage, want string) {
	t.Helper()
	if got := formatCSVRuntimeCorrelation(usage); got != want {
		t.Fatalf("formatCSVRuntimeCorrelation(%#v)=%q want %q", usage, got, want)
	}
}
