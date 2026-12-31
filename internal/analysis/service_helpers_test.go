package analysis

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/language"
	"github.com/ben-ranford/lopper/internal/report"
)

const (
	lodashMapRuntimeModule    = "lodash/map"
	lodashFilterRuntimeModule = "lodash/filter"
	repoPackageARoot          = "/repo/packages/a"
	repoPackageBRoot          = "/repo/packages/b"
	codemodModeSuggestOnly    = "suggest-only"
)

func TestHelperFunctions(t *testing.T) {
	if !isMultiLanguage(" ALL ") {
		t.Fatalf("expected all language match")
	}
	if isMultiLanguage("js-ts") {
		t.Fatalf("did not expect single-language mode")
	}

	roots := candidateRoots(nil, "/repo")
	if len(roots) != 1 || roots[0] != "/repo" {
		t.Fatalf("unexpected candidate roots: %#v", roots)
	}
	if got := normalizeCandidateRoot("/repo", "sub"); got != filepath.Join("/repo", "sub") {
		t.Fatalf("unexpected normalized root: %q", got)
	}
	if normalizeScopeMode("") != ScopeModePackage {
		t.Fatalf("expected default scope mode to normalize to package")
	}
	if normalizeScopeMode("REPO") != ScopeModeRepo {
		t.Fatalf("expected repo scope mode normalization")
	}
}

