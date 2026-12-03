package scripts

import (
	"path/filepath"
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
