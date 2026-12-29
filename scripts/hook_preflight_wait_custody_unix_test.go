//go:build !windows

package scripts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("cancel outer supervisor: %v", err)
	}
	awaitHookPreflightCancellation(t, done, command)
	assertHookPreflightStateRemoved(t, state)
	assertHookPreflightAnchorStopped(t, anchor)
	if _, err := os.Stat(reentered); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancellation reentered the active supervisor wait: %v", err)
	}
}

func TestHookPreflightCancellationDoesNotSignalReapedSupervisor(t *testing.T) {
	state := t.TempDir()
	bin := t.TempDir()
	writeFileMode(t, filepath.Join(bin, "bash"), "#!/bin/sh\nexit 143\n", 0o755)
	command := exec.CommandContext(t.Context(), "sh", "-c", `. ./hook-config-preflight.sh
cleanup_preflight_temps() { cleanup_preflight_git; }
trap cleanup_preflight_git EXIT
wait() {
	test_status=0
	command wait "$@" || test_status=$?
	if [ "${1-}" = "$preflight_runner_pid" ] && [ "$preflight_defer_signals" -eq 1 ]; then
		[ "$test_status" -eq 143 ] || exit 99
		# Deliver the deferred signal after the real wait consumed the status.
		preflight_signal_status=143
		preflight_handle_signal
	fi
	return "$test_status"
}
kill() {
	if [ "$1" = -TERM ] && [ "$2" = "$preflight_runner_pid" ]; then
		printf x >"$TMPDIR/signalled-runner"
		return 0
	fi
	command kill "$@"
}
run_preflight_git true
`, "sh")
	command.Env = append(os.Environ(), "TMPDIR="+state, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := command.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 143 {
		t.Fatalf("want cancellation status 143, got %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(state, "signalled-runner")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleanup did not skip the reaped supervisor: %v", err)
	}
	assertHookPreflightStateRemoved(t, state)
}

func TestHookPreflightRollbackPreservesFirstSignalAndSupervisor(t *testing.T) {
	state := t.TempDir()
	evidence := t.TempDir()
	anchor := filepath.Join(evidence, "anchor")
	traps := filepath.Join(evidence, "traps")
	registerHookPreflightInterruptCleanup(t, state, anchor)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "sh", "-c", `set -eu
. ./hook-config-preflight.sh
wait() {
	if [ "$1" = "$preflight_runner_pid" ]; then
		trap >"$ROLLBACK_TRAPS"
	fi
	command wait "$@"
}
cleanup_preflight_temps() {
	cleanup_preflight_git
	# The real supervisor must still observe TERM from its reader anchor.
	rollback_status=0
	run_preflight_git sh -c 'printf "%s\n" "$PPID" >"$ROLLBACK_ANCHOR"; kill -TERM "$PPID"; exec sleep 60' || rollback_status=$?
	printf 'rollback status=%s\n' "$rollback_status"
}
trap 'preflight_signal_status=129; preflight_handle_signal' HUP
trap 'preflight_signal_status=130; preflight_handle_signal' INT
trap 'preflight_signal_status=143; preflight_handle_signal' TERM
preflight_defer_signals=1
# Simulate both traps while the parent still defers teardown.
preflight_signal_status=143
preflight_handle_signal
preflight_signal_status=130
preflight_handle_signal
preflight_defer_signals=0
preflight_handle_signal
`)
	command.Env = append(os.Environ(), "TMPDIR="+state, "ROLLBACK_ANCHOR="+anchor, "ROLLBACK_TRAPS="+traps)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	output, err := command.CombinedOutput()
	var exitErr *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exitErr) || exitErr.ExitCode() != 143 || string(output) != "rollback status=124\n" {
		t.Errorf("expected the first signal status and cancelled supervisor: err=%v context=%v output=%q", err, ctx.Err(), output)
	}
	dispositions := string(readPreflightFile(t, traps))
	for _, signal := range []string{"HUP", "INT", "TERM"} {
		if !strings.Contains(dispositions, "'' "+signal+"\n") && !strings.Contains(dispositions, "'' SIG"+signal+"\n") {
			t.Errorf("expected rollback wait to ignore %s: %q", signal, dispositions)
		}
	}
	assertHookPreflightStateRemoved(t, state)
	assertHookPreflightAnchorStopped(t, anchor)
}

func TestHookPreflightWaitPreservesCompletedChildStatus(t *testing.T) {
	for _, status := range []string{"129", "255"} {
		t.Run(status, func(t *testing.T) {
			command := exec.CommandContext(t.Context(), "sh", "-c", `. ./hook-config-preflight.sh
preflight_state_dir=$1
test_waits=0
wait() {
	test_waits=$((test_waits + 1))
	# Some shells retain the result for a second wait. Bound a mistaken retry.
	[ "$test_waits" -eq 1 ] || return 127
	command wait "$@"
}
kill() {
	# Record a numeric probe without checking or signalling another process.
	: >"$preflight_state_dir/numeric-probe"
	return 0
}
(exit "$2") & preflight_wait_pid=$!
test_status=0
wait_preflight_child || test_status=$?
printf 'status=%s waits=%s\n' "$test_status" "$test_waits"
[ "$test_status" = "$2" ] && [ "$test_waits" -eq 1 ] && [ ! -e "$preflight_state_dir/numeric-probe" ]
`, "sh", t.TempDir(), status)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("completed child wait did not preserve status %s: %v\n%s", status, err, output)
			}
		})
	}
}

func TestHookPreflightWaitRetriesInterruptedLiveChild(t *testing.T) {
	for _, test := range []struct{ name, waitMode string }{
		{name: "cleanup"},
		{name: "rollback", waitMode: "defer"},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := exec.CommandContext(t.Context(), "sh", "-c", `. ./hook-config-preflight.sh
preflight_state_dir=$1
trap ': >"$preflight_state_dir/release"' EXIT
trap ':' HUP INT TERM
preflight_defer_signals=1
test_waits=0
wait() {
	test_waits=$((test_waits + 1))
	# Model the interrupted wait after the no-op trap. The real child stays
	# in the shell job table and there is no deferred cancellation to deliver.
	[ "$test_waits" -ne 1 ] || return 143
	: >"$preflight_state_dir/release"
	command wait "$@"
}
(
	while [ ! -f "$preflight_state_dir/release" ]; do sleep 0.01; done
	exit 42
) </dev/null >/dev/null 2>&1 & preflight_wait_pid=$!
test_status=0
wait_preflight_child "$2" || test_status=$?
printf 'status=%s waits=%s\n' "$test_status" "$test_waits"
[ "$test_status" -eq 42 ] && [ "$test_waits" -eq 2 ] && [ -z "$preflight_pending_signal" ]
`, "sh", t.TempDir(), test.waitMode)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("interrupted wait did not retry the live child: %v\n%s", err, output)
			}
		})
	}
}
