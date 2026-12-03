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
	previous := selected()
	previousHook := filepath.Join(previous, "pre-commit")
	original := readFile(t, previousHook)
	revised := original + "\n# updated installation\n"
	writeFileMode(t, filepath.Join(repo, ".githooks", "pre-commit"), revised, 0o755)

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
