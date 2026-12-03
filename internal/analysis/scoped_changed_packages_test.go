package analysis

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestAnalyseChangedPackagesInScopedGitWorkspace(t *testing.T) {
	repo := t.TempDir()
	repoPath := filepath.Join(repo, "subdir")
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(repoPath, name, "go.mod"), "module example.com/"+name+"\n\ngo 1.22\n")
		writeFile(t, filepath.Join(repoPath, name, "main.go"), "package "+name+"\n")
	}
	// This similarly named sibling must never be attributed to the selected repo.
	writeFile(t, filepath.Join(repo, "subdir-other", "c", "main.go"), "package c\n")
	testutil.RunGit(t, repo, "init", "-b", "main")
	testutil.RunGit(t, repo, "config", "user.email", "test@example.invalid")
	testutil.RunGit(t, repo, "config", "user.name", "Lopper Test")
	diffConfig := filepath.Join(t.TempDir(), "diff.config")
	writeFile(t, diffConfig, "[diff]\nrelative = true\n")
	testutil.RunGit(t, repo, "config", "include.path", diffConfig)
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "base")

	writeFile(t, filepath.Join(repoPath, "a", "main.go"), "package a\n\nconst changed = true\n")
	writeFile(t, filepath.Join(repo, "subdir-other", "c", "main.go"), "package c\n\nconst sibling = true\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "change selected and sibling paths")
	writeFile(t, filepath.Join(repoPath, "b", "dirty.go"), "package b\n")

	service := NewService()
	neutralFilter := []string{"**"}
	wantGitChanges := []string{"a", "b"}
	tests := []struct {
		name     string
		include  []string
		explicit bool
		files    []string
		want     []string
	}{
		{name: "unfiltered", want: wantGitChanges},
		{name: "neutral filter", include: neutralFilter, want: wantGitChanges},
		{name: "explicit relative", include: neutralFilter, explicit: true, files: []string{"c/main.go"}, want: []string{"c"}},
		{name: "explicit absolute", include: neutralFilter, explicit: true, files: []string{filepath.Join(repoPath, "c", "main.go")}, want: []string{"c"}},
		{name: "explicit empty", include: neutralFilter, explicit: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := service.Analyse(context.Background(), Request{
				RepoPath:             repoPath,
				TopN:                 1,
				Language:             "go",
				ScopeMode:            ScopeModeChangedPackages,
				IncludePatterns:      test.include,
				ChangedFiles:         test.files,
				ChangedFilesExplicit: test.explicit,
				Cache:                &CacheOptions{Enabled: false},
			})
			if err != nil {
				t.Fatalf("analyse scoped Git workspace: %v", err)
			}
			if result.Scope == nil || result.Scope.Mode != ScopeModeChangedPackages || !slices.Equal(result.Scope.Packages, test.want) {
				t.Fatalf("scope = %#v, want changed packages %v (warnings %v)", result.Scope, test.want, result.Warnings)
			}
			requireNoChangedPackagesFallback(t, result.Warnings)
		})
	}
}

func requireNoChangedPackagesFallback(t *testing.T, warnings []string) {
	t.Helper()
	for _, warning := range warnings {
		if strings.Contains(warning, "unable to resolve changed packages") {
			t.Fatalf("unexpected changed-package fallback: %s", warning)
		}
	}
}
