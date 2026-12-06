//go:build !windows

package scripts

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func (p *rollbackFixtureProcess) waitForRollback(t *testing.T, deadline, ready time.Time, tmpDir, attempts string) {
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
			var exitError *exec.ExitError
			if !errors.As(p.err, &exitError) || exitError.ExitCode() != 143 {
				now := time.Now()
				initial := now.Sub(deadline.Add(-rollbackFixtureRecoveryBudget)).Round(time.Millisecond)
				afterFIFO := now.Sub(ready).Round(time.Millisecond)
				// Wait has reaped the installer. Inspect only the fixture files.
				var diagnostic strings.Builder
				appendRollbackFixtureState(&diagnostic, tmpDir, attempts)
				t.Logf("rollback exit observed %s after initial SIGTERM, %s after rollback FIFO reader became ready:\n%s",
					initial, afterFIFO, diagnostic.String())
				t.Fatalf("interrupted installer = %v, want status 143", p.err)
			}
			return
		case <-timeout.C:
			t.Fatal("interrupted installer exceeded bounded rollback")
		case <-sampleAt:
			sampleAt = nil
			if time.Until(deadline) > time.Second {
				elapsed := time.Since(ready).Round(time.Millisecond)
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				diagnostic := rollbackSnapshot(ctx, p.command.Process.Pid, tmpDir, attempts)
				cancel()
				t.Logf("rollback snapshot %s after FIFO reader became ready:\n%s", elapsed, diagnostic)
			}
		}
	}
}

func rollbackSnapshot(ctx context.Context, pid int, tmpDir, attempts string) string {
	var result strings.Builder
	// Do not log command arguments or environment. Only retain the installer
	// tree, after confirming the test still owns its root and process group.
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,ppid=,pgid=,state=,wchan=,ucomm=").Output()
	if err != nil {
		fmt.Fprintf(&result, "process snapshot unavailable: %v\n", err)
	} else {
		appendRollbackProcessTree(&result, string(out), pid)
	}
	appendRollbackFixtureState(&result, tmpDir, attempts)
	return result.String()
}

func appendRollbackFixtureState(result *strings.Builder, tmpDir, attempts string) {
	if data, ok := readRollbackMarker(attempts); ok && strings.ReplaceAll(data, "attempt\n", "") == "" {
		fmt.Fprintf(result, "rollback attempts: %d\n", strings.Count(data, "\n"))
	} else {
		result.WriteString("rollback attempts: unavailable\n")
	}

	appendRollbackTempInventory(result, tmpDir)
}

func appendRollbackTempInventory(result *strings.Builder, tmpDir string) {
	const maxEntries = 128
	const maxDirectories = 5
	const unavailable = "remaining hook temp entries: unavailable\npreflight directories: unavailable\n"
	folder, err := os.Open(tmpDir)
	if err != nil {
		result.WriteString(unavailable)
		return
	}
	entries, readErr := folder.ReadDir(maxEntries + 1)
	if closeErr := folder.Close(); closeErr != nil ||
		(readErr != nil && !errors.Is(readErr, io.EOF)) || len(entries) > maxEntries {
		result.WriteString(unavailable)
		return
	}
	hookTemps := 0
	var dirs []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "lopper-hooks-") {
			hookTemps++
		}
		if entry.IsDir() && strings.HasPrefix(name, "lopper-hooks-preflight.") {
			dirs = append(dirs, name)
		}
	}
	fmt.Fprintf(result, "remaining hook temp entries: %d\n", hookTemps)
	fmt.Fprintf(result, "preflight directories: %d\n", len(dirs))
	for i, name := range dirs[:min(len(dirs), maxDirectories)] {
		fmt.Fprintf(result, "preflight directory %d:\n", i+1)
		appendRollbackWatchdogState(result, filepath.Join(tmpDir, name))
	}
}

func appendRollbackWatchdogState(result *strings.Builder, dir string) {
	observed := false
	for _, marker := range []string{
		"active", "ready", "start", "watchdog-ready", "cancelled", "expired", "pending", "result",
		"runner-pid", "expected-job", "running-jobs", "supervisor-jobs", "launch-error",
	} {
		path := filepath.Join(dir, marker)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		observed = true
		if err != nil {
			fmt.Fprintf(result, "  %s unavailable\n", marker)
			continue
		}
		fmt.Fprintf(result, "  %s age=%s", marker, time.Since(info.ModTime()).Round(time.Millisecond))
		switch marker {
		case "runner-pid", "expected-job", "running-jobs":
			data, _ := readRollbackMarker(path)
			values := strings.Fields(data)
			if len(values) != 0 && strings.Trim(strings.Join(values, ""), "0123456789") == "" {
				fmt.Fprintf(result, " pids=%s", strings.Join(values, " "))
			}
		}
		result.WriteByte('\n')
	}
	if !observed {
		result.WriteString("  no watchdog markers\n")
	}
}

