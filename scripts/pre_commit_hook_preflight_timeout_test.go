//go:build !windows

package scripts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestHooksPreflightTimesOutOnBlockingGitConfigWithoutMutation(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		setup func(*testing.T, string) []string
	}{
		{"common FIFO", prepareCommonConfigFIFO(false)},
		{"common config symlink to FIFO", prepareCommonConfigFIFO(true)},
		{"global included FIFO", prepareIncludedFIFO("GIT_CONFIG_GLOBAL")},
		{"system included FIFO", prepareIncludedFIFO("GIT_CONFIG_SYSTEM")},
	} {
		for _, target := range []string{"hooks-install", "hooks-uninstall"} {
			t.Run(test.name+"/"+target, func(t *testing.T) {
				t.Parallel()
				assertHooksPreflightTimeout(t, test.name, target, test.setup)
			})
		}
	}
}

func TestHooksUninstallTimesOutOnBlockingMutation(t *testing.T) {
	t.Parallel()
	assertHookMutationTimeout(t, "hooks-uninstall")
}

func TestHooksInstallTimesOutOnBlockingActivation(t *testing.T) {
	t.Parallel()
	assertHookMutationTimeout(t, "hooks-install")
}

func assertHookMutationTimeout(t *testing.T, target string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, target)
	runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", ".githooks")
	fixture.configBefore = readPreflightFile(t, fixture.configPath)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "git")
	marker := filepath.Join(t.TempDir(), "mutation-injected")
	observePreflightFault(t, marker, "blocking configuration mutation")
	mutationPattern := `"config --local core.hooksPath "*|"config --local --add core.hooksPath "*`
	if target == "hooks-uninstall" {
		mutationPattern = `"config --local --unset-all core.hooksPath "*`
	}
	writeFile(t, shimPath, fmt.Sprintf(`#!/bin/sh
marker=%s
case "$*" in
 %s)
  if [ ! -f "$marker" ]; then
   mv .git/config .git/config.before-mutation || exit "$?"
   mkfifo .git/config || exit "$?"
   printf '%%s\n' "$*" >"$marker" || exit "$?"
  fi ;;
esac
exec %s "$@"
`, shellQuote(marker), mutationPattern, shellQuote(realGit)))
	if err := os.Chmod(shimPath, 0o755); err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, target, "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+tmpDir)
	if err == nil || !strings.Contains(string(output), "Timed out while reading Git preflight configuration") {
		t.Fatalf("%s mutation timeout = %v\n%s", target, err, output)
	}
	assertCommonConfigFIFO(t, fixture.configPath, false)
	assertPreflightFileEquals(t, fixture.configPath+".before-mutation", fixture.configBefore)
	if target == "hooks-uninstall" {
		assertPreflightHookUnchanged(t, fixture, target)
	} else {
		assertPreflightFileEquals(t, fixture.managedHook, readPreflightFile(t, filepath.Join(fixture.repoDir, ".githooks", "pre-commit")))
	}
	assertNoPreflightTimeoutTemps(t, tmpDir)
}

func observePreflightFault(t *testing.T, marker, description string) {
	t.Helper()
	// A base operation can reach the test watchdog before the caller resumes.
	// Retain evidence that the intended fault was injected on that path too.
	t.Cleanup(func() {
		data, err := os.ReadFile(marker)
		if err != nil {
			t.Errorf("%s was not injected: %v", description, err)
			return
		}
		operation := strings.TrimSpace(string(data))
		if operation == "" {
			t.Errorf("%s has no recorded operation", description)
			return
		}
		t.Logf("preflight fault injected (%s): %s", description, operation)
	})
}

func TestHooksInstallPostWriteTimeoutRollsBackState(t *testing.T) {
	t.Parallel()
	for _, previousPath := range []string{"absent", "", ".githooks"} {
		t.Run("previous-path="+previousPath, func(t *testing.T) {
			t.Parallel()
			assertPostWriteTimeoutRollsBackState(t, previousPath)
		})
	}
}

func assertPostWriteTimeoutRollsBackState(t *testing.T, previousPath string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	if previousPath != "absent" {
		runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", previousPath)
		fixture.configBefore = readPreflightFile(t, fixture.configPath)
	}
	tmpDir := t.TempDir()
	env := postWriteBlockingGitEnv(t)
	env = append(env, "TMPDIR="+tmpDir)
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", env...)
	if err == nil || !strings.Contains(string(output), "Timed out while reading Git preflight configuration") {
		t.Fatalf("post-write config timeout = %v\n%s", err, output)
	}
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	if _, err := os.Stat(filepath.Dir(fixture.managedHook)); !os.IsNotExist(err) {
		t.Fatalf("installer left managed hook state after post-write timeout: %v", err)
	}
	assertNoPreflightTimeoutTemps(t, tmpDir)
}

func TestHooksInstallRejectsShadowedManagedEntries(t *testing.T) {
	for _, previousPath := range []string{"", ".githooks"} {
		t.Run("previous-path="+previousPath, func(t *testing.T) { assertShadowedManagedEntryRejected(t, previousPath) })
	}
}

func assertShadowedManagedEntryRejected(t *testing.T, previousPath string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	runCommand(t, fixture.repoDir, "git", "config", "--local", "--add", "core.hooksPath", filepath.Dir(fixture.managedHook))
	runCommand(t, fixture.repoDir, "git", "config", "--local", "--add", "core.hooksPath", previousPath)
	before := readPreflightFile(t, fixture.configPath)
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install")
	if err == nil || !strings.Contains(string(output), "Refusing shadowed managed core.hooksPath") {
		t.Fatalf("shadowed managed entry = %v\n%s", err, output)
	}
	assertPreflightFileEquals(t, fixture.configPath, before)
	if _, err := os.Stat(filepath.Dir(fixture.managedHook)); !os.IsNotExist(err) {
		t.Fatalf("installer mutated hook state before refusal: %v", err)
	}
}

func TestHooksInstallPreservedEntriesRemainIdempotentAndUninstallable(t *testing.T) {
	for _, previousPath := range []string{"", ".githooks"} {
		t.Run("previous-path="+previousPath, func(t *testing.T) { assertPreservedEntriesLifecycle(t, previousPath) })
	}
}

