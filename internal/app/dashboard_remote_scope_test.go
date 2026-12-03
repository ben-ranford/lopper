package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/analysis"
	"github.com/ben-ranford/lopper/internal/dashboard"
	"github.com/ben-ranford/lopper/internal/testutil"
	"github.com/ben-ranford/lopper/internal/workspace"
)

func TestDashboardRemoteDefaultAnalysisCacheSurvivesCheckoutRefresh(t *testing.T) {
	cacheRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(dashboardRepoCacheEnv, cacheRoot)
	repo := initDashboardRemoteGitRepo(t)
	testutil.MustWriteFile(t, filepath.Join(repo, "package.json"), `{"name":"dashboard-fixture","private":true}`)
	testutil.MustWriteFile(t, filepath.Join(repo, "index.js"), "export const result = 42;\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "-c", "user.name=Lopper Test", "-c", "user.email=lopper@example.invalid", "commit", "-m", "add JavaScript fixture")
	repos := []dashboard.RepoInput{{Name: "remote", RepoURL: fileURL(repo), Language: "js"}}
	application := &App{Analyzer: analysis.NewService()}
	ctx := t.Context()
	request := DashboardRequest{Features: mustResolveAppTestFeatures(t, DashboardAnalysisPolicyPreviewFeature)}
	for _, test := range []struct {
		name   string
		hits   int
		writes int
	}{
		{"first analysis", 0, 1},
		{"after checkout refresh", 1, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := application.prepareDashboardExecutionPlan(ctx, request, repos)
			result := application.executeDashboardAnalysisPlan(ctx, plan)[0]
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			cache := result.Report.Cache
			if cache == nil || !cache.Enabled || cache.Hits != test.hits || cache.Writes != test.writes {
				t.Fatalf("unexpected remote cache metadata: %#v; want %d hits and %d writes", cache, test.hits, test.writes)
			}
			assertDashboardRemoteCacheLocation(t, cacheRoot, cache.Path, result.Input.Path)
		})
	}
	legacyPlan := application.prepareDashboardExecutionPlan(ctx, DashboardRequest{}, repos)
	if len(legacyPlan.jobs) != 1 || legacyPlan.jobs[0].analyseInput.Cache != nil {
		t.Fatalf("remote cache default changed with the preview disabled: %#v", legacyPlan)
	}
}

func assertDashboardRemoteCacheLocation(t *testing.T, cacheRoot, cachePath, checkoutPath string) {
	t.Helper()
	if !dashboardAnalysisCachePathWithin(filepath.Join(cacheRoot, "analysis"), cachePath) {
		t.Fatalf("cache %q is outside the host analysis directory", cachePath)
	}
	if _, err := os.Lstat(filepath.Join(checkoutPath, ".lopper-cache")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected the checkout to have no local analysis cache, got %v", err)
	}
}

