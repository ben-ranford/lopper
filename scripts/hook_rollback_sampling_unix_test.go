//go:build !windows

package scripts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (p *rollbackFixtureProcess) waitForRollback(t *testing.T, deadline time.Time, tmpDir string) {
	t.Helper()
	timeout := time.NewTimer(time.Until(deadline))
	defer timeout.Stop()
	var sampleAt <-chan time.Time
	if runtime.GOOS == "darwin" {
		sampling := time.NewTimer(time.Until(deadline.Add(-8 * time.Second)))
		defer sampling.Stop()
		sampleAt = sampling.C
	}
	for {
		select {
		case <-p.done:
			return
		case <-timeout.C:
			t.Fatal("interrupted installer exceeded bounded rollback")
		case <-sampleAt:
			sampleAt = nil
			p.logRollbackOwnedState(t, deadline, tmpDir)
		}
	}
}

func (p *rollbackFixtureProcess) logRollbackOwnedState(t *testing.T, deadline time.Time, tmpDir string) {
	t.Helper()
	if time.Until(deadline) < time.Second {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	// The process listing excludes arguments and environment. Log rows from
	// the fixture-owned installer tree only.
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,ppid=,pgid=,state=,wchan=,ucomm=").Output()
	if err != nil {
		t.Logf("rollback process snapshot unavailable: %v", err)
		return
	}
	installer := strconv.Itoa(p.command.Process.Pid)
	testProcess := strconv.Itoa(os.Getpid())
	children := make(map[string][]string)
	rows := make(map[string][]string)
	for row := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(row)
		if len(fields) >= 6 {
			rows[fields[0]] = fields
			children[fields[1]] = append(children[fields[1]], fields[0])
		}
	}
	root := rows[installer]
	if len(root) == 0 || root[1] != testProcess || root[2] != installer {
		t.Log("rollback installer exited before its process snapshot")
	} else {
		t.Log("rollback snapshot pid ppid pgid state wait-channel executable")
		owned := []string{installer}
		for i := 0; i < len(owned); i++ {
			t.Log(strings.Join(rows[owned[i]], " "))
			remaining := 20 - len(owned)
			descendants := children[owned[i]]
			owned = append(owned, descendants[:min(remaining, len(descendants))]...)
		}
	}
	logRollbackWatchdogState(t, tmpDir)
}

func logRollbackWatchdogState(t *testing.T, tmpDir string) {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(tmpDir, "lopper-hooks-preflight.*"))
	if err != nil {
		t.Logf("rollback preflight state unavailable: %v", err)
		return
	}
	for i, dir := range dirs[:min(len(dirs), 5)] {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		var present []string
		for _, marker := range []string{
			"active", "ready", "start", "watchdog-ready", "cancelled", "expired",
			"runner-pid", "running-jobs", "supervisor-jobs", "expected-job", "pending",
			"result", "launch-error",
		} {
			if _, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
				present = append(present, marker)
			}
		}
		t.Logf("rollback preflight directory %d markers: %s", i+1, strings.Join(present, ", "))
	}
}
