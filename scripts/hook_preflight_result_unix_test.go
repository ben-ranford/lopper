//go:build !windows

package scripts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHookPreflightWatchdogExpiresUnpublishedReaderResult(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	binDir := filepath.Join(tmp, "bin")
	for _, dir := range []string{stateDir, binDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(tmp, "publication-attempted")
	installPreflightResultFailure(t, binDir, marker)
	registerHookPreflightInterruptCleanup(t, stateDir, filepath.Join(tmp, "unused-anchor"))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", `. ./hook-config-preflight.sh
trap cleanup_preflight_git EXIT
run_preflight_git sh -c 'exit 7'
`, "sh")
	cmd.Env = append(os.Environ(), "TMPDIR="+stateDir, "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	_, stderr, status := preflightDiagnosticResult(t, cmd)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("reader never attempted result publication: %v", err)
	}
	if ctx.Err() != nil || status != 124 || !strings.Contains(stderr, "Timed out while reading Git preflight configuration") {
		t.Fatalf("unpublished result outlived watchdog: status=%d context=%v stderr=%q", status, ctx.Err(), stderr)
	}
	assertHookPreflightStateRemoved(t, stateDir)
}

func installPreflightResultFailure(t *testing.T, binDir, marker string) {
	t.Helper()
	move, err := exec.LookPath("mv")
	if err != nil {
		t.Fatal(err)
	}
	shim := fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
	*/lopper-hooks-preflight.*/pending:*/lopper-hooks-preflight.*/result)
		printf x >%s
		exit 1 ;;
esac
exec %s "$@"
`, shellQuote(marker), shellQuote(move))
	writeFileMode(t, filepath.Join(binDir, "mv"), shim, 0o755)
}