func TestDashboardRemoteChangedPackagesUsesPinnedRevisionParent(t *testing.T) {
	t.Setenv(dashboardRepoCacheEnv, t.TempDir())
	repo, initialCommit, firstChange, headCommit := dashboardRemoteChangedPackageFixture(t)
	scope := ScopeModeChangedPackages
	include := []string{"packages/**"}
	cache := false
	changedScope := dashboard.AnalysisOptions{ScopeMode: &scope, Include: &include, Cache: &cache}
	defaultScope := dashboard.AnalysisOptions{Cache: &cache}
	repoURL := fileURL(repo)
	repos := []dashboard.RepoInput{
		{Name: "head", RepoURL: repoURL, Language: "go", Analysis: changedScope},
		{Name: "branch", RepoURL: repoURL, Language: "go", Analysis: changedScope, Revision: dashboard.RepoRevision{Branch: "stable"}},
		{Name: "tag", RepoURL: repoURL, Language: "go", Analysis: changedScope, Revision: dashboard.RepoRevision{Tag: "release"}},
		{Name: "commit", RepoURL: repoURL, Language: "go", Analysis: changedScope, Revision: dashboard.RepoRevision{Commit: firstChange}},
		{Name: "root commit", RepoURL: repoURL, Language: "go", Analysis: changedScope, Revision: dashboard.RepoRevision{Commit: initialCommit}},
		{Name: "default scope", RepoURL: repoURL, Language: "go", Analysis: defaultScope},
	}
	want := []struct {
		commit   string
		packages []string
	}{
		{headCommit, []string{"packages/b"}},
		{firstChange, []string{"packages/a"}},
		{firstChange, []string{"packages/a"}},
		{firstChange, []string{"packages/a"}},
		{initialCommit, []string{"packages/a", "packages/b"}},
		{headCommit, []string{"."}},
	}

	ctx := context.Background()
	application := &App{Analyzer: analysis.NewService()}
	for _, phase := range []string{"clone", "refresh"} {
		t.Run(phase, func(t *testing.T) {
			plan := application.prepareDashboardExecutionPlan(ctx, DashboardRequest{}, repos)
			results := application.executeDashboardAnalysisPlan(ctx, plan)
			for i, result := range results {
				assertDashboardRemoteScopeResult(t, result, want[i].commit, want[i].packages)
			}

			defaultResult := results[len(results)-1]
			if defaultResult.Input.Path == results[0].Input.Path {
				t.Fatal("default and changed-package checkouts share a path")
			}
			if _, err := workspace.ChangedFiles(defaultResult.Input.Path); err == nil || !strings.Contains(err.Error(), "HEAD~1") {
				t.Fatalf("expected default checkout to retain depth one, got %v", err)
			}
		})
	}
}

func assertDashboardRemoteScopeResult(t *testing.T, result dashboard.RepoAnalysis, wantCommit string, wantPackages []string) {
	t.Helper()
	if result.Err != nil {
		t.Fatalf("%s: %v", result.Input.Name, result.Err)
	}
	if result.Input.ResolvedCommit != wantCommit {
		t.Fatalf("%s: commit = %q, want %q", result.Input.Name, result.Input.ResolvedCommit, wantCommit)
	}
	if result.Report.Scope == nil || !slices.Equal(result.Report.Scope.Packages, wantPackages) {
		t.Fatalf("%s: scope = %#v, want packages %v (warnings %v)", result.Input.Name, result.Report.Scope, wantPackages, result.Report.Warnings)
	}
	fellBack := slices.ContainsFunc(result.Report.Warnings, func(warning string) bool {
		return strings.Contains(warning, "unable to resolve changed packages")
	})
	if fellBack != (result.Input.Name == "root commit") {
		t.Fatalf("%s: unexpected fallback state (warnings %v)", result.Input.Name, result.Report.Warnings)
	}
}

func dashboardRemoteChangedPackageFixture(t *testing.T) (repo, initialCommit, firstChange, headCommit string) {
	t.Helper()
	repo = t.TempDir()
	testutil.RunGit(t, repo, "init", "-b", "main")
	testutil.RunGit(t, repo, "config", "user.name", "Lopper Test")
	testutil.RunGit(t, repo, "config", "user.email", "test@example.invalid")
	for _, name := range []string{"a", "b"} {
		testutil.MustWriteFile(t, filepath.Join(repo, "packages", name, "go.mod"), "module example.com/"+name+"\n\ngo 1.22\n")
		testutil.MustWriteFile(t, filepath.Join(repo, "packages", name, "main.go"), "package "+name+"\n")
	}
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "initial")
	initialCommit = gitHead(t, repo)

	testutil.MustWriteFile(t, filepath.Join(repo, "packages", "a", "main.go"), "package a\n\nconst changed = true\n")
	testutil.RunGit(t, repo, "commit", "-am", "change a")
	firstChange = gitHead(t, repo)
	testutil.RunGit(t, repo, "branch", "stable", firstChange)
	testutil.RunGit(t, repo, "tag", "-a", "release", "-m", "release")

	testutil.MustWriteFile(t, filepath.Join(repo, "packages", "b", "main.go"), "package b\n\nconst changed = true\n")
	testutil.RunGit(t, repo, "commit", "-am", "change b")
	return repo, initialCommit, firstChange, gitHead(t, repo)
}