func TestNormalizeCandidateRootConfinesPathsToRepo(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	outside := filepath.Join(base, "outside")
	valid := filepath.Join(repo, "app")
	if err := os.MkdirAll(valid, 0o755); err != nil {
		t.Fatalf("mkdir valid root: %v", err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside root: %v", err)
	}

	if got := normalizeCandidateRoot(repo, valid); got != valid {
		t.Fatalf("expected in-repo absolute root preserved, got %q want %q", got, valid)
	}
	if got := normalizeCandidateRoot(repo, filepath.Join("app", "..", "app")); got != valid {
		t.Fatalf("expected in-repo relative root cleaned, got %q want %q", got, valid)
	}
	if got := normalizeCandidateRoot(repo, filepath.Join("..", "outside")); got != "" {
		t.Fatalf("expected traversal candidate root rejection, got %q", got)
	}
	if got := normalizeCandidateRoot(repo, outside); got != "" {
		t.Fatalf("expected outside absolute root rejection, got %q", got)
	}

	link := filepath.Join(repo, "linked-outside")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := normalizeCandidateRoot(repo, link); got != "" {
		t.Fatalf("expected symlink escape root rejection, got %q", got)
	}
}

func TestRunCandidateOnRootsConfinesKotlinAndroidRootsToRepo(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	validRoot := filepath.Join(repo, "app")
	outsideRoot := filepath.Join(base, "outside")
	if err := os.MkdirAll(validRoot, 0o755); err != nil {
		t.Fatalf("mkdir valid root: %v", err)
	}
	if err := os.MkdirAll(outsideRoot, 0o755); err != nil {
		t.Fatalf("mkdir outside root: %v", err)
	}
	linkedOutside := filepath.Join(repo, "linked-outside")
	if err := os.Symlink(outsideRoot, linkedOutside); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	calledRoots := make([]string, 0, 1)
	candidate := language.Candidate{
		Adapter: &testServiceAdapter{
			id: kotlinAndroidLanguageID,
			analyseFn: func(_ context.Context, req language.Request) (report.Report, error) {
				calledRoots = append(calledRoots, req.RepoPath)
				return report.Report{
					Dependencies: []report.DependencyReport{{Name: "core-ktx"}},
				}, nil
			},
		},
		Detection: language.Detection{
			Matched: true,
			Roots: []string{
				validRoot,
				outsideRoot,
				filepath.Join("..", "outside"),
				linkedOutside,
			},
		},
	}

	reports, warnings, analyzedRoots, err := (&Service{}).runCandidateOnRoots(context.Background(), Request{RepoPath: repo, Language: kotlinAndroidLanguageID}, repo, candidate, nil)
	if err != nil {
		t.Fatalf("runCandidateOnRoots: %v", err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected one report from in-repo Kotlin Android root, got %d", len(reports))
	}
	if len(calledRoots) != 1 || calledRoots[0] != validRoot {
		t.Fatalf("expected only in-repo Kotlin Android root analysed, got %#v", calledRoots)
	}
	if len(analyzedRoots) != 1 || analyzedRoots[0] != validRoot {
		t.Fatalf("expected only trusted analyzed root, got %#v", analyzedRoots)
	}
	if len(warnings) != 3 {
		t.Fatalf("expected three candidate-root boundary warnings, got %#v", warnings)
	}
	for _, warning := range warnings {
		if !strings.Contains(warning, "outside repo boundary") {
			t.Fatalf("expected repo-boundary warning, got %q", warning)
		}
	}
}

func TestChangedRootsAndScopeMetadata(t *testing.T) {
	roots := []string{repoPackageARoot, repoPackageBRoot, "/repo/packages/c"}
	changed := changedRoots(roots, "/repo", []string{"packages/b/src/index.ts", "README.md"})
	if len(changed) != 1 || changed[0] != repoPackageBRoot {
		t.Fatalf("expected changed root selection, got %#v", changed)
	}

	metadata := scopeMetadata(ScopeModeChangedPackages, "/repo", []string{repoPackageBRoot, "/repo"})
	if metadata.Mode != ScopeModeChangedPackages {
		t.Fatalf("expected changed-packages metadata mode, got %#v", metadata)
	}
	if len(metadata.Packages) != 2 || metadata.Packages[0] != "." || metadata.Packages[1] != "packages/b" {
		t.Fatalf("expected relative package list, got %#v", metadata.Packages)
	}
}

func TestChangedRootsPreservesNestedRootSemantics(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	appRoot := filepath.Join(repo, "app")
	webRoot := filepath.Join(appRoot, "web")
	apiRoot := filepath.Join(appRoot, "api")
	app2Root := filepath.Join(repo, "app2")

	roots := []string{app2Root, webRoot, appRoot, apiRoot}
	changedFiles := []string{"app/web/src/index.ts"}
	got := changedRoots(roots, repo, changedFiles)

	want := []string{appRoot, webRoot}
	if len(got) != len(want) {
		t.Fatalf("expected nested changed roots %#v, got %#v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected nested changed roots %#v, got %#v", want, got)
		}
	}
}

func TestChangedRootsRejectsSiblingPrefixMatches(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	appRoot := filepath.Join(repo, "app")

	got := changedRoots([]string{appRoot}, repo, []string{"app2/src/index.ts"})
	if len(got) != 0 {
		t.Fatalf("expected sibling-prefix path to be excluded, got %#v", got)
	}
}

func TestChangedRootsHandlesRelativeRootsAndNoChangedFiles(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	relativeRoot := filepath.Join("packages", "a")

	got := changedRoots([]string{relativeRoot, filepath.Join("packages", "b")}, repo, []string{"packages/a/src/index.ts"})
	if len(got) != 1 || got[0] != relativeRoot {
		t.Fatalf("expected relative changed root selection, got %#v", got)
	}

	absoluteFile := filepath.Join(repo, relativeRoot, "src", "absolute.ts")
	got = changedRoots([]string{relativeRoot}, repo, []string{absoluteFile})
	if len(got) != 1 || got[0] != relativeRoot {
		t.Fatalf("expected absolute changed path selection, got %#v", got)
	}

	if empty := changedRoots([]string{relativeRoot}, repo, nil); len(empty) != 0 {
		t.Fatalf("expected no changed files to select no roots, got %#v", empty)
	}

	if empty := changedRoots(nil, repo, []string{"packages/a/src/index.ts"}); len(empty) != 0 {
		t.Fatalf("expected no roots to select no changed roots, got %#v", empty)
	}
}

func TestAppendChangedRootAncestorsDeduplicatesIndexedRoots(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	appRoot := filepath.Join(repo, "app")
	equivalentAppRoot := appRoot + string(filepath.Separator) + "."
	webRoot := filepath.Join(appRoot, "web")
	rootIndex := map[string][]string{
		appRoot: {appRoot, equivalentAppRoot},
		webRoot: {webRoot},
	}
	seen := map[string]struct{}{appRoot: {}}

	got := appendChangedRootAncestors([]string{appRoot}, seen, rootIndex, filepath.Join(webRoot, "src", "index.ts"))
	want := []string{appRoot, webRoot, equivalentAppRoot}
	if len(got) != len(want) {
		t.Fatalf("expected changed roots %#v, got %#v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected changed roots %#v, got %#v", want, got)
		}
	}
}

