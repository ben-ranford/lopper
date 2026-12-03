package js

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/language"
	"github.com/ben-ranford/lopper/internal/report"
)

func TestWorkspaceCatalogSharesBudgetsAcrossSearchRoots(t *testing.T) {
	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{
		jsPackageFile:                             `{"workspaces":["alpha/*","beta/*"]}`,
		"alpha/one/package.json":                  `{"dependencies":{"first-dep":"^1.0.0"}}`,
		"alpha/one/readme.txt":                    "not a candidate manifest",
		"beta/two/package.json":                   `{"dependencies":{"second-dep":"^1.0.0"}}`,
		"alpha/node_modules/ignored/package.json": `{"dependencies":{"ignored-dep":"^1.0.0"}}`,
	})
	installWorkspaceCatalogDependencies(t, repo, "first-dep", "second-dep", "ignored-dep")

	for _, tc := range []struct {
		name   string
		limits workspaceCatalogLimits
		reason string
	}{
		{name: "normal selection", limits: workspaceCatalogLimits{entries: 20, manifests: 2, matchWork: 1000}},
		{name: "shared traversal", limits: workspaceCatalogLimits{entries: 5, manifests: 3, matchWork: 1000}, reason: "5 traversal entries"},
		{name: "shared manifest count", limits: workspaceCatalogLimits{entries: 20, manifests: 1, matchWork: 1000}, reason: "1 candidate files"},
		{name: "shared matching work", limits: workspaceCatalogLimits{entries: 20, manifests: 3, matchWork: 320}, reason: "pattern matching work limit of 320"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter := NewAdapter()
			adapter.workspaceLimits = tc.limits
			req := language.Request{RepoPath: repo, TopN: 10}
			result, err := adapter.Analyse(t.Context(), req)
			if err != nil {
				t.Fatalf("analyse workspace catalog: %v", err)
			}
			assertWorkspaceCatalogBudgetResult(t, result, tc.reason)

			repeated, err := adapter.Analyse(t.Context(), req)
			if err != nil {
				t.Fatalf("repeat workspace catalog analysis: %v", err)
			}
			assertWorkspaceCatalogBudgetResult(t, repeated, tc.reason)
			if !slices.Equal(result.Warnings, repeated.Warnings) {
				t.Fatalf("expected stable warnings, got %v and %v", result.Warnings, repeated.Warnings)
			}
		})
	}
}

func TestWorkspaceCatalogRequiresTheFullPatternSet(t *testing.T) {
	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{"packages/first/package.json": "{}"})
	manyPatterns := []string{"packages/*"}
	for i := range maxWorkspaceCatalogPatterns {
		manyPatterns = append(manyPatterns, fmt.Sprintf("optional/package-%d/*", i))
	}
	for _, tc := range []struct {
		name     string
		patterns []string
		reason   string
	}{
		{name: "pattern count", patterns: manyPatterns, reason: "256 workspace patterns"},
		{name: "exclusion length", patterns: []string{"packages/*", "!packages/" + strings.Repeat("x", maxWorkspaceCatalogPatternBytes)}, reason: "workspace pattern size limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dirs, warnings, gaps := discoverWorkspacePackageDirs(t.Context(), repo, tc.patterns, defaultWorkspaceCatalogLimits())
			if len(dirs) != 0 || len(warnings) != 1 || len(gaps) != 1 {
				t.Fatalf("expected no inferred package directories and one coverage gap, got %v, %v and %#v", dirs, warnings, gaps)
			}
			if !strings.Contains(warnings[0], tc.reason) || !slices.Equal(gaps[0].Evidence, warnings) {
				t.Fatalf("expected the pattern limit warning in the coverage evidence, got %v and %#v", warnings, gaps)
			}
		})
	}
}

func TestCanceledWorkspaceDiscoveryStopsBeforeScanningPackageRoots(t *testing.T) {
	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{"packages/first/package.json": "{}"})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	dirs, warnings, gaps := discoverWorkspacePackageDirs(ctx, repo, []string{"packages/*"}, defaultWorkspaceCatalogLimits())
	if len(dirs) != 0 || len(warnings) != 0 || len(gaps) != 0 {
		t.Fatalf("expected cancellation to stop before discovery, got %v, %v and %#v", dirs, warnings, gaps)
	}
}

func assertWorkspaceCatalogBudgetResult(t *testing.T, result report.Report, reason string) {
	t.Helper()
	var names []string
	for _, dep := range result.Dependencies {
		names = append(names, dep.Name)
	}
	slices.Sort(names)
	if reason == "" {
		if len(result.CoverageGaps) != 0 || !slices.Equal(names, []string{"first-dep", "second-dep"}) {
			t.Fatalf("expected both workspace packages and no gap, got %v and %#v", names, result.CoverageGaps)
		}
		return
	}
	if !slices.Equal(names, []string{"first-dep"}) || len(result.CoverageGaps) != 1 {
		t.Fatalf("expected the first package and one gap, got %v and %#v", names, result.CoverageGaps)
	}
	gap := result.CoverageGaps[0]
	if gap.Code != report.CoverageGapJSWorkspaceCatalogLimit || gap.Language != "js-ts" || gap.Path != "." || len(gap.Evidence) != 1 {
		t.Fatalf("expected one repository-relative workspace coverage gap, got %#v", gap)
	}
	if !strings.Contains(gap.Evidence[0], reason) || !slices.Contains(result.Warnings, gap.Evidence[0]) {
		t.Fatalf("expected the same limit diagnostic in warnings and coverage evidence, got %#v", gap)
	}
}

func testWorkspaceCatalog(t *testing.T, repo string) workspaceDependencyCatalog {
	t.Helper()
	return loadWorkspaceDependencyCatalog(t.Context(), repo, defaultWorkspaceCatalogLimits())
}

func testWorkspacePackageDirs(t *testing.T, repo string, patterns []string) ([]string, []string) {
	t.Helper()
	dirs, warnings, gaps := discoverWorkspacePackageDirs(t.Context(), repo, patterns, defaultWorkspaceCatalogLimits())
	if len(gaps) != 0 {
		t.Fatalf("ordinary fixture exceeded the workspace budget: %#v", gaps)
	}
	return dirs, warnings
}

func testWorkspacePackageDirsInRoot(t *testing.T, repo, manifest, root string, patterns []workspacePattern) (map[string]struct{}, []string) {
	t.Helper()
	budget := newWorkspaceDiscoveryBudget(defaultWorkspaceCatalogLimits(), manifest, patterns)
	dirs, warnings, truncated := discoverWorkspacePackageDirsInRoot(t.Context(), repo, manifest, root, patterns, budget)
	if truncated != "" {
		t.Fatalf("ordinary fixture exceeded the workspace budget: %s", truncated)
	}
	return dirs, warnings
}

func testTopDependencyOptions(t *testing.T, repo string, minUsage int) topDependencyOptions {
	t.Helper()
	return topDependencyOptions{
		minUsagePercentForRecommendations: minUsage,
		weights:                           report.DefaultRemovalCandidateWeights(),
		workspaceCatalog:                  testWorkspaceCatalog(t, repo),
	}
}