func assertPreservedEntriesLifecycle(t *testing.T, previousPath string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", previousPath)
	runCommand(t, fixture.repoDir, "make", "hooks-install")
	installedConfig := readPreflightFile(t, fixture.configPath)
	runCommand(t, fixture.repoDir, "make", "hooks-install")
	assertPreflightFileEquals(t, fixture.configPath, installedConfig)
	runCommand(t, fixture.repoDir, "make", "hooks-uninstall")
	if previousPath == "" {
		output, err := hookCommand(fixture.repoDir, "git", "config", "--local", "--null", "--get-all", "core.hooksPath")
		if err != nil || output != "\x00" {
			t.Fatalf("uninstall did not preserve the explicit empty hooksPath: %v, %q", err, output)
		}
		return
	}
	output, err := hookCommand(fixture.repoDir, "git", "config", "--local", "--get-all", "core.hooksPath")
	var exitErr *exec.ExitError
	if output != "" || !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("uninstall left local hook entries: %q error=%v", output, err)
	}
}

func TestHooksInstallBoundsRollbackWithBlockingConfig(t *testing.T) {
	t.Parallel()
	for _, previousPath := range []string{"", ".githooks"} {
		t.Run("previous-path="+previousPath, func(t *testing.T) {
			t.Parallel()
			fixture := newPreflightTimeoutFixture(t, "hooks-install")
			if previousPath != "" {
				runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", previousPath)
			}
			tmpDir := t.TempDir()
			env := append(postWriteBlockingGitEnv(t), "HOOK_TIMEOUT_FIFO_CONFIG=1", "TMPDIR="+tmpDir)
			output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", env...)
			if err == nil || !strings.Contains(string(output), "Unable to restore core.hooksPath; retaining managed hook") {
				t.Fatalf("blocked rollback = %v\n%s", err, output)
			}
			assertCommonConfigFIFO(t, fixture.configPath, false)
			assertNoPreflightTimeoutTemps(t, tmpDir)
			if err := os.Remove(fixture.configPath); err != nil {
				t.Fatalf("remove blocking config FIFO: %v", err)
			}
			if err := os.Rename(fixture.configPath+".before-timeout", fixture.configPath); err != nil {
				t.Fatalf("restore activated config after timeout: %v", err)
			}
			runCommand(t, fixture.repoDir, fixture.managedHook)
		})
	}
}

func TestHooksInstallRollbackFailureRetainsUsableHook(t *testing.T) {
	t.Parallel()
	for _, previousPath := range []string{"", ".githooks"} {
		t.Run("previous-path="+previousPath, func(t *testing.T) {
			t.Parallel()
			fixture := newPreflightTimeoutFixture(t, "hooks-install")
			if previousPath != "" {
				runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", previousPath)
			}
			env := append(postWriteBlockingGitEnv(t), "HOOK_TIMEOUT_LOCK_CONFIG=1")
			output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", env...)
			if err == nil || !strings.Contains(string(output), "Unable to restore core.hooksPath; retaining managed hook") {
				t.Fatalf("rollback failure = %v\n%s", err, output)
			}
			got := testutil.GitOutput(t, fixture.repoDir, "config", "--local", "--get", "core.hooksPath")
			if got != filepath.Dir(fixture.managedHook) {
				t.Fatalf("core.hooksPath = %q, want retained managed hook", got)
			}
			info, err := os.Stat(fixture.managedHook)
			if err != nil || info.Mode()&0o111 == 0 {
				t.Fatalf("retained hook is not executable: %v", err)
			}
			if err := os.Remove(fixture.configPath + ".lock"); err != nil {
				t.Fatalf("remove simulated config lock: %v", err)
			}
			runCommand(t, fixture.repoDir, fixture.managedHook)
		})
	}
}

func TestHooksInstallPostWriteInterruptRetainsUsableHook(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	shimDir := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := fmt.Sprintf(`#!/bin/sh
if [ "$1" = config ] && [ "$2" = --local ] && [ "$3" = --add ] && [ "$4" = core.hooksPath ]; then
	%s "$@" || exit "$?"
	: >.git/config.lock
	kill -TERM "$PPID"
	exit 0
fi
exec %s "$@"
`, shellQuote(realGit), shellQuote(realGit))
	shimPath := filepath.Join(shimDir, "git")
	writeFile(t, shimPath, shim)
	if err := os.Chmod(shimPath, 0o755); err != nil {
		t.Fatal(err)
	}
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err == nil {
		t.Fatalf("installer succeeded after activation interrupt: %s", output)
	}
	if got := testutil.GitOutput(t, fixture.repoDir, "config", "--local", "--get", "core.hooksPath"); got != filepath.Dir(fixture.managedHook) {
		t.Fatalf("hooksPath = %q, want activated managed directory", got)
	}
	if err := os.Remove(fixture.configPath + ".lock"); err != nil {
		t.Fatal(err)
	}
	runCommand(t, fixture.repoDir, fixture.managedHook)
}

func TestHooksInstallRollbackPreservesEmptyLocalPath(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", "")
	globalConfig := filepath.Join(t.TempDir(), "global-config")
	writeFile(t, globalConfig, "[core]\n\thooksPath = /global/hooks\n")
	if err := os.Symlink(t.TempDir(), filepath.Dir(fixture.managedHook)); err != nil {
		t.Fatal(err)
	}
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "GIT_CONFIG_GLOBAL="+globalConfig)
	if err == nil || !strings.Contains(string(output), "Unsafe managed hook directory") {
		t.Fatalf("unsafe directory failure = %v\n%s", err, output)
	}
	got, err := hookCommand(fixture.repoDir, "git", "config", "--local", "--get", "core.hooksPath")
	if err != nil || got != "\n" {
		t.Fatalf("empty local hooksPath was not restored: value=%q error=%v", got, err)
	}
}