func appendRollbackProcessTree(result *strings.Builder, output string, pid int) {
	root := strconv.Itoa(pid)
	parent := strconv.Itoa(os.Getpid())
	rows := make(map[string][]string)
	children := make(map[string][]string)
	for line := range strings.SplitSeq(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 6 {
			rows[fields[0]] = fields
			children[fields[1]] = append(children[fields[1]], fields[0])
		}
	}
	if fields := rows[root]; len(fields) == 0 || fields[1] != parent || fields[2] != root {
		result.WriteString("owned installer no longer in process snapshot\n")
		return
	}
	result.WriteString("pid ppid pgid state wait-channel executable\n")
	owned := []string{root}
	for i := 0; i < len(owned); i++ {
		id := owned[i]
		fmt.Fprintln(result, strings.Join(rows[id], " "))
		owned = append(owned, children[id][:min(len(children[id]), 20-len(owned))]...)
	}
}

func readRollbackMarker(path string) (contents string, ok bool) {
	const limit = 128
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", false
	}
	defer func() {
		if err := file.Close(); err != nil {
			contents, ok = "", false
		}
	}()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		return "", false
	}
	return string(data), true
}

func TestHookRollbackSnapshotReportsOnlyOwnedState(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin process snapshot")
	}
	stdout, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stdout.Close(); err != nil {
			t.Errorf("close controlled child output: %v", err)
		}
	}()
	command := exec.Command("sh", "-c", "sleep 20 & child=$!; printf '%s\\n' \"$child\"; wait \"$child\"")
	command.Stdout = writer
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatal(errors.Join(err, writer.Close()))
	}
	t.Cleanup(func() { cleanupRollbackSnapshotChild(t, command) })
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := stdout.SetReadDeadline(time.Now().Add(7 * time.Second)); err != nil {
		t.Fatal(err)
	}
	raw, err := bufio.NewReader(stdout).ReadString('\n')
	child, parseErr := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || parseErr != nil || child < 1 {
		t.Fatalf("read controlled child PID: %q, %v, %v", raw, err, parseErr)
	}
	tmp := t.TempDir()
	state := filepath.Join(tmp, "lopper-hooks-preflight.test")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	attempts := filepath.Join(tmp, "attempts")
	for path, data := range map[string]string{
		attempts:                                 "attempt\n",
		filepath.Join(state, "expired"):          "x",
		filepath.Join(state, "runner-pid"):       raw,
		filepath.Join(state, "supervisor-jobs"):  "fixture-private-content",
		filepath.Join(state, "unrelated-marker"): "other-private-content",
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	got := rollbackSnapshot(ctx, command.Process.Pid, tmp, attempts)
	for _, expected := range []string{
		fmt.Sprintf("\n%d %d %d ", command.Process.Pid, os.Getpid(), command.Process.Pid),
		fmt.Sprintf("\n%d %d %d ", child, command.Process.Pid, command.Process.Pid),
		"rollback attempts: 1\n", "expired age=", "supervisor-jobs age=", fmt.Sprintf(" pids=%d\n", child),
	} {
		if !strings.Contains(got, expected) {
			t.Fatalf("snapshot missing %q:\n%s", expected, got)
		}
	}
	t.Log(got)
	for _, unexpected := range []string{
		fmt.Sprintf("\n%d ", os.Getpid()), "unrelated-marker", "fixture-private-content", "other-private-content",
	} {
		if strings.Contains(got, unexpected) {
			t.Fatalf("snapshot contains unrelated data %q:\n%s", unexpected, got)
		}
	}
}

func cleanupRollbackSnapshotChild(t *testing.T, command *exec.Cmd) {
	t.Helper()
	killPreflightTestProcessGroup(t, command.Process.Pid, syscall.SIGKILL)
	err := command.Wait()
	if err == nil {
		return
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGKILL {
			return
		}
	}
	t.Errorf("reap controlled child: %v", err)
}
