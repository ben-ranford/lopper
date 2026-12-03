package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/analysis"
	"github.com/ben-ranford/lopper/internal/dashboard"
)

func TestDashboardExecutionUsesEffectiveOptions(t *testing.T) {
	repo := t.TempDir()
	tracePath := filepath.Join(t.TempDir(), "trace.ndjson")
	scope, profile, cache := " PACKAGE ", " NODE-REQUIRE ", false
	include := []string{"src/**"}
	exclude := []string{"src/generated/**"}
	recorder := &fakeAnalyzer{}
	application := &App{Analyzer: recorder}
	request := DefaultRequest()
	request.Mode = ModeDashboard
	request.Dashboard.Features = mustResolveAppTestFeatures(t, DashboardAnalysisPolicyPreviewFeature)
	request.Dashboard.Repos = []DashboardRepo{{
		Path: repo, Analysis: dashboard.AnalysisOptions{Include: &include, Exclude: &exclude},
	}}
	request.Dashboard.Analysis = dashboard.AnalysisOptions{
		ScopeMode: &scope, RuntimeProfile: &profile, RuntimeTrace: &tracePath, Cache: &cache,
	}

	if _, err := application.Execute(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	got := recorder.lastReq
	if got.ScopeMode != analysis.ScopeModePackage || got.RuntimeProfile != "node-require" ||
		got.RuntimeTracePath != tracePath || !got.RuntimeTracePathExplicit || got.Cache == nil || got.Cache.Enabled ||
		!slices.Equal(got.IncludePatterns, include) || !slices.Equal(got.ExcludePatterns, exclude) {
		t.Fatalf("unexpected dashboard analysis: %#v", got)
	}
	got.IncludePatterns[0] = "changed"
	if include[0] != "src/**" {
		t.Fatal("dashboard worker did not receive its own copy of the patterns")
	}
}

func TestDashboardExecutionResolvesTraceRelativeToRepo(t *testing.T) {
	repo := t.TempDir()
	trace := " trace.ndjson "
	options := dashboardExecutionOptions(dashboard.RepoInput{
		Path: repo, Analysis: dashboard.AnalysisOptions{RuntimeTrace: &trace},
	})
	if options.runtimeTrace != filepath.Join(repo, "trace.ndjson") {
		t.Fatalf("relative trace was resolved to %q", options.runtimeTrace)
	}
}

func TestResolveDashboardRequestRejectsInvalidEffectiveAnalysisOptions(t *testing.T) {
	invalid := "unexpected"
	for _, test := range []struct {
		name    string
		options dashboard.AnalysisOptions
	}{
		{"scope mode", dashboard.AnalysisOptions{ScopeMode: &invalid}},
		{"runtime profile", dashboard.AnalysisOptions{RuntimeProfile: &invalid}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := resolveDashboardRequest(DashboardRequest{
				Repos:    []DashboardRepo{{Path: ".", Analysis: test.options}},
				Features: mustResolveAppTestFeatures(t, DashboardAnalysisPolicyPreviewFeature),
			})
			if err == nil || !strings.Contains(err.Error(), test.name) {
				t.Fatalf("wanted a validation error for %s, got %v", test.name, err)
			}
		})
	}
}

