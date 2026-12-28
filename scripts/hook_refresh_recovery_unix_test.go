//go:build !windows

package scripts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestHooksRefreshInterruptBeforeConfigCommit(t *testing.T) {
	t.Parallel()
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	replacement := string(fixture.hookBefore) + "\n# Updated local revision\n"
	writeFileMode(t, filepath.Join(fixture.repoDir, ".githooks", "pre-commit"), replacement, 0o755)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	witness := filepath.Join(shim, "interrupted")
	writeFileMode(t, filepath.Join(shim, "git"), fmt.Sprintf(`#!/bin/sh
if [ "$1" = config ] && [ "$2" = --file ] && [ "$4" = --add ] && [ "$5" = core.hooksPath ]; then
  printf '%%s\n' "$6" >%s || exit 1
  kill -TERM "$PPID" || exit 1
fi
exec %s "$@"
`, shellQuote(witness), shellQuote(realGit)), 0o755)
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err == nil || !strings.Contains(string(output), "interrupted by signal") {
		t.Fatalf("expected cancellation while staging the configuration: %v\n%s", err, output)
	}
	staged := strings.TrimSpace(string(readPreflightFile(t, witness)))
	if _, err := os.Lstat(staged); !os.IsNotExist(err) {
		t.Fatalf("unpublished hook directory %q after cancellation: %v", staged, err)
	}
	assertPreflightFileEquals(t, fixture.managedHook, fixture.hookBefore)
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	runCommand(t, fixture.repoDir, "make", "hooks-install")
	selected := testutil.GitOutput(t, fixture.repoDir, "config", "--get", "core.hooksPath")
	assertHookFixtureContents(t, filepath.Join(selected, "pre-commit"), replacement)
}

func TestHooksInstallRejectsReplacementDuringRefresh(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"directory", "file"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			assertHookRefreshConflict(t, kind)
		})
	}
}

func assertHookRefreshConflict(t *testing.T, kind string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	writeFileMode(t, filepath.Join(fixture.repoDir, ".githooks", "pre-commit"), "#!/bin/sh\n# next revision\n", 0o755)
	observed := t.TempDir()
	want := "expected regular file"
	if kind == "file" {
		observed = filepath.Join(observed, "changed-entry")
		writeFile(t, observed, "independent revision")
		want = "installed hook changed"
	}

	// Supply the alternate filesystem observation at the final identity check.
	// The actual generation, config lock, and cleanup use the fixture repository.
	const check = `import importlib.util
import sys
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("refresh_hook", "scripts/refresh-hook-snapshot.py")
hook = importlib.util.module_from_spec(spec)
spec.loader.exec_module(hook)
selected, observed = sys.argv[1:]
verify = hook.verify_file
def verify_current(path, expected, description):
    if description == "installed hook":
        path = Path(observed)
    return verify(path, expected, description)
sys.argv[1:] = ["refresh", "--local", selected, "--effective", selected]
with patch.object(hook, "verify_file", verify_current):
    sys.exit(hook.main())
`
	managed := filepath.Dir(fixture.managedHook)
	output, err := hookCommand(fixture.repoDir, "python3", "-B", "-c", check, managed, observed)
	if err == nil || !strings.Contains(output, want) {
		t.Fatalf("refresh with changed %s: %v\n%s", kind, err, output)
	}
	assertPreflightFileEquals(t, fixture.managedHook, fixture.hookBefore)
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	entries, err := os.ReadDir(managed)
	if err != nil || len(entries) != 1 || entries[0].Name() != "pre-commit" {
		t.Fatalf("refresh left unexpected entries: %v, %v", entries, err)
	}
}

func TestHooksCleanupRejectsMalformedIdentity(t *testing.T) {
	t.Parallel()
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	token, err := hookCommand(fixture.repoDir, "python3", "-B", "scripts/refresh-hook-snapshot.py", "cleanup-legacy")
	if err != nil {
		t.Fatalf("read cleanup token: %v\n%s", err, token)
	}
	for _, identity := range []string{"1:", ":2", "1:2:3", "1:two", "1:2\n", "1:٢"} {
		output, err := hookCommand(fixture.repoDir, "python3", "-B", "scripts/refresh-hook-snapshot.py", "cleanup-legacy",
			"--expected", strings.TrimSpace(token), "--identity", identity)
		if err == nil || !strings.Contains(output, "invalid audited hook identity") {
			t.Errorf("cleanup with malformed identity %q: %v\n%s", identity, err, output)
		}
		assertPreflightFileEquals(t, fixture.managedHook, fixture.hookBefore)
		assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	}
}