func TestHooksInstallEarlyFailurePreservesConcurrentConfig(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", ".githooks")
	if err := os.Symlink(t.TempDir(), filepath.Dir(fixture.managedHook)); err != nil {
		t.Fatal(err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "git")
	writeFile(t, shimPath, fmt.Sprintf(`#!/bin/sh
if [ "$1" = config ] && [ "$2" = --local ] && [ "$3" = --get ] && [ "$4" = core.hooksPath ]; then
	%s "$@" || exit "$?"
	%s config --local core.hooksPath /concurrent/hooks
	exit 0
fi
exec %s "$@"
`, shellQuote(realGit), shellQuote(realGit), shellQuote(realGit)))
	assertHookInstallPreservesConcurrentConfig(t, fixture, shimPath, "Unsafe managed hook directory", "/concurrent/hooks")
}

func TestHooksInstallRollbackMutationPreservesConcurrentConfig(t *testing.T) {
	for _, previousPath := range []string{"absent", "", ".githooks"} {
		t.Run("previous-path="+previousPath, func(t *testing.T) { assertRollbackMutationPreservesConcurrentConfig(t, previousPath) })
	}
}

func assertRollbackMutationPreservesConcurrentConfig(t *testing.T, previousPath string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	if previousPath != "absent" {
		runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", previousPath)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "git")
	writeFile(t, shimPath, fmt.Sprintf(`#!/bin/sh
if [ "$1" = config ] && [ "$2" = --get ] && [ -f .git/lopper-hooks/pre-commit ]; then
 : >.git/rollback-ready
 printf '/activation-mismatch\n'
 exit 0
fi
if [ "$1" = config ] && [ "$2" = --local ] && [ "$3" != --get ] && [ -f .git/rollback-ready ]; then
 %s config --local --replace-all core.hooksPath /concurrent/hooks || exit "$?"
fi
exec %s "$@"
`, shellQuote(realGit), shellQuote(realGit)))
	assertHookInstallPreservesConcurrentConfig(t, fixture, shimPath, "Unable to activate", "/concurrent/hooks")
}

func TestHooksInstallPostActivationFailurePreservesConcurrentConfig(t *testing.T) {
	assertHookPostActivationConcurrentChange(t, "core.hooksPath /concurrent/hooks", "/concurrent/hooks")
}

func TestHooksInstallRollbackPreservesConcurrentUnset(t *testing.T) {
	assertHookPostActivationConcurrentChange(t, "--unset core.hooksPath", "")
}

func assertHookPostActivationConcurrentChange(t *testing.T, changeArgs, expectedPath string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "git")
	writeFile(t, shimPath, fmt.Sprintf(`#!/bin/sh
if [ "$1" = config ] && [ "$2" = --get ] && [ "$3" = core.hooksPath ] && [ -f .git/lopper-hooks/pre-commit ]; then
 %s config --local %s
fi
exec %s "$@"
`, shellQuote(realGit), changeArgs, shellQuote(realGit)))
	assertHookInstallPreservesConcurrentConfig(t, fixture, shimPath, "Unable to activate", expectedPath)
	if expectedPath == "" {
		if _, err := os.Stat(filepath.Dir(fixture.managedHook)); !os.IsNotExist(err) {
			t.Fatalf("installer left inactive owned hook state: %v", err)
		}
	}
}

func assertHookInstallPreservesConcurrentConfig(t *testing.T, fixture preflightTimeoutFixture, shimPath, failure, expectedPath string) {
	t.Helper()
	if err := os.Chmod(shimPath, 0o755); err != nil {
		t.Fatal(err)
	}
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "PATH="+filepath.Dir(shimPath)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err == nil || !strings.Contains(string(output), failure) {
		t.Fatalf("expected %s: error=%v\n%s", failure, err, output)
	}
	actual, err := hookCommand(fixture.repoDir, "git", "config", "--local", "--get", "core.hooksPath")
	if expectedPath == "" {
		var exitErr *exec.ExitError
		if actual != "" || !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			t.Fatalf("expected absent local hooksPath: %q, error=%v", actual, err)
		}
		return
	}
	if err != nil || strings.TrimSpace(actual) != expectedPath {
		t.Fatalf("concurrent hooksPath overwritten: %q, error=%v", actual, err)
	}
}

func TestHooksInstallWithoutHardLinks(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", withoutHardLinksEnv(t)...)
	if err != nil {
		t.Fatalf("install without hard links = %v\n%s", err, output)
	}
	if got := testutil.GitOutput(t, fixture.repoDir, "config", "--local", "--get", "core.hooksPath"); got != filepath.Dir(fixture.managedHook) {
		t.Fatalf("installed hooksPath = %q", got)
	}
	runCommand(t, fixture.repoDir, fixture.managedHook)
}

func withoutHardLinksEnv(t *testing.T) []string {
	t.Helper()
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "ln")
	writeFile(t, shimPath, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(shimPath, 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + shimDir + string(os.PathListSeparator) + os.Getenv("PATH")}
}

func TestHooksInstallFallbackActivationFailureRetainsHook(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	writeFile(t, fixture.configPath+".lock", "")
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", withoutHardLinksEnv(t)...)
	if err == nil {
		t.Fatalf("activation unexpectedly succeeded: %s", output)
	}
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	// A renamed copy has no retained inode proof: conservatively keep the usable
	// hook rather than risk deleting a concurrent publisher's file during rollback.
	runCommand(t, fixture.repoDir, fixture.managedHook)
}

func TestHooksInstallFallbackCollisionPreservesConcurrentHook(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	shimDir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "collision-injected")
	observePreflightFault(t, marker, "concurrent hook publication")
	// Assert state even when the base incorrectly reports successful publication.
	t.Cleanup(func() { assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore) })
	t.Cleanup(func() {
		assertPreflightFileEquals(t, fixture.managedHook, []byte("#!/bin/sh\n# concurrent hook\nexit 0\n"))
	})
	writeFileMode(t, filepath.Join(shimDir, "ln"), "#!/bin/sh\nexit 1\n", 0o755)
	writeFileMode(t, filepath.Join(shimDir, "mv"), fmt.Sprintf(`#!/bin/sh
marker=%s
destination=
for argument do destination=$argument; done
if [ "$destination" = %s ] && [ ! -f "$marker" ]; then
 printf '#!/bin/sh\n# concurrent hook\nexit 0\n' >"$destination/pre-commit" || exit "$?"
 chmod 755 "$destination/pre-commit" || exit "$?"
 printf '%%s\n' "mv $*" >"$marker" || exit "$?"
fi
exec /bin/mv "$@"
`, shellQuote(marker), shellQuote(filepath.Dir(fixture.managedHook))), 0o755)
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err == nil {
		t.Fatalf("publication collision = %v\n%s", err, output)
	}
}

func TestHooksInstallRejectsReplacementDuringRefresh(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"directory", "file"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			assertHookRefreshRejectsReplacement(t, kind)
		})
	}
}

