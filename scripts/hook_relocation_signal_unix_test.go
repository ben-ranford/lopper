//go:build unix

package scripts

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestRepairRelocatedHookStopsGitOnSignal(t *testing.T) {
	for _, tc := range []struct {
		name        string
		signal      syscall.Signal
		replaceLock bool
	}{
		{name: "SIGTERM", signal: syscall.SIGTERM},
		{name: "SIGHUP", signal: syscall.SIGHUP},
		{name: "SIGINT", signal: syscall.SIGINT},
		{name: "foreign replacement", signal: syscall.SIGTERM, replaceLock: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertRepairStopsGitOnSignal(t, tc.signal, tc.replaceLock)
		})
	}
}

func assertRepairStopsGitOnSignal(t *testing.T, signal syscall.Signal, replaceLock bool) {
	t.Helper()
	original := newHookFixture(t)
	repo := filepath.Join(filepath.Dir(original), "moved")
	if err := os.Rename(original, repo); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(repo, ".git", "config")
	lock := config + ".lock"
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command, pidFile := blockedRepairGit(ctx, t, repo)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	pid := waitForBlockedRepairGit(ctx, t, pidFile, lock)
	childExited := false
	t.Cleanup(func() {
		if !childExited {
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
				t.Errorf("clean up blocked Git %d: %v", pid, err)
			}
		}
	})

	if replaceLock {
		if err := os.Rename(lock, lock+".original"); err != nil {
			t.Fatal(err)
		}
		writeFile(t, lock, "other writer\n")
	}
	if err := command.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}
	err = <-done
	wantStatus := 128 + int(signal)
	if ctx.Err() != nil || command.ProcessState.ExitCode() != wantStatus || !strings.Contains(output.String(), "interrupted by SIG") {
		t.Errorf("repair exit status wanted %d: %v, context %v\n%s", wantStatus, err, ctx.Err(), &output)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("blocked Git %d survived repair: %v", pid, err)
	} else {
		childExited = true
	}

	assertInterruptedRepairFiles(t, config, lock, before, replaceLock)
	testutil.RunGit(t, repo, "config", "--local", "user.name", "Writable Hook Repair")
	got := testutil.GitOutput(t, repo, "config", "--local", "--get", "user.name")
	if strings.TrimSpace(got) != "Writable Hook Repair" {
		t.Fatalf("Git write after interruption returned %q", got)
	}
}

func blockedRepairGit(ctx context.Context, t *testing.T, repo string) (*exec.Cmd, string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fifo, pid := filepath.Join(bin, "hash-input"), filepath.Join(bin, "git-pid")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$1" = hash-object ]; then
    printf '%s\n' "$$" > "$REPAIR_GIT_PID"
    exec "$REPAIR_REAL_GIT" hash-object --no-filters -- "$REPAIR_HASH_INPUT"
fi
exec "$REPAIR_REAL_GIT" "$@"
`, 0o755)
	command := exec.CommandContext(ctx, "python3", "-I", "scripts/repair-hook-location.py")
	command.Dir = repo
	command.Env = append(withoutGitEnv(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"REPAIR_REAL_GIT="+git, "REPAIR_HASH_INPUT="+fifo, "REPAIR_GIT_PID="+pid)
	command.WaitDelay = time.Second
	return command, pid
}

func waitForBlockedRepairGit(ctx context.Context, t *testing.T, pidFile, lock string) int {
	t.Helper()
	for ctx.Err() == nil {
		data, err := os.ReadFile(pidFile)
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if err == nil && parseErr == nil && pid > 1 {
			executable, psErr := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
			if psErr == nil && filepath.Base(strings.TrimSpace(string(executable))) == "git" {
				if _, err := os.Stat(lock); err != nil {
					t.Fatalf("live Git hash process is outside the config lock: %v", err)
				}
				return pid
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("repair never acquired its lock and reached the blocked Git hash")
	return 0
}

func assertInterruptedRepairFiles(t *testing.T, config, lock string, before []byte, replaceLock bool) {
	t.Helper()
	after, err := os.ReadFile(config)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("interrupted repair changed configuration: %v", err)
	}
	if !replaceLock {
		if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("repair did not release its config lock: %v", err)
		}
		return
	}
	marker, err := os.ReadFile(lock)
	if err != nil || string(marker) != "other writer\n" {
		t.Fatalf("repair changed the other writer's lock: %q %v", marker, err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
}
