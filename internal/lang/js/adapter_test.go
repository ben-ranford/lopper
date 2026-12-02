package js

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/language"
	reportmodel "github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/testutil"
)

const (
	testIndexJS            = "index.js"
	testPackageJSONName    = "package.json"
	testAnalyseErrFmt      = "analyse: %v"
	testDetectErrFmt       = "detect: %v"
	testWriteSourceErrFmt  = "write source: %v"
	testWriteEntrypointFmt = "write entrypoint: %v"
	testExpectedOneDepFmt  = "expected 1 dependency report, got %d"
	testPackageJSONMain    = "{\n  \"main\": \"index.js\"\n}\n"
	testModuleExportsStub  = "module.exports = {}\n"
)

func TestAdapterAnalyseDependency(t *testing.T) {
	repo := t.TempDir()
	source := "import { map, filter as f } from \"lodash\"\nmap([1], (x) => x)\nf([1], Boolean)\n"
	path := filepath.Join(repo, testIndexJS)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	depDir := filepath.Join(repo, "node_modules", "lodash")
	if err := os.MkdirAll(depDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	packageJSON := testPackageJSONMain
	if err := os.WriteFile(filepath.Join(depDir, testPackageJSONName), []byte(packageJSON), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}
	entrypoint := "export function map() {}\nexport function filter() {}\n"
	if err := os.WriteFile(filepath.Join(depDir, testIndexJS), []byte(entrypoint), 0o644); err != nil {
		t.Fatalf(testWriteEntrypointFmt, err)
	}

	adapter := NewAdapter()
	report, err := adapter.Analyse(context.Background(), language.Request{
		RepoPath:   repo,
		Dependency: "lodash",
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	if len(report.Dependencies) != 1 {
		t.Fatalf(testExpectedOneDepFmt, len(report.Dependencies))
	}

	dep := report.Dependencies[0]
	if dep.UsedExportsCount != 2 {
		t.Fatalf("expected 2 used exports, got %d (imports=%v)", dep.UsedExportsCount, dep.UsedImports)
	}

	found := make(map[string]bool)
	for _, imp := range dep.UsedImports {
		if imp.Module == "lodash" {
			found[imp.Name] = true
		}
	}
	if !found["map"] || !found["filter"] {
		t.Fatalf("expected used imports to include map and filter")
	}
}

func TestAdapterAnalyseSideEffectImportIsUsed(t *testing.T) {
	repo := t.TempDir()
	source := "import \"reflect-metadata\"\n"
	path := filepath.Join(repo, testIndexJS)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if err := writeDependency(repo, "reflect-metadata", testModuleExportsStub); err != nil {
		t.Fatalf("write dependency: %v", err)
	}

	reportData, err := NewAdapter().Analyse(context.Background(), language.Request{
		RepoPath:   repo,
		Dependency: "reflect-metadata",
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	if len(reportData.Dependencies) != 1 {
		t.Fatalf(testExpectedOneDepFmt, len(reportData.Dependencies))
	}

	dep := reportData.Dependencies[0]
	if len(dep.UsedImports) != 1 {
		t.Fatalf("expected one used import for side-effect dependency, got %#v", dep.UsedImports)
	}
	if len(dep.UnusedImports) != 0 {
		t.Fatalf("expected no unused imports for side-effect dependency, got %#v", dep.UnusedImports)
	}
	if dep.UsedImports[0].Name != sideEffectImportName {
		t.Fatalf("expected side-effect import marker name, got %#v", dep.UsedImports[0])
	}

	recCodes := make([]string, 0, len(dep.Recommendations))
	for _, rec := range dep.Recommendations {
		recCodes = append(recCodes, rec.Code)
	}
	if slices.Contains(recCodes, "remove-unused-dependency") {
		t.Fatalf("did not expect remove-unused-dependency recommendation for side-effect import, got %#v", recCodes)
	}
	if slices.Contains(recCodes, "avoid-wildcard-default-imports") {
		t.Fatalf("did not expect wildcard/default recommendation for side-effect import, got %#v", recCodes)
	}

	joinedWarnings := strings.Join(reportData.Warnings, "\n")
	if strings.Contains(joinedWarnings, "no used exports found for dependency") {
		t.Fatalf("did not expect no-used-exports warning for side-effect import, got %#v", reportData.Warnings)
	}
}

func TestAdapterAnalyseTopN(t *testing.T) {
	repo := t.TempDir()
	source := "import { used } from \"alpha\"\nimport { unused } from \"beta\"\nused()\n"
	path := filepath.Join(repo, testIndexJS)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if err := writeDependency(repo, "alpha", "export function used() {}\n"); err != nil {
		t.Fatalf("write alpha dependency: %v", err)
	}
	if err := writeDependency(repo, "beta", "export function unused() {}\n"); err != nil {
		t.Fatalf("write beta dependency: %v", err)
	}

	adapter := NewAdapter()
	report, err := adapter.Analyse(context.Background(), language.Request{
		RepoPath: repo,
		TopN:     1,
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	if len(report.Dependencies) != 1 {
		t.Fatalf(testExpectedOneDepFmt, len(report.Dependencies))
	}
	if report.Dependencies[0].Name != "beta" {
		t.Fatalf("expected top dependency to be beta, got %q", report.Dependencies[0].Name)
	}
}

func TestAdapterAnalysePropagatesRowFreeIncompleteScan(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, testIndexJS), []byte(strings.Repeat("a", maxScannableJSFile+1)), 0o644); err != nil {
		t.Fatalf("write oversized source: %v", err)
	}

	reportData, err := NewAdapter().Analyse(context.Background(), language.Request{RepoPath: repo, TopN: 1})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	if !reportData.UsageIncomplete {
		t.Fatalf("expected row-free incomplete scan to propagate to the report, got %#v", reportData)
	}
	if len(reportData.Dependencies) != 0 {
		t.Fatalf("expected no dependency rows from oversized-only source, got %#v", reportData.Dependencies)
	}
}

func TestAdapterAnalyseHonoursExcludedPathsDuringScan(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, testIndexJS), []byte(testModuleExportsStub), 0o644); err != nil {
		t.Fatalf(testWriteSourceErrFmt, err)
	}
	excludedDir := filepath.Join(repo, ".artifacts")
	if err := os.MkdirAll(excludedDir, 0o755); err != nil {
		t.Fatalf("mkdir excluded dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(excludedDir, "broken.js"), []byte("const broken = {\n"), 0o644); err != nil {
		t.Fatalf(testWriteSourceErrFmt, err)
	}

	reportData, err := NewAdapter().Analyse(context.Background(), language.AnalysisOptions{
		RepoPath:      repo,
		ExcludedPaths: []string{excludedDir},
		TopN:          1,
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	if reportData.UsageIncomplete {
		t.Fatalf("expected excluded directory not to affect scan completeness, got %#v", reportData)
	}
	if strings.Contains(strings.Join(reportData.Warnings, "\n"), "parse errors") {
		t.Fatalf("expected excluded directory's malformed source to be skipped, got warnings %#v", reportData.Warnings)
	}
}

func TestAdapterAnalyseSuppressesSignalsForSyntaxRecoveryScan(t *testing.T) {
	repo, _, _ := setupLodashFixture(t, "import { map, filter } from \"lodash\";\nmap([1], (x) => x)\nconst broken = {\nfilter([1], Boolean)\n")
	if err := os.WriteFile(filepath.Join(repo, "unused.js"), []byte("import { map } from \"lodash\";\n"), 0o644); err != nil {
		t.Fatalf("write same-symbol unused import: %v", err)
	}

	reportData := analyseSuggestOnly(t, repo)
	if len(reportData.Dependencies) != 1 {
		t.Fatalf(testExpectedOneDepFmt, len(reportData.Dependencies))
	}

	dependency := reportData.Dependencies[0]
	if !dependency.UsageIncomplete {
		t.Fatalf("expected syntax-recovery scan to mark dependency usage incomplete, got %#v", dependency)
	}
	if len(dependency.UnusedExports) != 0 {
		t.Fatalf("expected syntax-recovery scan to suppress unused exports, got %#v", dependency.UnusedExports)
	}
	if len(dependency.Recommendations) != 0 {
		t.Fatalf("expected syntax-recovery scan to suppress recommendations, got %#v", dependency.Recommendations)
	}
	if len(dependency.UsedImports) != 1 {
		t.Fatalf("expected syntax-recovery scan to preserve only confirmed import evidence, got %#v", dependency.UsedImports)
	}
	if len(dependency.UnusedImports) != 0 {
		t.Fatalf("expected syntax-recovery scan to clear public unused imports, got %#v", dependency.UnusedImports)
	}
	mapImport := dependency.UsedImports[0]
	if mapImport.Name != "map" || mapImport.Module != "lodash" || len(mapImport.Locations) != 1 || mapImport.Locations[0].File != testIndexJS || mapImport.Locations[0].Line != 1 {
		t.Fatalf("expected syntax-recovery scan to preserve confirmed import location evidence, got %#v", dependency.UsedImports)
	}
	suppressedUnusedImports := suppressedUnusedImportsForTest(t, dependency)
	if len(suppressedUnusedImports) != 2 {
		t.Fatalf("expected syntax-recovery scan to retain both hidden unused imports, got %#v", suppressedUnusedImports)
	}
	filterImport := suppressedUnusedImports[0]
	if filterImport.Name != "filter" || filterImport.Module != "lodash" || len(filterImport.Locations) != 1 || filterImport.Locations[0].File != testIndexJS || filterImport.Locations[0].Line != 1 {
		t.Fatalf("expected syntax-recovery scan to retain suppressed unused import location evidence, got %#v", suppressedUnusedImports)
	}
	mapUnusedImport := suppressedUnusedImports[1]
	if mapUnusedImport.Name != "map" || mapUnusedImport.Module != "lodash" || len(mapUnusedImport.Locations) != 1 || mapUnusedImport.Locations[0].File != "unused.js" || mapUnusedImport.Locations[0].Line != 1 {
		t.Fatalf("expected syntax-recovery scan to retain same-symbol unused location evidence, got %#v", suppressedUnusedImports)
	}
	assertRemovalSignalsSuppressed(t, dependency, reportData.Warnings)

	warnings := strings.Join(reportData.Warnings, "\n")
	if !strings.Contains(warnings, "parse errors in 1 file(s)") {
		t.Fatalf("expected parse-error warning to remain visible, got %#v", reportData.Warnings)
	}
}

func suppressedUnusedImportsForTest(t *testing.T, dependency any) []reportmodel.ImportUse {
	t.Helper()

	field := reflect.ValueOf(dependency).FieldByName("SuppressedUnusedImports")
	if !field.IsValid() {
		t.Fatal("expected dependency report to expose suppressed unused import evidence")
	}
	imports, ok := field.Interface().([]reportmodel.ImportUse)
	if !ok {
		t.Fatalf("expected suppressed unused import evidence type, got %T", field.Interface())
	}
	return imports
}

func TestAdapterDetectSignals(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		content string
	}{
		{name: "package_json", path: testPackageJSONName, content: "{\"name\":\"fixture\"}\n"},
		{name: "js_source", path: testIndexJS, content: "export const x = 1\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := t.TempDir()
			if err := os.WriteFile(filepath.Join(repo, tt.path), []byte(tt.content), 0o644); err != nil {
				t.Fatalf("write %s: %v", tt.path, err)
			}

			ok, err := NewAdapter().Detect(context.Background(), repo)
			if err != nil {
				t.Fatalf(testDetectErrFmt, err)
			}
			if !ok {
				t.Fatalf("expected detect=true when %s exists", tt.path)
			}
		})
	}
}

func TestAdapterDetectNoJSSignals(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# no js\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}

	ok, err := NewAdapter().Detect(context.Background(), repo)
	if err != nil {
		t.Fatalf(testDetectErrFmt, err)
	}
	if ok {
		t.Fatalf("expected detect=false when no JS/TS signals exist")
	}
}

func TestAdapterAnalyseRiskCues(t *testing.T) {
	repo := t.TempDir()
	source := "import { run } from \"risky\"\nrun()\n"
	if err := os.WriteFile(filepath.Join(repo, testIndexJS), []byte(source), 0o644); err != nil {
		t.Fatalf(testWriteSourceErrFmt, err)
	}

	riskyRoot := filepath.Join(repo, "node_modules", "risky")
	if err := os.MkdirAll(riskyRoot, 0o755); err != nil {
		t.Fatalf("mkdir risky: %v", err)
	}
	riskyPkg := "{\n  \"main\": \"index.js\",\n  \"gypfile\": true,\n  \"dependencies\": {\"deep-a\":\"1.0.0\"}\n}\n"
	if err := os.WriteFile(filepath.Join(riskyRoot, testPackageJSONName), []byte(riskyPkg), 0o644); err != nil {
		t.Fatalf("write risky package: %v", err)
	}
	riskyEntry := "const target = process.env.DEP_NAME\nmodule.exports = require(target)\nexports.run = () => 1\n"
	if err := os.WriteFile(filepath.Join(riskyRoot, testIndexJS), []byte(riskyEntry), 0o644); err != nil {
		t.Fatalf("write risky entrypoint: %v", err)
	}
	if err := os.WriteFile(filepath.Join(riskyRoot, "binding.gyp"), []byte("{ }\n"), 0o644); err != nil {
		t.Fatalf("write binding.gyp: %v", err)
	}

	mustWritePackage(t, filepath.Join(repo, "node_modules", "deep-a"), "{\n  \"name\":\"deep-a\",\n  \"dependencies\": {\"deep-b\":\"1.0.0\"}\n}\n")
	mustWritePackage(t, filepath.Join(repo, "node_modules", "deep-b"), "{\n  \"name\":\"deep-b\",\n  \"dependencies\": {\"deep-c\":\"1.0.0\"}\n}\n")
	mustWritePackage(t, filepath.Join(repo, "node_modules", "deep-c"), "{\n  \"name\":\"deep-c\"\n}\n")

	report, err := NewAdapter().Analyse(context.Background(), language.Request{
		RepoPath:   repo,
		Dependency: "risky",
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	if len(report.Dependencies) != 1 {
		t.Fatalf(testExpectedOneDepFmt, len(report.Dependencies))
	}

	codes := make([]string, 0, len(report.Dependencies[0].RiskCues))
	for _, cue := range report.Dependencies[0].RiskCues {
		codes = append(codes, cue.Code)
	}
	for _, expected := range []string{"dynamic-loader", "native-module", "deep-transitive-graph"} {
		if !slices.Contains(codes, expected) {
			t.Fatalf("expected risk cue %q, got %#v", expected, codes)
		}
	}
}

func TestAdapterAnalyseRecommendations(t *testing.T) {
	repo := t.TempDir()
	source := "import { map } from \"lodash\"\nmap([1], (x) => x)\n"
	if err := os.WriteFile(filepath.Join(repo, testIndexJS), []byte(source), 0o644); err != nil {
		t.Fatalf(testWriteSourceErrFmt, err)
	}

	lodashRoot := filepath.Join(repo, "node_modules", "lodash")
	if err := os.MkdirAll(lodashRoot, 0o755); err != nil {
		t.Fatalf("mkdir lodash: %v", err)
	}
	pkg := testPackageJSONMain
	if err := os.WriteFile(filepath.Join(lodashRoot, testPackageJSONName), []byte(pkg), 0o644); err != nil {
		t.Fatalf("write package: %v", err)
	}
	entry := strings.Join([]string{"export function map() {}", "export function filter() {}", "export function reduce() {}", "export function chunk() {}", "export function uniq() {}", ""}, "\n")
	if err := os.WriteFile(filepath.Join(lodashRoot, testIndexJS), []byte(entry), 0o644); err != nil {
		t.Fatalf(testWriteEntrypointFmt, err)
	}

	report, err := NewAdapter().Analyse(context.Background(), language.Request{
		RepoPath:   repo,
		Dependency: "lodash",
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	recs := report.Dependencies[0].Recommendations
	codes := make([]string, 0, len(recs))
	for _, rec := range recs {
		codes = append(codes, rec.Code)
	}
	if !slices.Contains(codes, "prefer-subpath-imports") {
		t.Fatalf("expected subpath recommendation, got %#v", codes)
	}
	if !slices.Contains(codes, "consider-replacement") {
		t.Fatalf("expected replacement recommendation, got %#v", codes)
	}
}

func TestAdapterAnalyseRecommendationsHonoursThreshold(t *testing.T) {
	repo := t.TempDir()
	source := "import { map } from \"lodash\"\nmap([1], (x) => x)\n"
	if err := os.WriteFile(filepath.Join(repo, testIndexJS), []byte(source), 0o644); err != nil {
		t.Fatalf(testWriteSourceErrFmt, err)
	}

	lodashRoot := filepath.Join(repo, "node_modules", "lodash")
	if err := os.MkdirAll(lodashRoot, 0o755); err != nil {
		t.Fatalf("mkdir lodash: %v", err)
	}
	if err := os.WriteFile(filepath.Join(lodashRoot, testPackageJSONName), []byte(testPackageJSONMain), 0o644); err != nil {
		t.Fatalf("write package: %v", err)
	}
	entry := strings.Join([]string{"export function map() {}", "export function filter() {}", "export function reduce() {}", "export function chunk() {}", "export function uniq() {}", ""}, "\n")
	if err := os.WriteFile(filepath.Join(lodashRoot, testIndexJS), []byte(entry), 0o644); err != nil {
		t.Fatalf(testWriteEntrypointFmt, err)
	}

	minUsagePercent := 10
	report, err := NewAdapter().Analyse(context.Background(), language.Request{
		RepoPath:                          repo,
		Dependency:                        "lodash",
		MinUsagePercentForRecommendations: &minUsagePercent,
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}

	codes := make([]string, 0, len(report.Dependencies[0].Recommendations))
	for _, rec := range report.Dependencies[0].Recommendations {
		codes = append(codes, rec.Code)
	}
	if slices.Contains(codes, "prefer-subpath-imports") {
		t.Fatalf("did not expect subpath recommendation when threshold is reduced, got %#v", codes)
	}
}

func TestDependencyFromModuleSkipsNodeBuiltins(t *testing.T) {
	// Test node: prefix
	if dep := dependencyFromModule("node:fs"); dep != "" {
		t.Fatalf("expected empty dependency for node:fs builtin, got %q", dep)
	}
	// Test bare built-in names
	if dep := dependencyFromModule("fs"); dep != "" {
		t.Fatalf("expected empty dependency for fs builtin, got %q", dep)
	}
	if dep := dependencyFromModule("path"); dep != "" {
		t.Fatalf("expected empty dependency for path builtin, got %q", dep)
	}
	if dep := dependencyFromModule("http"); dep != "" {
		t.Fatalf("expected empty dependency for http builtin, got %q", dep)
	}
	// Test npm packages still work
	if dep := dependencyFromModule("lodash/map"); dep != "lodash" {
		t.Fatalf("expected lodash dependency, got %q", dep)
	}
}

func TestAdapterMetadata(t *testing.T) {
	adapter := NewAdapter()
	if adapter.ID() != "js-ts" {
		t.Fatalf("unexpected adapter id: %q", adapter.ID())
	}
	aliases := adapter.Aliases()
	if !slices.Contains(aliases, "js") || !slices.Contains(aliases, "typescript") {
		t.Fatalf("unexpected aliases: %#v", aliases)
	}
}

func TestAdapterAnalyseNoTargetWarning(t *testing.T) {
	repo := t.TempDir()
	report, err := NewAdapter().Analyse(context.Background(), language.Request{RepoPath: repo})
	if err != nil {
		t.Fatalf("analyse: %v", err)
	}
	if len(report.Warnings) == 0 {
		t.Fatalf("expected warning when neither dependency nor topN is provided")
	}
}

func TestAdapterDetectWalkErrorOnFileRepoPath(t *testing.T) {
	repoFile := filepath.Join(t.TempDir(), "repo-file")
	if err := os.WriteFile(repoFile, []byte("not-dir"), 0o600); err != nil {
		t.Fatalf("write repo file: %v", err)
	}
	if _, err := NewAdapter().DetectWithConfidence(context.Background(), repoFile); err == nil {
		t.Fatalf("expected walk error for non-directory repo path")
	}
}

func TestAdapterAnalyseRejectsInvalidRepoPath(t *testing.T) {
	if _, err := NewAdapter().Analyse(context.Background(), language.Request{RepoPath: string([]byte{0})}); err == nil {
		t.Fatalf("expected invalid repo path to fail analysis")
	}
}

func TestJSAdapterHelperBranches(t *testing.T) {
	if !shouldSkipDetectDir("node_modules") || !shouldSkipDetectDir(".next") || shouldSkipDetectDir("src") {
		t.Fatalf("unexpected shouldSkipDetectDir behavior")
	}
	if !isJSExtension(".ts") || isJSExtension(".md") {
		t.Fatalf("unexpected isJSExtension behavior")
	}
	if !matchesDependency("lodash/map", "lodash") || matchesDependency("react", "lodash") {
		t.Fatalf("unexpected matchesDependency behavior")
	}

	surface := ExportSurface{Names: map[string]struct{}{"a": {}, "b": {}}, IncludesWildcard: true}
	if got := totalExportCount(surface); got != 0 {
		t.Fatalf("expected wildcard total export count 0, got %d", got)
	}
	if got := exportUsedPercent(surface, map[string]struct{}{"a": {}}, 0); got != 0 {
		t.Fatalf("expected used percent 0 with unknown total, got %f", got)
	}
	if resolveMinUsageRecommendationThreshold(nil) <= 0 {
		t.Fatalf("expected default min usage threshold")
	}
}

func TestListDependenciesMissingAndBuiltinFiltering(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, testIndexJS), []byte(""), 0o600); err != nil {
		t.Fatalf("write index.js: %v", err)
	}
	scan := ScanResult{
		Files: []FileScan{
			{
				Path: testIndexJS,
				Imports: []ImportBinding{
					{Module: "left-pad", ExportName: "default", LocalName: "leftPad", Kind: ImportDefault},
					{Module: "node:fs", ExportName: "default", LocalName: "fs", Kind: ImportDefault},
				},
			},
		},
	}
	deps, roots, warnings := listDependencies(repo, scan, testWorkspaceCatalog(t, repo))
	if len(deps) != 0 {
		t.Fatalf("expected no existing dependencies, got %#v", deps)
	}
	if len(roots) != 0 {
		t.Fatalf("expected no dependency roots, got %#v", roots)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "dependency not found") {
		t.Fatalf("expected missing dependency warning, got %#v", warnings)
	}
}

func TestListDependenciesPreservesMissingWarningsAlongsideResolvedDependency(t *testing.T) {
	repo := t.TempDir()
	installedRoot := filepath.Join(repo, "apps", "installed")
	missingRoot := filepath.Join(repo, "apps", "missing")
	installedFile := filepath.Join(installedRoot, "src", testIndexJS)
	missingFile := filepath.Join(missingRoot, "src", testIndexJS)
	for _, sourcePath := range []string{installedFile, missingFile} {
		if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
			t.Fatalf("mkdir source: %v", err)
		}
		if err := os.WriteFile(sourcePath, []byte("import 'dep'\n"), 0o600); err != nil {
			t.Fatalf("write source: %v", err)
		}
	}
	if err := writeDependency(installedRoot, "dep", testModuleExportsStub); err != nil {
		t.Fatalf("write installed dependency: %v", err)
	}

	deps, roots, warnings := listDependencies(repo, ScanResult{Files: []FileScan{
		{Path: filepath.Join("apps", "installed", "src", testIndexJS), Imports: []ImportBinding{{Module: "dep"}}},
		{Path: filepath.Join("apps", "missing", "src", testIndexJS), Imports: []ImportBinding{{Module: "dep"}}},
	}}, testWorkspaceCatalog(t, repo))
	if !slices.Equal(deps, []string{"dep"}) {
		t.Fatalf("expected installed dependency, got %#v", deps)
	}
	if roots["dep"] != filepath.Join(installedRoot, "node_modules", "dep") {
		t.Fatalf("unexpected dependency root: %#v", roots)
	}
	if !slices.Contains(warnings, "dependency not found in node_modules: dep") {
		t.Fatalf("expected missing dependency warning, got %#v", warnings)
	}
}

func TestListDependenciesNestedWorkspaceNodeModules(t *testing.T) {
	repo := t.TempDir()
	appDir := filepath.Join(repo, "apps", "api")
	assertWorkspaceExpressRoot(t, repo, appDir, appDir)
}

func TestListDependenciesHoistedNodeModulesFromWorkspace(t *testing.T) {
	repo := t.TempDir()
	appDir := filepath.Join(repo, "apps", "api")
	assertWorkspaceExpressRoot(t, repo, appDir, repo)
}

func assertWorkspaceExpressRoot(t *testing.T, repo, appDir, installRoot string) {
	t.Helper()
	srcFile := filepath.Join(appDir, "src", testIndexJS)
	if err := os.MkdirAll(filepath.Dir(srcFile), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(srcFile, []byte(""), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	if err := writeDependency(installRoot, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write express dependency: %v", err)
	}

	scan := ScanResult{
		Files: []FileScan{
			{
				Path: filepath.Join("apps", "api", "src", testIndexJS),
				Imports: []ImportBinding{
					{Module: "express", ExportName: "default", LocalName: "express", Kind: ImportDefault},
				},
			},
		},
	}

	deps, roots, warnings := listDependencies(repo, scan, testWorkspaceCatalog(t, repo))
	if len(warnings) != 0 {
		t.Fatalf("expected no missing dependency warning, got %#v", warnings)
	}
	if len(deps) != 1 || deps[0] != "express" {
		t.Fatalf("expected express dependency, got %#v", deps)
	}
	if got := roots["express"]; got != filepath.Join(installRoot, "node_modules", "express") {
		t.Fatalf("unexpected resolved dependency root: %q", got)
	}
}

func TestListDependenciesWarnsWhenDependencyHasMultipleRoots(t *testing.T) {
	repo := t.TempDir()
	apiDir := filepath.Join(repo, "apps", "api")
	webDir := filepath.Join(repo, "apps", "web")

	if err := writeDependency(apiDir, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write api express dependency: %v", err)
	}
	if err := writeDependency(webDir, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write web express dependency: %v", err)
	}

	scan := ScanResult{
		Files: []FileScan{
			{
				Path: filepath.Join("apps", "api", "src", testIndexJS),
				Imports: []ImportBinding{
					{Module: "express", ExportName: "default", LocalName: "express", Kind: ImportDefault},
				},
			},
			{
				Path: filepath.Join("apps", "web", "src", testIndexJS),
				Imports: []ImportBinding{
					{Module: "express", ExportName: "default", LocalName: "express", Kind: ImportDefault},
				},
			},
		},
	}
	_, _, warnings := listDependencies(repo, scan, testWorkspaceCatalog(t, repo))
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "dependency resolves to multiple node_modules roots: express") {
		t.Fatalf("expected multi-root warning, got %#v", warnings)
	}
}

func TestAdapterAnalyseDependencyWarnsWhenMultipleRootsAreResolved(t *testing.T) {
	repo := t.TempDir()
	apiDir := filepath.Join(repo, "apps", "api")
	webDir := filepath.Join(repo, "apps", "web")

	testutil.MustWriteFile(t, filepath.Join(apiDir, "src", testIndexJS), "import express from \"express\"\nexpress()\n")
	testutil.MustWriteFile(t, filepath.Join(webDir, "src", testIndexJS), "import express from \"express\"\nexpress()\n")

	if err := writeDependency(apiDir, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write api express dependency: %v", err)
	}
	if err := writeDependency(webDir, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write web express dependency: %v", err)
	}

	reportData, err := NewAdapter().Analyse(context.Background(), language.Request{
		RepoPath:   repo,
		Dependency: "express",
	})
	if err != nil {
		t.Fatalf(testAnalyseErrFmt, err)
	}
	warnings := strings.Join(reportData.Warnings, "\n")
	if !strings.Contains(warnings, "dependency resolves to multiple node_modules roots: express") {
		t.Fatalf("expected multi-root warning in dependency mode, got %#v", reportData.Warnings)
	}
}

func writeDependency(repo, name, entrypoint string) error {
	depDir := filepath.Join(repo, "node_modules", name)
	if err := os.MkdirAll(depDir, 0o755); err != nil {
		return err
	}
	packageJSON := testPackageJSONMain
	if err := os.WriteFile(filepath.Join(depDir, testPackageJSONName), []byte(packageJSON), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(depDir, testIndexJS), []byte(entrypoint), 0o644)
}

func mustWritePackage(t *testing.T, root, pkgJSON string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", root, err)
	}
	if err := os.WriteFile(filepath.Join(root, testPackageJSONName), []byte(pkgJSON), 0o644); err != nil {
		t.Fatalf("write %s package.json: %v", root, err)
	}
	if err := os.WriteFile(filepath.Join(root, testIndexJS), []byte(testModuleExportsStub), 0o644); err != nil {
		t.Fatalf("write %s index.js: %v", root, err)
	}
}