func assertHookRefreshRejectsReplacement(t *testing.T, kind string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	shimDir := t.TempDir()
	savedHook := filepath.Join(fixture.repoDir, "saved-pre-commit")
	sentinel := fixture.managedHook
	mkdir := ""
	if kind == "directory" {
		sentinel = filepath.Join(sentinel, "unrelated")
		mkdir = "mkdir " + shellQuote(fixture.managedHook) + " || exit \"$?\""
	}
	writeFileMode(t, filepath.Join(shimDir, "cp"), fmt.Sprintf(`#!/bin/sh
/bin/cp "$@" || exit "$?"
if [ "$1" = .githooks/pre-commit ]; then
	/bin/mv %s %s || exit "$?"
	%s
	printf 'untouched' >%s || exit "$?"
	chmod 755 %s || exit "$?"
fi
`, shellQuote(fixture.managedHook), shellQuote(savedHook), mkdir, shellQuote(sentinel), shellQuote(sentinel)), 0o755)

	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	assertPreflightFileEquals(t, savedHook, fixture.hookBefore)
	assertPreflightFileEquals(t, sentinel, []byte("untouched"))
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	if kind == "directory" {
		entries, readErr := os.ReadDir(fixture.managedHook)
		if readErr != nil || len(entries) != 1 || entries[0].Name() != "unrelated" {
			t.Fatalf("refresh changed the replacement directory: %v, %v", entries, readErr)
		}
	}
	entries, readErr := os.ReadDir(filepath.Dir(fixture.managedHook))
	if readErr != nil || len(entries) != 1 || entries[0].Name() != "pre-commit" {
		t.Fatalf("refresh left staging entries: %v, %v", entries, readErr)
	}
	if err == nil || strings.Contains(string(output), "Installed full-CI pre-commit hook") {
		t.Fatalf("refresh reported installation after replacement: %v\n%s", err, output)
	}
}

func TestHooksCleanupPreservesSnapshotReplacedDuringInspection(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	shimDir := t.TempDir()
	savedHook := filepath.Join(fixture.repoDir, "saved-pre-commit")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	home, err := exec.Command("bash", "-c", "unset HOME; printf '%s' ~").Output()
	if err != nil {
		t.Fatalf("resolve account home: %v", err)
	}
	writeFileMode(t, filepath.Join(shimDir, "git"), fmt.Sprintf(`#!/bin/sh
if [ "$*" = "worktree list --porcelain -z" ]; then
	/bin/mv %s %s || exit "$?"
	printf 'untouched' >%s || exit "$?"
fi
GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 exec %s "$@"
`, shellQuote(fixture.managedHook), shellQuote(savedHook), shellQuote(fixture.managedHook), shellQuote(realGit)), 0o755)

	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-uninstall", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"), "HOME="+string(home), "XDG_CONFIG_HOME=")
	if err != nil {
		t.Fatalf("uninstall with a replaced snapshot: %v\n%s", err, output)
	}
	assertPreflightFileEquals(t, savedHook, fixture.hookBefore)
	assertPreflightFileEquals(t, fixture.managedHook, []byte("untouched"))
}

func TestHooksCleanupAllocationFailureRemovesEarlierTemps(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	shimDir := t.TempDir()
	tmpDir := t.TempDir()
	countPath := filepath.Join(shimDir, "allocations")
	realMktemp, err := exec.LookPath("mktemp")
	if err != nil {
		t.Fatal(err)
	}
	home, err := exec.Command("bash", "-c", "unset HOME; printf '%s' ~").Output()
	if err != nil {
		t.Fatalf("resolve account home: %v", err)
	}
	writeFileMode(t, filepath.Join(shimDir, "mktemp"), fmt.Sprintf(`#!/bin/sh
if [ "$#" -eq 0 ]; then
	count=0
	if [ -f %s ]; then read -r count <%s; fi
	count=$((count + 1))
	printf '%%s\n' "$count" >%s || exit "$?"
	[ "$count" -lt 4 ] || exit 1
	set -- "$TMPDIR/temp.XXXXXXXXXX"
fi
exec %s "$@"
`, shellQuote(countPath), shellQuote(countPath), shellQuote(countPath), shellQuote(realMktemp)), 0o755)

	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-uninstall", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+tmpDir, "HOME="+string(home), "XDG_CONFIG_HOME=")
	if err != nil {
		t.Fatalf("uninstall with incomplete snapshot inspection: %v\n%s", err, output)
	}
	assertPreflightFileEquals(t, countPath, []byte("4\n"))
	assertPreflightFileEquals(t, fixture.managedHook, fixture.hookBefore)
	entries, err := os.ReadDir(tmpDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("snapshot inventory allocation left temporary files: %v, %v", entries, err)
	}
	if testutil.GitOutput(t, fixture.repoDir, "config", "--local", "--get", "maintenance.autoDetach") != "false" {
		t.Fatal("uninstall changed unrelated local configuration")
	}
	result := exec.Command("git", "-C", fixture.repoDir, "config", "--local", "--get", "core.hooksPath")
	result.Env = withoutGitEnv()
	if output, err := result.CombinedOutput(); err == nil || len(output) != 0 {
		t.Fatalf("uninstall did not remove the owned hooksPath: %q (%v)", output, err)
	}
}

func TestHooksTempAllocationCleansAfterGroupInterrupt(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, target, fixtureTarget string
	}{
		{"install-output", "hooks-install", "hooks-install"},
		{"install-config", "hooks-install", "hooks-install"},
		{"install-stage", "hooks-install", "hooks-install"},
		{"refresh-stage", "hooks-install", "hooks-uninstall"},
		{"uninstall-inventory", "hooks-uninstall", "hooks-uninstall"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assertHookAllocationInterrupt(t, test.name, test.target, test.fixtureTarget)
		})
	}
}

