package scripts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestHooksConcurrentRefreshKeepsCompleteGenerations(t *testing.T) {
	t.Parallel()
	repo := newHookFixture(t)
	selected := func() string {
		return testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	}
	source := filepath.Join(repo, ".githooks", "pre-commit")
	const original = "#!/bin/sh\necho previous-generation\n"
	const revised = "#!/bin/sh\necho current-generation\n"
	writeFileMode(t, source, original, 0o755)
	runCommand(t, repo, "make", "hooks-install")
	previous := selected()
	previousHook := filepath.Join(previous, "pre-commit")
	writeFileMode(t, source, revised, 0o755)

	type result struct {
		output string
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			output, err := hookCommand(repo, "make", "hooks-install")
			results <- result{output, err}
		}()
	}
	var failures []string
	for range 2 {
		if r := <-results; r.err != nil {
			failures = append(failures, r.output)
		}
	}
	if len(failures) == 2 {
		t.Fatalf("neither refresh completed:\n%s", strings.Join(failures, "\n"))
	}
	// A reader that saved the original selection can still invoke it through Git.
	if got := strings.TrimSpace(runCommand(t, repo, "git", "-c", "core.hooksPath="+previous, "hook", "run", "pre-commit")); got != "previous-generation" {
		t.Fatalf("previously selected hook ran %q", got)
	}
	if got := strings.TrimSpace(runCommand(t, repo, "git", "hook", "run", "pre-commit")); got != "current-generation" {
		t.Fatalf("current hook ran %q", got)
	}
	current := selected()
	if current == previous {
		t.Fatal("refresh replaced the previously selected generation in place")
	}
	assertHookFixtureContents(t, previousHook, original)
	assertHookFixtureContents(t, filepath.Join(current, "pre-commit"), revised)
	runCommand(t, repo, "make", "hooks-install")
	if selected() != current {
		t.Fatal("refreshing identical content created another generation")
	}
}

func TestInitialHookCleanupRetainsPublishedGeneration(t *testing.T) {
	repo := newHookFixture(t)
	originalDir := testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	original := filepath.Join(originalDir, "pre-commit")
	originalContents := readFile(t, original)
	temporary := filepath.Join(originalDir, "pre-commit.fixture")
	if err := os.Link(original, temporary); err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, filepath.Join(repo, ".githooks", "pre-commit"), "#!/bin/sh\necho refreshed\n", 0o755)
	runCommand(t, repo, "make", "hooks-install")
	current := testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	if current == originalDir {
		t.Fatal("expected a new hook generation")
	}

	runCommand(t, repo, "sh", "-c",
		`. ./scripts/hook-config-preflight.sh && rollback_initial_hook "$1" "$2"`, "sh", original, temporary)
	if got := readFile(t, original); got != originalContents {
		t.Fatal("initial hook changed during cleanup")
	}
	if got := strings.TrimSpace(runCommand(t, repo, "git", "hook", "run", "pre-commit")); got != "refreshed" {
		t.Fatalf("current hook output = %q, want refreshed", got)
	}
}

func TestHooksRefreshAfterRelativeConfigInclude(t *testing.T) {
	t.Parallel()
	repo := newHookFixture(t)
	previous := testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	include := filepath.Join(repo, ".git", "team.config")
	runCommand(t, repo, "git", "config", "--file", include, "core.hooksPath", previous)
	runCommand(t, repo, "git", "config", "--local", "--add", "include.path", "team.config")
	writeFileMode(t, filepath.Join(repo, ".githooks", "pre-commit"), "#!/bin/sh\n# team refresh\n", 0o755)

	runCommand(t, repo, "make", "hooks-install")
	selected := testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	if selected == previous || selected != testutil.GitOutput(t, repo, "config", "--local", "--get", "core.hooksPath") {
		t.Fatalf("updated hook is not selected: %q", selected)
	}
	assertHookFixtureContents(t, filepath.Join(selected, "pre-commit"), "#!/bin/sh\n# team refresh\n")
	if got := strings.TrimSpace(runCommand(t, repo, "git", "config", "--file", include, "--get", "core.hooksPath")); got != previous {
		t.Fatalf("included setting changed to %q", got)
	}
}

func TestHooksRefreshKeepsConfigWhenWorktreeSelectsPriorHook(t *testing.T) {
	t.Parallel()
	repo := newHookFixture(t)
	previous := testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	runCommand(t, repo, "git", "config", "--local", "extensions.worktreeConfig", "true")
	runCommand(t, repo, "git", "config", "--worktree", "core.hooksPath", previous)
	config := filepath.Join(repo, ".git", "config")
	before := readFile(t, config)
	writeFileMode(t, filepath.Join(repo, ".githooks", "pre-commit"), "#!/bin/sh\n# worktree refresh\n", 0o755)

	output, err := hookCommand(repo, "make", "hooks-install")
	if err == nil || !strings.Contains(output, "higher-priority core.hooksPath") {
		t.Fatalf("expected worktree selection conflict, got %v: %s", err, output)
	}
	assertHookFixtureContents(t, config, before)
}

func TestHookGenerationPublicationRaces(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX shell executables")
	}
	for _, name := range []string{
		"worktree-override", "stale-uninstall", "legacy-cleanup", "stale-refresh", "interrupted-refresh", "post-publication-error",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := newHookFixture(t)
			dir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			fixture := filepath.Join(dir, "testdata", "hook-generation-races.py")
			if output, err := hookCommand(repo, "python3", "-B", fixture, name); err != nil {
				t.Fatalf("generation publication race: %v\n%s", err, output)
			}
		})
	}
}

func TestHooksRefreshPreservesSharedTraversal(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX group permissions")
	}
	repo := newHookFixture(t)
	managed := testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	if err := os.Chmod(managed, 0o750); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(managed, "pre-commit")
	if err := os.Chmod(hook, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, filepath.Join(repo, ".githooks", "pre-commit"), readFile(t, hook)+"\n# shared update\n", 0o755)
	runCommand(t, repo, "make", "hooks-install")
	current := testutil.GitOutput(t, repo, "config", "--get", "core.hooksPath")
	assertHookPermissions(t, current, 0o710)
	assertHookPermissions(t, filepath.Join(current, "pre-commit"), 0o550)
}

func assertHookPermissions(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("permissions on %s = %o, want %o", path, got, want)
	}
}