func TestDashboardExecutionResolvesExplicitRemoteCacheOptions(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache, readOnly, path := true, true, filepath.Join("cache", "custom")
	remote := dashboard.RepoInput{
		RepoURL: "https://example.com/team/project.git",
		Path:    filepath.Join(root, "checkout"),
		Analysis: dashboard.AnalysisOptions{
			Cache: &cache, CachePath: &path, CacheReadOnly: &readOnly,
		},
	}
	planFor := func(repo dashboard.RepoInput) *analysis.CacheOptions {
		t.Helper()
		plan := planPreparedDashboardExecution(DashboardRequest{}, []dashboardPreparedRepo{{input: repo, remoteCacheRoot: root}}, initialDashboardResults([]dashboard.RepoInput{repo}))
		if len(plan.jobs) != 1 || plan.initialResults[0].Err != nil {
			t.Fatalf("planning analysis for %s: %v", repo.RepoURL, plan.initialResults[0].Err)
		}
		return plan.jobs[0].analyseInput.Cache
	}
	got := planFor(remote)
	if got == nil || !got.Enabled || !got.ReadOnly || !filepath.IsAbs(got.Path) ||
		filepath.Base(got.Path) != "custom" || filepath.Base(filepath.Dir(got.Path)) != "cache" ||
		!dashboardAnalysisCachePathWithin(filepath.Join(root, "analysis"), got.Path) || dashboardPathWithinDir(remote.Path, got.Path) {
		t.Fatalf("unexpected remote cache options: %#v", got)
	}
	remote.Path = filepath.Join(root, "replacement-checkout")
	if updated := planFor(remote); updated.Path != got.Path {
		t.Fatalf("cache path changed with checkout: %q, want %q", updated.Path, got.Path)
	}
	otherRemote := remote
	otherRemote.RepoURL = "https://example.com/other/project.git"
	if updated := planFor(otherRemote); updated.Path == got.Path {
		t.Fatalf("cache path reused for another repository: %q", updated.Path)
	}
	remote.Revision = dashboard.RepoRevision{Branch: "maintained"}
	if updated := planFor(remote); updated.Path == got.Path {
		t.Fatalf("cache path reused for another revision: %q", updated.Path)
	}
	remote.Analysis.CachePath = nil
	if updated := planFor(remote); !updated.Enabled || !updated.ReadOnly || !dashboardAnalysisCachePathWithin(filepath.Join(root, "analysis"), updated.Path) {
		t.Fatalf("enabled remote cache without an explicit path: %#v", updated)
	}
	remote.Analysis = dashboard.AnalysisOptions{}
	if got := planFor(remote); got != nil {
		t.Fatalf("default remote cache options changed: %#v", got)
	}
}

func TestDashboardExecutionClassifiesLocalAnalysisCacheTrust(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	relative := filepath.Join("cache", "custom")
	external := filepath.Join(t.TempDir(), "external")
	tests := []struct {
		name      string
		repoPaths []string
		cachePath string
		wantPaths []analysis.CacheOptions
	}{
		{
			name: "shared relative path", repoPaths: []string{first, second}, cachePath: relative,
			wantPaths: []analysis.CacheOptions{
				{Enabled: true, ResolvedPath: filepath.Join(first, relative)},
				{Enabled: true, ResolvedPath: filepath.Join(second, relative)},
			},
		},
		{
			name: "absolute checkout path", repoPaths: []string{first}, cachePath: filepath.Join(first, relative),
			wantPaths: []analysis.CacheOptions{{Enabled: true, ResolvedPath: filepath.Join(first, relative)}},
		},
		{
			name: "absolute external path", repoPaths: []string{first}, cachePath: external,
			wantPaths: []analysis.CacheOptions{{Enabled: true, Path: external}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := DashboardRequest{
				Analysis: dashboard.AnalysisOptions{CachePath: &test.cachePath},
				Features: mustResolveAppTestFeatures(t, DashboardAnalysisPolicyPreviewFeature),
			}
			for _, path := range test.repoPaths {
				request.Repos = append(request.Repos, DashboardRepo{Path: path})
			}
			resolved, err := resolveDashboardRequest(request)
			if err != nil {
				t.Fatal(err)
			}
			plan := planDashboardExecution(request, resolved.repos)
			if len(plan.jobs) != len(test.wantPaths) {
				t.Fatalf("planned %d jobs, want %d", len(plan.jobs), len(test.wantPaths))
			}
			for index, want := range test.wantPaths {
				if got := plan.jobs[index].analyseInput.Cache; got == nil || *got != want {
					t.Fatalf("job %d cache options %#v, want %#v", index, got, want)
				}
			}
		})
	}
}

func TestDashboardExecutionClassifiesCacheInAliasedLocalRepo(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "repo-alias")
	if err := os.Symlink(repo, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	path := filepath.Join(repo, "cache")
	plan := planDashboardExecution(DashboardRequest{}, []dashboard.RepoInput{{
		Path: alias, Analysis: dashboard.AnalysisOptions{CachePath: &path},
	}})
	if got := plan.jobs[0].analyseInput.Cache; got == nil || !got.Enabled || got.Path != "" || got.ResolvedPath != path {
		t.Fatalf("cache inside the aliased checkout should follow repository-local trust: %#v", got)
	}
}