func assertHookAllocationInterrupt(t *testing.T, site, target, fixtureTarget string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, fixtureTarget)
	shimDir, tmpDir := t.TempDir(), t.TempDir()
	witness := filepath.Join(shimDir, "allocated")
	countPath := filepath.Join(shimDir, "config-allocations")
	realMktemp, err := exec.LookPath("mktemp")
	if err != nil {
		t.Fatal(err)
	}
	home, err := exec.Command("bash", "-c", "unset HOME; printf '%s' ~").Output()
	if err != nil {
		t.Fatalf("resolve account home: %v", err)
	}
	writeFileMode(t, filepath.Join(shimDir, "mktemp"), fmt.Sprintf(`#!/bin/sh
site=$HOOK_INTERRUPT_SITE:$#:$*
if [ "$#" -eq 0 ]; then
	count=0
	if [ -f "$HOOK_COUNT" ]; then read -r count <"$HOOK_COUNT"; fi
	count=$((count + 1))
	printf '%%s\n' "$count" >"$HOOK_COUNT" || exit "$?"
	site=$site:$count
	set -- "$TMPDIR/temp.XXXXXXXXXX"
fi
case "$site" in
	install-output:1:"$TMPDIR"/lopper-hooks-preflight.*|install-config:0::1|uninstall-inventory:0::3|*-stage:*:"-d "*/lopper-hooks/pre-commit.*|*-stage:1:*/lopper-hooks/pre-commit.*)
		path=$(%s "$@") || exit "$?"
		printf '%%s\n' "$path" >"$HOOK_WITNESS" || exit "$?"
		kill -TERM 0
		printf '%%s\n' "$path"
		exit 0
		;;
esac
exec %s "$@"
`, shellQuote(realMktemp), shellQuote(realMktemp)), 0o755)

	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, target, "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+tmpDir, "HOME="+string(home), "XDG_CONFIG_HOME=", "HOOK_COUNT="+countPath, "HOOK_WITNESS="+witness, "HOOK_INTERRUPT_SITE="+site)
	if err == nil {
		t.Fatalf("%s succeeded after group interruption: %s", target, output)
	}
	temp := strings.TrimSuffix(string(readPreflightFile(t, witness)), "\n")
	if _, err := os.Lstat(temp); !os.IsNotExist(err) {
		t.Fatalf("%s left the interrupted allocation at %q: %v\n%s", target, temp, err, output)
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("%s left temporary files: %v, %v\n%s", target, entries, err, output)
	}
	assertPreflightHookUnchanged(t, fixture, fixtureTarget)
	if target == "hooks-install" {
		assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	}
}

func TestHooksUninstallFailedConfigWritePreservesManagedPaths(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	runCommand(t, fixture.repoDir, "git", "config", "--local", "--add", "core.hooksPath", "/unrelated/hooks")
	runCommand(t, fixture.repoDir, "git", "config", "--local", "--add", "core.hooksPath", ".githooks")
	runCommand(t, fixture.repoDir, "git", "config", "--local", "--add", "core.hooksPath", filepath.Dir(fixture.managedHook))
	configBefore := readPreflightFile(t, fixture.configPath)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	writeFileMode(t, filepath.Join(shimDir, "git"), fmt.Sprintf(`#!/bin/sh
if [ "$1" = config ] && [ "$2" = --local ]; then
	case "$*" in
		*--unset-all*core.hooksPath*.githooks*)
			echo 'injected Git config write failure' >&2
			exit 4
			;;
	esac
fi
exec %s "$@"
`, shellQuote(realGit)), 0o755)
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-uninstall", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err == nil || !strings.Contains(string(output), "injected Git config write failure") {
		t.Fatalf("expected the Git config write to fail: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "Removed managed core.hooksPath") {
		t.Fatalf("uninstall reported removal despite a failed config write: %s", output)
	}
	assertPreflightFileEquals(t, fixture.configPath, configBefore)
	assertPreflightFileEquals(t, fixture.managedHook, fixture.hookBefore)
}

func TestHooksInstallFailedCopyPreservesConcurrentHook(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "cp")
	writeFile(t, shimPath, fmt.Sprintf(`#!/bin/sh
if [ "$1" = .githooks/pre-commit ]; then
	PATH=%s make hooks-install || exit "$?"
	exit 1
fi
exec /bin/cp "$@"
`, shellQuote(os.Getenv("PATH"))))
	if err := os.Chmod(shimPath, 0o755); err != nil {
		t.Fatal(err)
	}
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err == nil || !strings.Contains(string(output), "Installed full-CI pre-commit hook") {
		t.Fatalf("overlapping installation = %v\n%s", err, output)
	}
	if got := testutil.GitOutput(t, fixture.repoDir, "config", "--local", "--get", "core.hooksPath"); got != filepath.Dir(fixture.managedHook) {
		t.Fatalf("successful concurrent installer hooksPath = %q", got)
	}
	runCommand(t, fixture.repoDir, fixture.managedHook)
}

func TestHooksInstallInterruptAfterLinkCleansOwnedHook(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "ln")
	writeFile(t, shimPath, "#!/bin/sh\n/bin/ln \"$@\" || exit \"$?\"\nkill -TERM \"$PPID\"\n")
	if err := os.Chmod(shimPath, 0o755); err != nil {
		t.Fatal(err)
	}
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install", "PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err == nil {
		t.Fatalf("installer succeeded after link interruption: %s", output)
	}
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	if _, err := os.Stat(filepath.Dir(fixture.managedHook)); !os.IsNotExist(err) {
		t.Fatalf("installer left owned hook state after interruption: %v", err)
	}
}

func TestHooksInstallActivationFailureRemovesNewManagedHook(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	if err := os.WriteFile(fixture.configPath+".lock", nil, 0o600); err != nil {
		t.Fatalf("create simulated config lock: %v", err)
	}
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-install")
	if err == nil || strings.Contains(string(output), "retaining managed hook") {
		t.Fatalf("activation failure = %v\n%s", err, output)
	}
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	if _, err := os.Stat(filepath.Dir(fixture.managedHook)); !os.IsNotExist(err) {
		t.Fatalf("installer left managed hook state after activation failed: %v", err)
	}
}

