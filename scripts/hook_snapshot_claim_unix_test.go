//go:build !windows

package scripts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHooksCleanupClaimsSnapshotBeforeRemoval(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"replacement", "occupied", "unavailable-link", "directory", "interrupted", "in-place", "hash-unavailable"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			assertHookCleanupClaim(t, mode)
		})
	}
}

func assertHookCleanupClaim(t *testing.T, mode string) {
	t.Helper()
	fixture := newPreflightTimeoutFixture(t, "hooks-uninstall")
	before, err := os.Stat(fixture.managedHook)
	if err != nil {
		t.Fatal(err)
	}
	shims := t.TempDir()
	saved := filepath.Join(t.TempDir(), "saved-pre-commit")
	marker := filepath.Join(shims, "fault")
	observePreflightFault(t, marker, "snapshot claim")
	tmp := t.TempDir()
	home, err := exec.Command("bash", "-c", "unset HOME; printf '%s' ~").Output()
	if err != nil {
		t.Fatalf("resolve account home: %v", err)
	}
	writeSnapshotClaimShims(t, shims, fixture.managedHook, saved, marker, mode)

	output, err := runMakeWithPreflightTimeout(t, fixture.repoDir, "hooks-uninstall",
		"PATH="+shims+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+string(home), "XDG_CONFIG_HOME=", "TMPDIR="+tmp)
	if (mode == "interrupted") != (err != nil) {
		t.Fatalf("uninstall after snapshot claim = %v\n%s", err, output)
	}
	assertNoPreflightTimeoutTemps(t, tmp)
	if mode != "interrupted" && mode != "in-place" && mode != "hash-unavailable" {
		assertPreflightFileEquals(t, saved, fixture.hookBefore)
	}
	claims, err := filepath.Glob(filepath.Join(filepath.Dir(fixture.managedHook), "pre-commit.cleanup.*", "pre-commit"))
	if err != nil {
		t.Fatal(err)
	}
	switch mode {
	case "interrupted", "hash-unavailable":
		assertPreflightFileEquals(t, fixture.managedHook, fixture.hookBefore)
	case "replacement", "in-place":
		assertPreflightFileEquals(t, fixture.managedHook, []byte("replacement\n"))
		if mode == "in-place" {
			after, err := os.Stat(fixture.managedHook)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("in-place edit was not preserved at its original identity: %v", err)
			}
		}
	case "occupied", "unavailable-link", "directory":
		if len(claims) != 1 || !strings.Contains(string(output), claims[0]) {
			t.Fatalf("missing reported recovery path: %v\n%s", claims, output)
		}
		if mode == "directory" {
			assertPreflightFileEquals(t, filepath.Join(claims[0], "entry"), []byte("replacement\n"))
		} else {
			assertPreflightFileEquals(t, claims[0], []byte("replacement\n"))
		}
		if mode == "occupied" {
			assertPreflightFileEquals(t, fixture.managedHook, []byte("later writer\n"))
		} else if _, err := os.Lstat(fixture.managedHook); !os.IsNotExist(err) {
			t.Fatalf("uninstall unexpectedly recreated hook: %v", err)
		}
		return
	}
	if len(claims) != 0 {
		t.Fatalf("uninstall left recovered hook entries: %v", claims)
	}
}

func writeSnapshotClaimShims(t *testing.T, shims, managedHook, saved, marker, mode string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, filepath.Join(shims, "git"), "#!/bin/sh\nGIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 exec "+shellQuote(git)+" \"$@\"\n", 0o755)
	if mode != "interrupted" && mode != "in-place" && mode != "hash-unavailable" {
		writeSnapshotClaimStatShim(t, shims, managedHook, saved, marker, mode)
	}
	if mode == "occupied" || mode == "interrupted" || mode == "in-place" {
		writeSnapshotClaimMoveShim(t, shims, managedHook, marker, mode)
	}
	if mode == "hash-unavailable" {
		for _, binary := range []string{"sha256sum", "shasum"} {
			writeFileMode(t, filepath.Join(shims, binary), "#!/bin/sh\necho hash-tool-unavailable >"+shellQuote(marker)+"\nexit 127\n", 0o755)
		}
	}
	if mode == "unavailable-link" {
		writeFileMode(t, filepath.Join(shims, "ln"), "#!/bin/sh\nexit 1\n", 0o755)
	}
}

func writeSnapshotClaimStatShim(t *testing.T, shims, managed, saved, marker, mode string) {
	t.Helper()
	replacement := `printf 'replacement\n' >"$path"`
	if mode == "directory" {
		replacement = `mkdir "$path" && printf 'replacement\n' >"$path/entry"`
	}
	writeFileMode(t, filepath.Join(shims, "stat"), fmt.Sprintf(`#!/bin/sh
set -eu
actual=$(/usr/bin/stat "$@")
path=
for arg do path=$arg; done
if [ "$path" = %s ]; then
  if [ -e %s ] && [ ! -e %s ]; then
    /bin/mv "$path" %s
    %s
    printf '%%s\n' "change after identity read: $path" >%s
  else
    touch %s
  fi
fi
printf '%%s\n' "$actual"
`, shellQuote(managed), shellQuote(marker+".first"), shellQuote(marker), shellQuote(saved),
		replacement, shellQuote(marker), shellQuote(marker+".first")), 0o755)
}

func writeSnapshotClaimMoveShim(t *testing.T, shims, managed, marker, mode string) {
	t.Helper()
	followup := `printf 'later writer\n' >"$2"`
	if mode == "in-place" {
		followup = `printf 'replacement\n' >"$3/pre-commit"` + "\necho 'edit after rename' >" + shellQuote(marker)
	}
	if mode == "interrupted" {
		followup = "echo 'interrupt after rename' >" + shellQuote(marker) + "\nkill -TERM \"$PPID\""
	}
	writeFileMode(t, filepath.Join(shims, "mv"), fmt.Sprintf(`#!/bin/sh
set -eu
/bin/mv "$@"
if [ "$#" -eq 3 ] && [ "$1" = -f ] && [ "$2" = %s ]; then
  %s
fi
`, shellQuote(managed), followup), 0o755)
}
