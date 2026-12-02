//go:build !windows

package scripts

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestHookPreflightCancellationDoesNotReenterSupervisorWait(t *testing.T) {
	tmp := t.TempDir()
	state := filepath.Join(tmp, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	anchor := filepath.Join(tmp, "anchor")
	ready := filepath.Join(tmp, "ready")
	reentered := filepath.Join(tmp, "reentered")
	registerHookPreflightInterruptCleanup(t, state, anchor)
	command := exec.Command("sh", "-c", `. ./hook-config-preflight.sh
cleanup_preflight_temps() { cleanup_preflight_git; }
trap 'preflight_signal_status=143; preflight_handle_signal' TERM
trap cleanup_preflight_git EXIT
waiting=0
wait() {
	if [ "${1-}" != "$preflight_runner_pid" ]; then
		command wait "$@"
		return
	fi
	[ "$waiting" -eq 0 ] || printf x >"$CUSTODY_REENTERED"
	waiting=1
	: >"$CUSTODY_READY"
	test_status=0
	command wait "$@" || test_status=$?
	waiting=0
	return "$test_status"
}
run_preflight_git sh -c 'printf "%s\n" "$PPID" >"$CUSTODY_ANCHOR"; exec sleep 60'
`, "sh")
	command.Env = append(os.Environ(), "TMPDIR="+state, "CUSTODY_ANCHOR="+anchor, "CUSTODY_READY="+ready, "CUSTODY_REENTERED="+reentered)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	probe := filepath.Join(tmp, "output")
	output, err := os.Create(probe)
	if err != nil {
		t.Fatal(err)
	}
	command.Stdout, command.Stderr = output, output
	if err := command.Start(); err != nil {
		t.Fatalf("start guarded reader: %v", errors.Join(err, output.Close()))
	}
	done := make(chan error, 1)
	go func() { done <- errors.Join(command.Wait(), output.Close()) }()
	waitForHookPreflightWitness(t, ready, "outer wait", done, command, probe)
	waitForHookPreflightWitness(t, anchor, "reader startup", done, command, probe)
	killPreflightTestProcessGroup(t, command.Process.Pid, syscall.SIGTERM)
	awaitHookPreflightCancellation(t, done, command)
	assertHookPreflightStateRemoved(t, state)
	assertHookPreflightAnchorStopped(t, anchor)
	if _, err := os.Stat(reentered); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancellation reentered the active supervisor wait: %v", err)
	}
}
