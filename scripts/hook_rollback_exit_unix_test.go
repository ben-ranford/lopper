//go:build !windows

package scripts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const rollbackDiagnosticChildStatus = "LOPPER_TEST_ROLLBACK_EXIT_STATUS"

func TestHookRollbackUnexpectedExitDiagnostic(t *testing.T) {
	if status := os.Getenv(rollbackDiagnosticChildStatus); status != "" {
		command := exec.CommandContext(t.Context(), "sh", "-c", `exit "$1"`, "sh", status)
		process := startRollbackFixture(t, command)
		firstTerm := time.Now().Add(-2 * time.Second)
		process.waitForRollback(t, firstTerm.Add(rollbackFixtureRecoveryBudget), firstTerm.Add(time.Second),
			os.Getenv("LOPPER_TEST_ROLLBACK_STATE"), os.Getenv("LOPPER_TEST_ROLLBACK_ATTEMPTS"))
		return
	}
	for _, test := range []struct {
		name, status string
		want         []string
	}{
		{"retained", "1", []string{"rollback attempts: 1", "remaining hook temp entries: 2", "preflight directory 1:", "expired age="}},
		{"missing", "1", []string{"rollback attempts: unavailable", "remaining hook temp entries: unavailable", "preflight directories: unavailable"}},
		{"clean", "1", []string{"rollback attempts: 0", "remaining hook temp entries: 0", "preflight directories: 0"}},
		{"expected-status", "143", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			log, err := runRollbackExitDiagnostic(t, test.name, test.status)
			if test.status == "143" {
				if err != nil || strings.Contains(log, "rollback attempts:") || strings.Contains(log, "remaining hook temp entries:") {
					t.Fatalf("expected exit diagnostic should be silent: %v\n%s", err, log)
				}
				return
			}
			if err == nil {
				t.Fatalf("unexpected status must fail the fixture\n%s", log)
			}
			assertUnexpectedRollbackExitDiagnostic(t, log, test.want)
		})
	}
}

func runRollbackExitDiagnostic(t *testing.T, stateName, status string) (string, error) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "state")
	attempts := filepath.Join(t.TempDir(), "attempts")
	prepareRollbackExitDiagnosticState(t, stateName, state, attempts)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHookRollbackUnexpectedExitDiagnostic$", "-test.v")
	command.Env = append(os.Environ(), rollbackDiagnosticChildStatus+"="+status,
		"LOPPER_TEST_ROLLBACK_STATE="+state, "LOPPER_TEST_ROLLBACK_ATTEMPTS="+attempts)
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("diagnostic subprocess timed out: %v\n%s", err, output)
	}
	return string(output), err
}

func assertUnexpectedRollbackExitDiagnostic(t *testing.T, log string, stateDetails []string) {
	t.Helper()
	for _, want := range append(stateDetails,
		"interrupted installer = exit status 1, want status 143", "after initial SIGTERM,", "after rollback FIFO reader became ready:") {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in diagnostic:\n%s", want, log)
		}
	}
	for _, hidden := range []string{"private marker text", "unlisted-marker", "command arguments", "wait-channel"} {
		if strings.Contains(log, hidden) {
			t.Errorf("unexpected diagnostic data %q:\n%s", hidden, log)
		}
	}
}

func prepareRollbackExitDiagnosticState(t *testing.T, name, state, attempts string) {
	t.Helper()
	switch name {
	case "retained":
		preflight := filepath.Join(state, "lopper-hooks-preflight.test")
		if err := os.MkdirAll(preflight, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFileMode(t, attempts, "attempt\n", 0o600)
		writeFileMode(t, filepath.Join(state, "lopper-hooks-output.test"), "private marker text", 0o600)
		writeFileMode(t, filepath.Join(preflight, "expired"), "private marker text", 0o600)
		writeFileMode(t, filepath.Join(preflight, "unlisted-marker"), "private marker text", 0o600)
	case "clean":
		if err := os.Mkdir(state, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFileMode(t, attempts, "", 0o600)
	}
}