func TestHooksInstallInterruptCleansPreflightAndRollsBackState(t *testing.T) {
	fixture := newPreflightTimeoutFixture(t, "hooks-install")
	tmpDir := t.TempDir()
	env := postWriteBlockingGitEnv(t)
	env = append(env, "TMPDIR="+tmpDir)
	command := exec.Command("make", "hooks-install")
	command.Dir = fixture.repoDir
	command.Env = append(withoutGitEnv(), env...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		t.Fatalf("start hooks-install: %v", err)
	}
	commandDone := make(chan error, 1)
	go func() { commandDone <- command.Wait() }()

	deadline := time.Now().Add(5 * time.Second)
	configWasUpdated := false
	for time.Now().Before(deadline) {
		config, err := os.ReadFile(fixture.configPath)
		if err == nil && strings.Contains(string(config), filepath.Dir(fixture.managedHook)) {
			configWasUpdated = true
			break
		}
		select {
		case err := <-commandDone:
			t.Fatalf("hooks-install exited before post-write read blocked: %v\n%s", err, output.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !configWasUpdated {
		killPreflightTestProcessGroup(t, command.Process.Pid, syscall.SIGKILL)
		<-commandDone
		t.Fatalf("hooks-install did not update config before blocking\n%s", output.String())
	}
	killPreflightTestProcessGroup(t, command.Process.Pid, syscall.SIGTERM)
	select {
	case err := <-commandDone:
		if err == nil {
			t.Fatal("hooks-install succeeded after interruption during post-write config read")
		}
	// The signal cleanup path may perform a second guarded preflight read. Its
	// watchdog is 10 seconds, so allow that bound plus time for rollback and
	// assert cleanup only after the guard has had a chance to terminate it.
	case <-time.After(15 * time.Second):
		killPreflightTestProcessGroup(t, command.Process.Pid, syscall.SIGKILL)
		<-commandDone
		t.Fatalf("hooks-install did not exit after interruption\n%s", output.String())
	}
	waitForPreflightInstallRollback(t, fixture, tmpDir, output.String())
}

func TestPreflightBlockedReaderObservesWatchdogExpiry(t *testing.T) {
	data, err := os.ReadFile("hook-config-preflight.sh")
	if err != nil {
		t.Fatal(err)
	}
	const waitLoop = `while [ ! -f "$state_dir/result" ] && [ -z "$interrupted" ] && [ -z "$startup_failed" ] && [ ! -f "$state_dir/expired" ]; do`
	if !strings.Contains(string(data), waitLoop) {
		t.Fatal("blocked preflight reader must leave its wait when the watchdog writes expired")
	}
}

func TestHooksInstallInterruptAttemptsBlockedRollbackOnce(t *testing.T) {
	t.Parallel()
	for _, previousPath := range []string{"", ".githooks"} {
		t.Run("previous-path="+previousPath, func(t *testing.T) {
			t.Parallel()
			fixture := newPreflightTimeoutFixture(t, "hooks-install")
			if previousPath != "" {
				runCommand(t, fixture.repoDir, "git", "config", "--local", "core.hooksPath", previousPath)
			}
			startupDelay := ""
			if previousPath == ".githooks" {
				// This guarded Git operation may take ten seconds. A delay of
				// six seconds must not exhaust the fixture's startup allowance.
				startupDelay = "6"
			}
			assertInterruptedRollbackOnce(t, fixture, startupDelay)
		})
	}
}

// Setup has five guarded Git calls before the fixture can enter its sixth
// guarded call. Each call uses a ten-second production watchdog.
const rollbackFixtureStartupBudget = 6*10*time.Second + 5*time.Second
const rollbackFixtureRecoveryBudget = 30 * time.Second

func assertInterruptedRollbackOnce(t *testing.T, fixture preflightTimeoutFixture, startupDelay string) {
	t.Helper()
	tmpDir := t.TempDir()
	attempts := filepath.Join(t.TempDir(), "rollback-attempts")
	env, readFIFO := preparePostWriteBlockingGit(t)
	env = append(env, "HOOK_TIMEOUT_FIFO_CONFIG=1", "HOOK_ROLLBACK_ATTEMPTS="+attempts, "TMPDIR="+tmpDir, "HOOK_TIMEOUT_FIRST_GIT_DELAY="+startupDelay)
	// Run the exact recipe directly so signals target the installer shell, not make.
	recipe := exec.Command("make", "--no-print-directory", "-n", "hooks-install")
	recipe.Dir = fixture.repoDir
	recipe.Env = withoutGitEnv()
	script, err := recipe.Output()
	if err != nil {
		t.Fatalf("read hooks-install recipe: %v", err)
	}
	command := exec.Command("sh", "-c", string(script))
	command.Dir = fixture.repoDir
	command.Env = append(withoutGitEnv(), env...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	installer := startRollbackFixture(t, command)
	startupStart := time.Now()
	startupWriter := installer.waitForFIFOReader(t, readFIFO, startupStart.Add(rollbackFixtureStartupBudget), "post-write config read")
	defer closeRollbackFixtureFIFO(t, startupWriter)
	assertCommonConfigFIFO(t, fixture.configPath, false)
	t.Logf("post-write config reader ready after %s", time.Since(startupStart).Round(time.Millisecond))
	rollbackDeadline := time.Now().Add(rollbackFixtureRecoveryBudget)
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("interrupt installer: %v", err)
	}
	rollbackWriter := installer.waitForFIFOReader(t, fixture.configPath, rollbackDeadline, "blocked rollback Git read")
	defer closeRollbackFixtureFIFO(t, rollbackWriter)
	for _, signal := range []os.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		if err := command.Process.Signal(signal); err != nil {
			t.Fatalf("signal during rollback: %v", err)
		}
	}
	select {
	case <-installer.done:
		var exitError *exec.ExitError
		if !errors.As(installer.err, &exitError) || exitError.ExitCode() != 143 {
			t.Fatalf("interrupted installer = %v, want status 143", installer.err)
		}
	case <-time.After(time.Until(rollbackDeadline)):
		t.Fatal("interrupted installer exceeded bounded rollback")
	}
	if got := string(readPreflightFile(t, attempts)); got != "attempt\n" {
		t.Fatalf("rollback attempts = %q, want one attempt", got)
	}
	assertNoPreflightTimeoutTemps(t, tmpDir)
	assertCommonConfigFIFO(t, fixture.configPath, false)
	if err := os.Remove(fixture.configPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(fixture.configPath+".before-timeout", fixture.configPath); err != nil {
		t.Fatal(err)
	}
	runCommand(t, fixture.repoDir, fixture.managedHook)
}

type rollbackFixtureProcess struct {
	command *exec.Cmd
	done    chan struct{}
	err     error
	output  bytes.Buffer
}

func startRollbackFixture(t *testing.T, command *exec.Cmd) *rollbackFixtureProcess {
	t.Helper()
	process := &rollbackFixtureProcess{command: command, done: make(chan struct{})}
	command.Stdout, command.Stderr = &process.output, &process.output
	if err := command.Start(); err != nil {
		t.Fatalf("start installer shell: %v", err)
	}
	go func() {
		process.err = command.Wait()
		close(process.done)
	}()
	t.Cleanup(func() { process.cleanup(t) })
	return process
}

func (p *rollbackFixtureProcess) cleanup(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
	default:
		// Let the installer reap its guarded Git reader before escalating.
		if err := p.command.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("signal installer during fixture cleanup: %v", err)
		}
		select {
		case <-p.done:
		case <-time.After(rollbackFixtureRecoveryBudget):
			killPreflightTestProcessGroup(t, p.command.Process.Pid, syscall.SIGKILL)
			select {
			case <-p.done:
			case <-time.After(3 * time.Second):
				t.Error("installer did not close its output after process-group cleanup")
				return
			}
		}
	}
	if t.Failed() {
		t.Logf("installer exited with %v\n%s", p.err, p.output.String())
	}
}

func (p *rollbackFixtureProcess) waitForFIFOReader(t *testing.T, path string, deadline time.Time, phase string) *os.File {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	bound := time.NewTimer(time.Until(deadline))
	defer bound.Stop()
	for {
		select {
		case <-p.done:
			t.Fatalf("installer exited before %s: %v", phase, p.err)
		case <-bound.C:
			t.Fatalf("installer did not reach %s within the fixture budget", phase)
		case <-tick.C:
			// A writer can open a FIFO without blocking only after the
			// intended reader opens it. Holding the writer open without
			// sending data keeps that reader blocked until interrupted.
			writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
			if errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.EINTR) {
				continue
			}
			if err != nil {
				t.Fatalf("open FIFO for %s: %v", phase, err)
			}
			info, err := writer.Stat()
			if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				closeRollbackFixtureFIFO(t, writer)
				t.Fatalf("expected an open FIFO for %s: %v", phase, err)
			}
			return writer
		}
	}
}