func TestScopedCandidateRootsNonGitModes(t *testing.T) {
	repo := t.TempDir()
	pkg := filepath.Join(repo, "packages", "a")

	roots, warnings := scopedCandidateRoots(ScopeModeRepo, []string{pkg}, repo)
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings for repo mode, got %#v", warnings)
	}
	if len(roots) != 1 || roots[0] != repo {
		t.Fatalf("expected repo root for repo mode, got %#v", roots)
	}

	roots, warnings = scopedCandidateRoots("", []string{pkg}, repo)
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings for package mode, got %#v", warnings)
	}
	if len(roots) != 1 || roots[0] != pkg {
		t.Fatalf("expected package roots for default package mode, got %#v", roots)
	}
}

func TestRootContainsFileAndUniqueSortedEdges(t *testing.T) {
	root := repoPackageARoot
	if !rootContainsFile(root, root) {
		t.Fatalf("expected root to contain itself")
	}
	if !rootContainsFile(root, repoPackageARoot+"/src/index.ts") {
		t.Fatalf("expected nested file to be contained")
	}
	if rootContainsFile(root, "/repo/packages/b/src/index.ts") {
		t.Fatalf("expected outside file to be excluded")
	}

	if got := uniqueSorted(nil); len(got) != 0 {
		t.Fatalf("expected empty uniqueSorted output for nil input, got %#v", got)
	}
	got := uniqueSorted([]string{"b", "a", "b", "a"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("unexpected uniqueSorted output: %#v", got)
	}

	if rootContainsFile(root, "\x00") {
		t.Fatalf("expected invalid file path to be excluded")
	}
}

func TestRemapRepositoryPaths(t *testing.T) {
	roots := []string{"/scoped", "/scoped/packages/a", "/scoped/packages/b", "/outside/path"}
	got := remapRepositoryPaths(roots, "/scoped", "/repo")
	if len(got) != 4 {
		t.Fatalf("expected remapped roots preserved, got %#v", got)
	}
	if got[0] != "/outside/path" || got[1] != "/repo" || got[2] != repoPackageARoot || got[3] != repoPackageBRoot {
		t.Fatalf("unexpected remapped roots: %#v", got)
	}

	same := remapRepositoryPaths([]string{"/repo/pkg"}, "/repo", "/repo")
	if len(same) != 1 || same[0] != "/repo/pkg" {
		t.Fatalf("expected unchanged roots when repo paths match, got %#v", same)
	}
}

func TestAdjustRelativeLocationsAndLanguage(t *testing.T) {
	deps := []report.DependencyReport{{
		UsedImports:             []report.ImportUse{{Locations: []report.Location{{File: "src/main.js", Line: 1}}}},
		UnusedImports:           []report.ImportUse{{Locations: []report.Location{{File: "/abs/file.js", Line: 2}}}},
		SuppressedUnusedImports: []report.ImportUse{{Locations: []report.Location{{File: "src/hidden.js", Line: 3}, {File: "/abs/hidden.js", Line: 4}}}},
	}}
	applyLanguageID(deps, "js-ts")
	if deps[0].Language != "js-ts" {
		t.Fatalf("expected language to be applied")
	}
	adjustRelativeLocations("/repo", repoPackageARoot, deps)
	if deps[0].UsedImports[0].Locations[0].File != "packages/a/src/main.js" {
		t.Fatalf("expected relative file adjustment, got %q", deps[0].UsedImports[0].Locations[0].File)
	}
	if deps[0].UnusedImports[0].Locations[0].File != "/abs/file.js" {
		t.Fatalf("expected absolute file path unchanged")
	}
	if deps[0].SuppressedUnusedImports[0].Locations[0].File != "packages/a/src/hidden.js" {
		t.Fatalf("expected hidden relative file adjustment, got %q", deps[0].SuppressedUnusedImports[0].Locations[0].File)
	}
	if deps[0].SuppressedUnusedImports[0].Locations[1].File != "/abs/hidden.js" {
		t.Fatalf("expected hidden absolute file path unchanged")
	}
}

func TestAdjustImportLocationsSlashNormalizesWindowsPaths(t *testing.T) {
	imports := []report.ImportUse{{
		Locations: []report.Location{
			{File: `src\main.js`, Line: 1},
			{File: `src\..\feature\entry.js`, Line: 2},
			{File: `C:\repo\pkg\abs.js`, Line: 3},
		},
	}}

	adjustImportLocations(`packages\a`, imports)

	if got := imports[0].Locations[0].File; got != "packages/a/src/main.js" {
		t.Fatalf("expected slash-normalized relative import location, got %q", got)
	}
	if got := imports[0].Locations[1].File; got != "packages/a/feature/entry.js" {
		t.Fatalf("expected cleaned slash-normalized relative import location, got %q", got)
	}
	if got := imports[0].Locations[2].File; got != "C:/repo/pkg/abs.js" {
		t.Fatalf("expected absolute windows import location to remain absolute and slash-normalized, got %q", got)
	}
}

func TestAbsolutePathHelpersPreserveAbsoluteInputs(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	absoluteRoot := filepath.Join(repo, "packages", "a")
	if got := absoluteRootPath(repo, absoluteRoot); got != absoluteRoot {
		t.Fatalf("expected absolute root to be preserved, got %q", got)
	}

	absoluteFile := filepath.Join(repo, "packages", "a", "src", "index.ts")
	if got := absoluteChangedPath(repo, absoluteFile); got != absoluteFile {
		t.Fatalf("expected absolute changed path to be preserved, got %q", got)
	}
}

func TestMergeDependencyCoreFields(t *testing.T) {
	left := report.DependencyReport{
		Language:          "js-ts",
		Name:              "lodash",
		UsedExportsCount:  1,
		TotalExportsCount: 4,
		UsedImports:       []report.ImportUse{{Name: "map", Module: "lodash", Locations: []report.Location{{File: "a.js", Line: 1}}}},
		UnusedImports:     []report.ImportUse{{Name: "filter", Module: "lodash", Locations: []report.Location{{File: "a.js", Line: 2}}}},
		UnusedExports:     []report.SymbolRef{{Name: "chunk", Module: "lodash"}},
		RiskCues:          []report.RiskCue{{Code: "dynamic", Severity: "low", Message: "x"}},
		Recommendations:   []report.Recommendation{{Code: "rec-a", Priority: "high", Message: "x"}},
		TopUsedSymbols:    []report.SymbolUsage{{Name: "map", Count: 2}},
		RuntimeUsage: &report.RuntimeUsage{
			LoadCount:   1,
			Correlation: report.RuntimeCorrelationRuntimeOnly,
			RuntimeOnly: true,
			Modules:     []report.RuntimeModuleUsage{{Module: lodashMapRuntimeModule, Count: 1}},
			TopSymbols:  []report.RuntimeSymbolUsage{{Symbol: "map", Count: 1}},
		},
	}
	right := report.DependencyReport{
		Language:          "js-ts",
		Name:              "lodash",
		UsedExportsCount:  2,
		TotalExportsCount: 6,
		UsedImports:       []report.ImportUse{{Name: "map", Module: "lodash", Locations: []report.Location{{File: "b.js", Line: 1}}}},
		UnusedImports:     []report.ImportUse{{Name: "map", Module: "lodash", Locations: []report.Location{{File: "b.js", Line: 3}}}},
		UnusedExports:     []report.SymbolRef{{Name: "uniq", Module: "lodash"}},
		RiskCues:          []report.RiskCue{{Code: "native", Severity: "high", Message: "y"}},
		Recommendations:   []report.Recommendation{{Code: "rec-b", Priority: "low", Message: "y"}},
		TopUsedSymbols:    []report.SymbolUsage{{Name: "map", Count: 1}, {Name: "filter", Count: 1}},
		RuntimeUsage: &report.RuntimeUsage{
			LoadCount:   2,
			Correlation: report.RuntimeCorrelationOverlap,
			Modules:     []report.RuntimeModuleUsage{{Module: lodashFilterRuntimeModule, Count: 1}},
			TopSymbols:  []report.RuntimeSymbolUsage{{Symbol: "filter", Count: 1}},
		},
	}

	merged := mergeDependency(left, right)
	if merged.UsedExportsCount != 3 || merged.TotalExportsCount != 10 {
		t.Fatalf("unexpected merged export counts: %+v", merged)
	}
	if merged.RuntimeUsage == nil || merged.RuntimeUsage.LoadCount != 3 || merged.RuntimeUsage.RuntimeOnly {
		t.Fatalf("unexpected merged runtime usage: %#v", merged.RuntimeUsage)
	}
	if merged.RuntimeUsage.Correlation != report.RuntimeCorrelationOverlap {
		t.Fatalf("expected overlap correlation, got %#v", merged.RuntimeUsage)
	}
	if len(merged.RuntimeUsage.Modules) != 2 {
		t.Fatalf("expected merged runtime modules, got %#v", merged.RuntimeUsage.Modules)
	}
	if len(merged.RuntimeUsage.TopSymbols) != 2 {
		t.Fatalf("expected merged runtime symbols, got %#v", merged.RuntimeUsage.TopSymbols)
	}
	if len(merged.RiskCues) != 2 || len(merged.Recommendations) != 2 {
		t.Fatalf("expected merged cues and recommendations")
	}
	if len(merged.TopUsedSymbols) == 0 || merged.TopUsedSymbols[0].Name != "map" {
		t.Fatalf("expected merged top symbols to include map first, got %#v", merged.TopUsedSymbols)
	}
}

func TestMergeDependencyFiltersUsedFromUnused(t *testing.T) {
	left := report.DependencyReport{
		Language:      "js-ts",
		Name:          "lodash",
		UsedImports:   []report.ImportUse{{Name: "map", Module: "lodash", Locations: []report.Location{{File: "a.js", Line: 1}}}},
		UnusedImports: []report.ImportUse{{Name: "filter", Module: "lodash", Locations: []report.Location{{File: "a.js", Line: 2}}}},
	}
	right := report.DependencyReport{
		Language:      "js-ts",
		Name:          "lodash",
		UsedImports:   []report.ImportUse{{Name: "map", Module: "lodash", Locations: []report.Location{{File: "b.js", Line: 1}}}},
		UnusedImports: []report.ImportUse{{Name: "map", Module: "lodash", Locations: []report.Location{{File: "b.js", Line: 3}}}},
	}
	merged := mergeDependency(left, right)
	for _, imp := range merged.UnusedImports {
		if imp.Name == "map" {
			t.Fatalf("expected used import overlaps to be filtered from unused imports")
		}
	}
}

func TestMergeHelpersSortBranches(t *testing.T) {
	refs := mergeSymbolRefs([]report.SymbolRef{{Name: "a", Module: "m"}}, []report.SymbolRef{{Name: "b", Module: "m"}})
	if len(refs) != 2 {
		t.Fatalf("expected merged symbol refs, got %#v", refs)
	}
	cues := mergeRiskCues([]report.RiskCue{{Code: "b", Severity: "low"}}, []report.RiskCue{{Code: "a", Severity: "high"}})
	if len(cues) != 2 || cues[0].Code != "a" {
		t.Fatalf("expected sorted risk cues, got %#v", cues)
	}
	recs := mergeRecommendations([]report.Recommendation{{Code: "a", Priority: "low"}}, []report.Recommendation{{Code: "b", Priority: "high"}})
	if len(recs) != 2 || recs[0].Code != "b" {
		t.Fatalf("expected high-priority recommendation first, got %#v", recs)
	}
}

func TestAnnotateRuntimeTrace(t *testing.T) {
	rep := report.Report{
		Dependencies: []report.DependencyReport{{Name: "lodash", UsedImports: []report.ImportUse{{Name: "map", Module: "lodash"}}}},
	}
	annotated, err := annotateRuntimeTraceIfPresent("", "js-ts", rep, false)
	if err != nil {
		t.Fatalf("annotate without trace: %v", err)
	}
	if annotated.Dependencies[0].RuntimeUsage != nil {
		t.Fatalf("expected no runtime usage without trace file")
	}

	path := filepath.Join(t.TempDir(), "trace.ndjson")
	trace := []byte(`{"module":"` + lodashMapRuntimeModule + `"}` + "\n")
	if err := os.WriteFile(path, trace, 0o600); err != nil {
		t.Fatalf("write runtime trace: %v", err)
	}
	annotated, err = annotateRuntimeTraceIfPresent(path, "js-ts", rep, false)
	if err != nil {
		t.Fatalf("annotate with trace: %v", err)
	}
	if annotated.Dependencies[0].RuntimeUsage == nil {
		t.Fatalf("expected runtime usage annotation")
	}
}

func TestAnnotateRuntimeTraceMissingFileFallsBackWithWarning(t *testing.T) {
	rep := report.Report{
		Dependencies: []report.DependencyReport{{Name: "lodash", Language: "js-ts"}},
	}
	annotated, err := annotateRuntimeTraceIfPresent(filepath.Join(t.TempDir(), "missing.ndjson"), "js-ts", rep, false)
	if err != nil {
		t.Fatalf("expected missing runtime trace to be non-fatal: %v", err)
	}
	if len(annotated.Warnings) == 0 {
		t.Fatalf("expected warning for missing runtime trace")
	}
}

func TestServiceAnalyseErrorBranches(t *testing.T) {
	svc := &Service{InitErr: errors.New("init error")}
	if _, err := svc.Analyse(context.Background(), Request{RepoPath: ".", Language: "all"}); err == nil {
		t.Fatalf("expected analyse to fail on init error")
	}

	reg := language.NewRegistry()
	if err := reg.Register(&testServiceAdapter{
		id:     "js-ts",
		detect: language.Detection{Matched: true, Confidence: 10},
		err:    errors.New("analyse failed"),
	}); err != nil {
		t.Fatalf("register adapter: %v", err)
	}
	svc = &Service{Registry: reg}
	if _, err := svc.Analyse(context.Background(), Request{RepoPath: ".", Language: "js-ts", TopN: 1}); err == nil {
		t.Fatalf("expected analyse error in single-language mode")
	}
}

func TestRunCandidatesAndDuplicateRootsBranches(t *testing.T) {
	candidate := language.Candidate{
		Adapter: &testServiceAdapter{
			id:     "ok",
			detect: language.Detection{Matched: true, Confidence: 50},
			analyse: report.Report{
				Dependencies: []report.DependencyReport{{Name: "dep"}},
			},
		},
		Detection: language.Detection{
			Matched:    true,
			Confidence: 50,
			Roots:      []string{".", "."},
		},
	}
	svc := &Service{}
	reports, _, _, err := svc.runCandidateOnRoots(context.Background(), Request{RepoPath: ".", Language: "all", TopN: 1}, ".", candidate, nil)
	if err != nil {
		t.Fatalf("runCandidateOnRoots: %v", err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected duplicate roots to be de-duped, got %d reports", len(reports))
	}

	broken := language.Candidate{
		Adapter: &testServiceAdapter{id: "broken", detect: language.Detection{Matched: true}, err: errors.New("boom")},
		Detection: language.Detection{
			Matched: true,
		},
	}
	if _, _, _, err := svc.runCandidates(context.Background(), Request{RepoPath: ".", Language: "js-ts", TopN: 1}, ".", []language.Candidate{broken}, nil); err == nil {
		t.Fatalf("expected runCandidates error for single-language adapter failure")
	}
}

func TestMergeSortAndPriorityHelperBranches(t *testing.T) {
	imports := mergeImportUses([]report.ImportUse{{Module: "b", Name: "x"}}, []report.ImportUse{{Module: "a", Name: "x"}})
	if len(imports) != 2 || imports[0].Module != "a" {
		t.Fatalf("expected import sort by module, got %#v", imports)
	}

	refs := mergeSymbolRefs([]report.SymbolRef{{Module: "z", Name: "a"}}, []report.SymbolRef{{Module: "a", Name: "a"}})
	if len(refs) != 2 || refs[0].Module != "a" {
		t.Fatalf("expected symbol ref sort by module, got %#v", refs)
	}

	recs := mergeRecommendations([]report.Recommendation{{Code: "b", Priority: "medium"}}, []report.Recommendation{{Code: "a", Priority: "medium"}})
	if len(recs) != 2 || recs[0].Code != "a" {
		t.Fatalf("expected recommendation tie-break sort by code, got %#v", recs)
	}

	if rank := report.RecommendationPriorityRank("unknown"); rank != 3 {
		t.Fatalf("expected unknown priority rank 3, got %d", rank)
	}
}

func TestResolveRemovalCandidateWeights(t *testing.T) {
	defaults := report.DefaultRemovalCandidateWeights()
	if got := resolveRemovalCandidateWeights(nil); got != defaults {
		t.Fatalf("expected default removal candidate weights, got %#v", got)
	}
	custom := &report.RemovalCandidateWeights{Usage: 2, Impact: 3, Confidence: 5}
	got := resolveRemovalCandidateWeights(custom)
	if got.Usage != 0.2 || got.Impact != 0.3 || got.Confidence != 0.5 {
		t.Fatalf("expected normalized custom weights, got %#v", got)
	}
}

func TestRuntimeUsageSignalsAndMergeCorrelation(t *testing.T) {
	cases := []struct {
		name       string
		usage      *report.RuntimeUsage
		hasStatic  bool
		hasRuntime bool
	}{
		{name: "nil", usage: nil, hasStatic: false, hasRuntime: false},
		{
			name:       "static-only correlation",
			usage:      &report.RuntimeUsage{LoadCount: 0, Correlation: report.RuntimeCorrelationStaticOnly},
			hasStatic:  true,
			hasRuntime: false,
		},
		{
			name:       "runtime-only correlation",
			usage:      &report.RuntimeUsage{LoadCount: 2, Correlation: report.RuntimeCorrelationRuntimeOnly},
			hasStatic:  false,
			hasRuntime: true,
		},
		{
			name:       "overlap correlation",
			usage:      &report.RuntimeUsage{LoadCount: 3, Correlation: report.RuntimeCorrelationOverlap},
			hasStatic:  true,
			hasRuntime: true,
		},
		{
			name:       "legacy runtime-only bool",
			usage:      &report.RuntimeUsage{LoadCount: 1, RuntimeOnly: true},
			hasStatic:  false,
			hasRuntime: true,
		},
	}

	for _, tc := range cases {
		gotStatic, gotRuntime := runtimeUsageSignals(tc.usage)
		if gotStatic != tc.hasStatic || gotRuntime != tc.hasRuntime {
			t.Fatalf("%s: expected static/runtime %v/%v got %v/%v", tc.name, tc.hasStatic, tc.hasRuntime, gotStatic, gotRuntime)
		}
	}

	if got := mergeRuntimeCorrelation(true, false); got != report.RuntimeCorrelationStaticOnly {
		t.Fatalf("expected static-only merge correlation, got %q", got)
	}
	if got := mergeRuntimeCorrelation(false, true); got != report.RuntimeCorrelationRuntimeOnly {
		t.Fatalf("expected runtime-only merge correlation, got %q", got)
	}
	if got := mergeRuntimeCorrelation(true, true); got != report.RuntimeCorrelationOverlap {
		t.Fatalf("expected overlap merge correlation, got %q", got)
	}
}

func TestSupportsJSTraceLanguage(t *testing.T) {
	if !supportsJSTraceLanguage("all") {
		t.Fatalf("expected all to support runtime-only rows")
	}
	if !supportsJSTraceLanguage("js-ts") {
		t.Fatalf("expected js-ts to support runtime-only rows")
	}
	if supportsJSTraceLanguage("python") {
		t.Fatalf("did not expect python-only mode to support runtime-only js rows")
	}
}

func TestMergeCodemodReportBranches(t *testing.T) {
	if got := mergeCodemodReport(nil, nil); got != nil {
		t.Fatalf("expected nil codemod merge result, got %#v", got)
	}

	right := &report.CodemodReport{
		Mode: codemodModeSuggestOnly,
		Suggestions: []report.CodemodSuggestion{
			{File: "b.ts", Line: 2, ImportName: "map", ToModule: lodashMapRuntimeModule},
		},
	}
	got := mergeCodemodReport(nil, right)
	if got == nil || got.Mode != codemodModeSuggestOnly || len(got.Suggestions) != 1 {
		t.Fatalf("expected right-only codemod copy, got %#v", got)
	}

	left := &report.CodemodReport{
		Mode: "",
		Suggestions: []report.CodemodSuggestion{
			{File: "a.ts", Line: 1, ImportName: "map", ToModule: lodashMapRuntimeModule},
		},
		Skips: []report.CodemodSkip{
			{File: "a.ts", Line: 1, ReasonCode: "unsupported", ImportName: "map"},
		},
	}
	right = &report.CodemodReport{
		Mode: codemodModeSuggestOnly,
		Suggestions: []report.CodemodSuggestion{
			{File: "a.ts", Line: 1, ImportName: "map", ToModule: lodashMapRuntimeModule},
			{File: "z.ts", Line: 9, ImportName: "filter", ToModule: lodashFilterRuntimeModule},
		},
		Skips: []report.CodemodSkip{
			{File: "a.ts", Line: 1, ReasonCode: "unsupported", ImportName: "map"},
			{File: "z.ts", Line: 9, ReasonCode: "dynamic", ImportName: "filter"},
		},
	}
	got = mergeCodemodReport(left, right)
	if got == nil || got.Mode != codemodModeSuggestOnly {
		t.Fatalf("expected merged codemod mode fallback from right, got %#v", got)
	}
	if len(got.Suggestions) != 2 || len(got.Skips) != 2 {
		t.Fatalf("expected deduped merged codemod entries, got %#v", got)
	}
}

func TestResolveLowConfidenceWarningThresholdOverride(t *testing.T) {
	value := 22
	if got := resolveLowConfidenceWarningThreshold(&value); got != 22 {
		t.Fatalf("expected override threshold 22, got %d", got)
	}
}

func TestMergeRuntimeModuleAndSymbolUsage(t *testing.T) {
	modules := mergeRuntimeModuleUsage([]report.RuntimeModuleUsage{{Module: "a", Count: 1}}, []report.RuntimeModuleUsage{{Module: "a", Count: 2}, {Module: "b", Count: 1}})
	if len(modules) != 2 || modules[0].Module != "a" || modules[0].Count != 3 {
		t.Fatalf("unexpected merged runtime modules: %#v", modules)
	}

	symbols := mergeRuntimeSymbolUsage([]report.RuntimeSymbolUsage{{Symbol: "map", Module: lodashMapRuntimeModule, Count: 1}, {Symbol: "filter", Module: lodashFilterRuntimeModule, Count: 1}}, []report.RuntimeSymbolUsage{{Symbol: "map", Module: lodashMapRuntimeModule, Count: 2}, {Symbol: "chunk", Module: "lodash/chunk", Count: 1}, {Symbol: "flatten", Module: "lodash/flatten", Count: 1}, {Symbol: "groupBy", Module: "lodash/groupBy", Count: 1}, {Symbol: "pick", Module: "lodash/pick", Count: 1}})
	if len(symbols) != 5 {
		t.Fatalf("expected top-5 merged runtime symbols, got %#v", symbols)
	}
	if symbols[0].Symbol != "map" || symbols[0].Count != 3 {
		t.Fatalf("expected merged map runtime symbol first, got %#v", symbols[0])
	}
}

func TestMergeRuntimeUsage(t *testing.T) {
	if mergeRuntimeUsage(nil, nil) != nil {
		t.Fatalf("expected nil runtime usage when both sides are nil")
	}

	merged := mergeRuntimeUsage(&report.RuntimeUsage{LoadCount: 2, Correlation: report.RuntimeCorrelationRuntimeOnly, RuntimeOnly: true, Modules: []report.RuntimeModuleUsage{{Module: lodashMapRuntimeModule, Count: 1}}, TopSymbols: []report.RuntimeSymbolUsage{{Symbol: "map", Module: lodashMapRuntimeModule, Count: 1}}}, &report.RuntimeUsage{LoadCount: 1, Correlation: report.RuntimeCorrelationStaticOnly, Modules: []report.RuntimeModuleUsage{{Module: lodashFilterRuntimeModule, Count: 2}}, TopSymbols: []report.RuntimeSymbolUsage{{Symbol: "filter", Module: lodashFilterRuntimeModule, Count: 2}}})

	if merged == nil || merged.LoadCount != 3 {
		t.Fatalf("expected merged load count 3, got %#v", merged)
	}
	if merged.Correlation != report.RuntimeCorrelationOverlap || merged.RuntimeOnly {
		t.Fatalf("expected overlap non-runtime-only merge, got %#v", merged)
	}
	if len(merged.Modules) != 2 || len(merged.TopSymbols) != 2 {
		t.Fatalf("expected merged runtime modules/symbols, got %#v", merged)
	}
}

func TestMergeRecommendationsNormalizedPriorityTies(t *testing.T) {
	left := []report.Recommendation{
		{Code: "b", Priority: " HIGH "}, {Code: "f", Priority: "unknown"},
		{Code: "d", Priority: "low"}, {Code: "same", Priority: "high", Message: "old"},
	}
	right := []report.Recommendation{
		{Code: "a", Priority: "high"}, {Code: "c", Priority: "Medium"},
		{Code: "e", Priority: ""}, {Code: "same", Priority: "LOW", Message: "replacement"},
	}
	for range 20 {
		got := mergeRecommendations(left, right)
		want := []string{"a", "b", "c", "d", "same", "e", "f"}
		if len(got) != len(want) {
			t.Fatalf("recommendations = %#v, want %d entries", got, len(want))
		}
		for i, code := range want {
			if got[i].Code != code {
				t.Fatalf("recommendation %d = %q, want %q", i, got[i].Code, code)
			}
		}
		if !reflect.DeepEqual(got[4], right[3]) {
			t.Fatalf("merge must retain the right-hand recommendation unchanged: %#v", got[4])
		}
	}
}