func TestDashboardExecutionKeepsNestedPackageCacheWithinCheckoutBoundary(t *testing.T) {
	for _, kind := range []string{"directory", "gitfile"} {
		t.Run(kind, func(t *testing.T) {
			checkout, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(checkout, ".git")
			if kind == "gitfile" {
				err = os.WriteFile(marker, []byte("gitdir: ../git-metadata\n"), 0o600)
			} else {
				err = os.Mkdir(marker, 0o700)
			}
			if err != nil {
				t.Fatal(err)
			}
			pkg := filepath.Join(checkout, "packages", "api")
			if err := os.MkdirAll(pkg, 0o700); err != nil {
				t.Fatal(err)
			}
			cachePath := filepath.Join(checkout, ".analysis-cache")
			external := filepath.Join(t.TempDir(), "cache")
			for _, test := range []struct {
				path string
				want analysis.CacheOptions
			}{
				{cachePath, analysis.CacheOptions{Enabled: true, ResolvedPath: cachePath, RepositoryWriteRoot: checkout}},
				{filepath.Join("..", "..", ".analysis-cache"), analysis.CacheOptions{Enabled: true, ResolvedPath: cachePath, RepositoryWriteRoot: checkout}},
				{external, analysis.CacheOptions{Enabled: true, Path: external}},
			} {
				plan := planDashboardExecution(DashboardRequest{}, []dashboard.RepoInput{{
					Path: pkg, Analysis: dashboard.AnalysisOptions{CachePath: &test.path},
				}})
				if got := plan.jobs[0].analyseInput.Cache; got == nil || *got != test.want {
					t.Fatalf("cache options for %q = %#v, want %#v", test.path, got, test.want)
				}
			}
		})
	}
}

func TestDashboardRemoteAnalysisCacheAllowsExternalAbsolutePath(t *testing.T) {
	root := t.TempDir()
	external, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(external, "analysis-cache")
	repo := dashboard.RepoInput{RepoURL: "https://example.com/team/project.git"}
	options := &analysis.CacheOptions{Enabled: true, Path: path}
	got, err := resolveDashboardRemoteAnalysisCache(repo, root, options)
	if err != nil || got == nil || got.Path != path {
		t.Fatalf("wanted the absolute cache path %q, got %#v, %v", path, got, err)
	}
}

func TestDashboardExecutionRejectsCachePathsInManagedCheckouts(t *testing.T) {
	root := t.TempDir()
	repos := []dashboard.RepoInput{{
		RepoURL: "https://example.com/team/project.git",
		Path:    filepath.Join(root, "checkout"),
	}, {Path: t.TempDir()}}
	for _, path := range []string{filepath.Join("..", "cache"), filepath.Join(repos[0].Path, "cache"), filepath.Join(root, "other-checkout", "cache")} {
		t.Run(filepath.ToSlash(path), func(t *testing.T) {
			repos[0].Analysis.CachePath = &path
			plan := planPreparedDashboardExecution(DashboardRequest{}, []dashboardPreparedRepo{
				{input: repos[0], remoteCacheRoot: root}, {index: 1, input: repos[1]},
			}, initialDashboardResults(repos))
			if len(plan.jobs) != 1 || plan.jobs[0].index != 1 || plan.initialResults[0].Err == nil {
				t.Fatalf("wanted the invalid remote cache to fail only its repository: %#v", plan)
			}
		})
	}
}

func TestDashboardRemoteAnalysisCacheRejectsAliasesToManagedCheckout(t *testing.T) {
	root := t.TempDir()
	checkout := filepath.Join(root, "checkout")
	if err := os.Mkdir(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "checkout-alias")
	if err := os.Symlink(checkout, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	repo := dashboard.RepoInput{RepoURL: "https://example.com/team/project.git", Path: checkout}
	if _, err := dashboardRemoteAnalysisCachePath(repo, root, filepath.Join(alias, "cache")); err == nil {
		t.Fatal("wanted a managed checkout reached through a symlink to be rejected")
	}
}