func closeRollbackFixtureFIFO(t *testing.T, fifo *os.File) {
	t.Helper()
	if err := fifo.Close(); err != nil {
		t.Errorf("close fixture FIFO %s: %v", fifo.Name(), err)
	}
}

func waitForHookRollbackAttempt(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("installer did not start rollback after interruption")
}

func killPreflightTestProcessGroup(t *testing.T, pid int, signal syscall.Signal) {
	t.Helper()
	if err := syscall.Kill(-pid, signal); err != nil && !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("send %s to process group %d: %v", signal, pid, err)
	}
}

func postWriteBlockingGitEnv(t *testing.T) []string {
	t.Helper()
	env, _ := preparePostWriteBlockingGit(t)
	return env
}

func preparePostWriteBlockingGit(t *testing.T) ([]string, string) {
	t.Helper()
	shimDir := t.TempDir()
	fifo := filepath.Join(t.TempDir(), "post-write.fifo")
	counter := filepath.Join(t.TempDir(), "effective-reads")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("create blocking config FIFO: %v", err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("find git: %v", err)
	}
	shim := fmt.Sprintf(`#!/bin/sh
if [ "$1" = rev-parse ] && [ -n "${HOOK_TIMEOUT_FIRST_GIT_DELAY-}" ]; then
	sleep "$HOOK_TIMEOUT_FIRST_GIT_DELAY"
fi
if [ "$1" = config ] && [ "$2" = --local ] && [ -p .git/config ] && [ -n "${HOOK_ROLLBACK_ATTEMPTS-}" ]; then
	printf 'attempt\n' >>"$HOOK_ROLLBACK_ATTEMPTS"
fi
if [ "$1" = config ] && [ "$2" = --get ] && [ "$3" = core.hooksPath ]; then
	count=0
	[ ! -f "$HOOK_TIMEOUT_COUNTER" ] || count=$(cat "$HOOK_TIMEOUT_COUNTER")
	count=$((count + 1))
	echo "$count" >"$HOOK_TIMEOUT_COUNTER"
	if [ "$count" -eq 2 ]; then
		if [ "${HOOK_TIMEOUT_LOCK_CONFIG-}" = 1 ]; then : >.git/config.lock; fi
		if [ "${HOOK_TIMEOUT_FIFO_CONFIG-}" = 1 ]; then
			mv .git/config .git/config.before-timeout
			mkfifo .git/config
		fi
		exec cat "$HOOK_TIMEOUT_FIFO"
	fi
fi
exec %s "$@"
`, shellQuote(realGit))
	writeFile(t, filepath.Join(shimDir, "git"), shim)
	if err := os.Chmod(filepath.Join(shimDir, "git"), 0o755); err != nil {
		t.Fatalf("make git shim executable: %v", err)
	}
	return []string{
		"PATH=" + shimDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOOK_TIMEOUT_COUNTER=" + counter,
		"HOOK_TIMEOUT_FIFO=" + fifo,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
	}, fifo
}

func waitForPreflightInstallRollback(t *testing.T, fixture preflightTimeoutFixture, tmpDir, output string) {
	t.Helper()
	// The cleanup trap can start a fresh preflight reader, whose watchdog is
	// bounded at 10 seconds. Wait for that bound before classifying its temp
	// directory as leaked; the caller still fails if rollback is not complete.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		config, err := os.ReadFile(fixture.configPath)
		_, stateErr := os.Stat(filepath.Dir(fixture.managedHook))
		temps, globErr := filepath.Glob(filepath.Join(tmpDir, "lopper-hooks-*"))
		if err == nil && string(config) == string(fixture.configBefore) && os.IsNotExist(stateErr) && globErr == nil && len(temps) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
	if _, err := os.Stat(filepath.Dir(fixture.managedHook)); !os.IsNotExist(err) {
		t.Fatalf("installer left managed hook state after interruption: %v", err)
	}
	if temps, err := filepath.Glob(filepath.Join(tmpDir, "lopper-hooks-*")); err != nil || len(temps) != 0 {
		var contents []string
		for _, temp := range temps {
			walkErr := filepath.WalkDir(temp, func(path string, entry os.DirEntry, walkErr error) error {
				if walkErr != nil {
					contents = append(contents, fmt.Sprintf("%s: %v", path, walkErr))
					return nil
				}
				contents = append(contents, path)
				return nil
			})
			if walkErr != nil {
				contents = append(contents, fmt.Sprintf("%s: %v", temp, walkErr))
			}
		}
		t.Fatalf("preflight cleanup did not finish; temps=%#v err=%v contents=%#v output=%s", temps, err, contents, output)
	}
}

type preflightTimeoutFixture struct {
	repoDir, configPath, managedHook string
	configBefore, hookBefore         []byte
	hookMode                         os.FileMode
}

func assertHooksPreflightTimeout(t *testing.T, name, target string, setup func(*testing.T, string) []string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, target)
	tmpDir := t.TempDir()
	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, target, append([]string{"TMPDIR=" + tmpDir}, setup(t, fixture.repoDir)...)...)
	if err == nil || !strings.Contains(string(output), "Timed out while reading Git preflight configuration") {
		t.Fatalf("%s with %s = %v\n%s", target, name, err, output)
	}
	assertPreflightConfigUnchanged(t, fixture, name)
	assertNoPreflightTimeoutTemps(t, tmpDir)
	assertPreflightHookUnchanged(t, fixture, target)
}

func newPreflightTimeoutFixture(t *testing.T, target string) preflightTimeoutFixture {
	t.Helper()
	repoDir := newHookFixture(t)
	commonDir := testutil.GitOutput(t, repoDir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	managedDir := filepath.Join(commonDir, "lopper-hooks")
	if target == "hooks-install" {
		if err := os.RemoveAll(managedDir); err != nil {
			t.Fatalf("remove installed hook fixture: %v", err)
		}
		runCommand(t, repoDir, "git", "config", "--local", "--unset", "core.hooksPath")
	}
	fixture := preflightTimeoutFixture{repoDir: repoDir, configPath: filepath.Join(commonDir, "config"), managedHook: filepath.Join(managedDir, "pre-commit")}
	fixture.configBefore = readPreflightFile(t, fixture.configPath)
	if target == "hooks-uninstall" {
		fixture.hookBefore = readPreflightFile(t, fixture.managedHook)
		info, err := os.Stat(fixture.managedHook)
		if err != nil {
			t.Fatalf("stat managed hook before preflight timeout: %v", err)
		}
		fixture.hookMode = info.Mode()
	}
	return fixture
}

func assertPreflightConfigUnchanged(t *testing.T, fixture preflightTimeoutFixture, name string) {
	t.Helper()
	if name == "common FIFO" || name == "common config symlink to FIFO" {
		assertCommonConfigFIFO(t, fixture.configPath, name == "common config symlink to FIFO")
		return
	}
	assertPreflightFileEquals(t, fixture.configPath, fixture.configBefore)
}

func assertPreflightHookUnchanged(t *testing.T, fixture preflightTimeoutFixture, target string) {
	t.Helper()
	if target == "hooks-install" {
		if _, err := os.Stat(filepath.Dir(fixture.managedHook)); !os.IsNotExist(err) {
			t.Fatalf("installer mutated managed hook state before preflight timeout: %v", err)
		}
		return
	}
	assertPreflightFileEquals(t, fixture.managedHook, fixture.hookBefore)
	info, err := os.Stat(fixture.managedHook)
	if err != nil || info.Mode() != fixture.hookMode {
		t.Fatalf("managed hook mode after preflight timeout = %v err=%v, want %v", info.Mode(), err, fixture.hookMode)
	}
}

func assertCommonConfigFIFO(t *testing.T, configPath string, symlink bool) {
	t.Helper()
	path := configPath
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat common config: %v", err)
	}
	if symlink {
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("common config is no longer a symlink")
		}
		path, err = os.Readlink(path)
		if err != nil {
			t.Fatalf("read common config symlink: %v", err)
		}
		info, err = os.Stat(path)
		if err != nil {
			t.Fatalf("stat common config FIFO target: %v", err)
		}
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("common config FIFO was modified: mode=%v", info.Mode())
	}
}

func prepareCommonConfigFIFO(symlink bool) func(*testing.T, string) []string {
	return func(t *testing.T, repoDir string) []string {
		t.Helper()
		config := filepath.Join(testutil.GitOutput(t, repoDir, "rev-parse", "--path-format=absolute", "--git-common-dir"), "config")
		if err := os.Remove(config); err != nil {
			t.Fatalf("remove common config: %v", err)
		}
		fifo := config + ".fifo"
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatalf("create common config FIFO: %v", err)
		}
		if symlink {
			if err := os.Symlink(fifo, config); err != nil {
				t.Fatalf("link common config FIFO: %v", err)
			}
		} else if err := os.Rename(fifo, config); err != nil {
			t.Fatalf("place common config FIFO: %v", err)
		}
		return nil
	}
}

func prepareIncludedFIFO(scope string) func(*testing.T, string) []string {
	return func(t *testing.T, _ string) []string {
		t.Helper()
		fifo := filepath.Join(t.TempDir(), "included.fifo")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatalf("create included FIFO: %v", err)
		}
		config := filepath.Join(t.TempDir(), "gitconfig")
		writeFile(t, config, fmt.Sprintf("[include]\n\tpath = %s\n", fifo))
		if scope == "GIT_CONFIG_GLOBAL" {
			return []string{"GIT_CONFIG_GLOBAL=" + config, "GIT_CONFIG_NOSYSTEM=1"}
		}
		return []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=0", "GIT_CONFIG_SYSTEM=" + config}
	}
}

func runMakeWithPreflightTimeout(t *testing.T, repoDir, target string, env ...string) ([]byte, error) {
	t.Helper()
	// A blocked post-write read and its rollback each consume one watchdog window.
	// Leave a separate scheduling allowance for parallel test and CI contention.
	const watchdogInterval = 10 * time.Second
	const schedulingMargin = 40 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 2*watchdogInterval+schedulingMargin)
	defer cancel()
	command := exec.CommandContext(ctx, "make", target)
	command.Dir = repoDir
	command.Env = append(withoutGitEnv(), env...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("%s preflight timeout test exceeded deadline: %v\n%s", target, err, output)
	}
	return output, err
}

func readPreflightFile(t *testing.T, path string) []byte {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return contents
}

func assertPreflightFileEquals(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(want) {
		t.Fatalf("%s contents = %q err=%v, want %q", path, got, err, want)
	}
}

func assertNoPreflightTimeoutTemps(t *testing.T, tmpDir string) {
	t.Helper()
	temps, err := filepath.Glob(filepath.Join(tmpDir, "lopper-hooks-*"))
	if err != nil || len(temps) != 0 {
		var contents []string
		for _, temp := range temps {
			walkErr := filepath.WalkDir(temp, func(path string, entry os.DirEntry, walkErr error) error {
				if walkErr != nil {
					contents = append(contents, fmt.Sprintf("%s: %v", path, walkErr))
					return nil
				}
				contents = append(contents, path)
				return nil
			})
			if walkErr != nil {
				contents = append(contents, fmt.Sprintf("%s: %v", temp, walkErr))
			}
		}
		t.Fatalf("preflight temps = %#v err=%v contents=%#v", temps, err, contents)
	}
}
