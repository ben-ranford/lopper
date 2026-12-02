package scripts

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestRepairRelocatedManagedHook(t *testing.T) {
	original := newHookFixture(t)
	repo := filepath.Join(filepath.Dir(original), "moved repository")
	if err := os.Rename(original, repo); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(repo, ".git", "lopper-hooks", "pre-commit")
	before, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, ".githooks", "pre-commit"), "#!/bin/sh\necho checkout-hook-ran >&2\nexit 0\n")
	runCommand(t, repo, "make", "hooks-repair")
	runCommand(t, repo, "make", "hooks-repair")
	after, err := os.ReadFile(installed)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("repair changed the installed snapshot: %v", err)
	}
	writeFile(t, filepath.Join(repo, "sample.go"), "package sample\nfunc  Value()int{return 1}\n")
	testutil.RunGit(t, repo, "add", "sample.go")
	cmd := exec.Command("git", "commit", "-m", "formatting check")
	cmd.Dir = repo
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "gofmt") || strings.Contains(string(output), "checkout-hook-ran") {
		t.Fatalf("expected the installed hook to reject the unformatted file: %v\n%s", err, output)
	}
}

func TestRepairPreservesCustomHookConfiguration(t *testing.T) {
	repo := newHookFixture(t)
	custom := filepath.Join(t.TempDir(), "missing", "lopper-hooks")
	runCommand(t, repo, "git", "config", "--local", "--replace-all", "core.hooksPath", custom)
	config := filepath.Join(repo, ".git", "config")
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", "hooks-repair")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "does not match") {
		t.Fatalf("custom setting was admitted: %v\n%s", err, out)
	}
	after, err := os.ReadFile(config)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("failed repair changed the configuration: %v", err)
	}
}

func TestMovedRepositoryPreservesLinkedWorktreeOverride(t *testing.T) {
	original := newHookFixture(t)
	base := filepath.Dir(original)
	linked := filepath.Join(base, "linked")
	repo := filepath.Join(base, "moved")
	runCommand(t, original, "git", "worktree", "add", "-b", "linked", linked)
	runCommand(t, original, "git", "config", "extensions.worktreeConfig", "true")
	custom := filepath.Join(base, "custom")
	runCommand(t, linked, "git", "config", "--worktree", "core.hooksPath", custom)
	if err := os.Rename(original, repo); err != nil {
		t.Fatal(err)
	}
	runCommand(t, repo, "git", "worktree", "repair", linked)
	command := exec.Command("make", "hooks-repair")
	command.Dir = linked
	if out, err := command.CombinedOutput(); err == nil || !strings.Contains(string(out), "outside the shared configuration") {
		t.Fatalf("worktree override should block repair: %v\n%s", err, out)
	}
	runCommand(t, repo, "make", "hooks-repair")
	got := exec.Command("git", "config", "--get", "core.hooksPath")
	got.Dir = linked
	output, err := got.Output()
	if err != nil || strings.TrimSpace(string(output)) != custom {
		t.Fatalf("lost linked override: %v\n%s", err, output)
	}
}

func TestRepairPreservesRecoveryEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, string)
		want    string
	}{
		{"locked", func(t *testing.T, repo string) {
			writeFile(t, filepath.Join(repo, ".git", "config.lock"), "other writer\n")
		}, "config.lock"},
		{"legacy", func(t *testing.T, repo string) {
			runCommand(t, repo, "git", "config", "--local", "--unset", "lopper.managedHookLocation")
		}, "expected one location record"},
		{"changed-snapshot", func(t *testing.T, repo string) {
			path := filepath.Join(repo, ".git", "lopper-hooks", "pre-commit")
			if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := newHookFixture(t)
			repo := filepath.Join(filepath.Dir(original), "moved")
			if err := os.Rename(original, repo); err != nil {
				t.Fatal(err)
			}
			tc.prepare(t, repo)
			read := func(path string) []byte {
				t.Helper()
				content, err := os.ReadFile(filepath.Join(repo, ".git", path))
				if err != nil {
					t.Fatal(err)
				}
				return content
			}
			configBefore, hookBefore := read("config"), read("lopper-hooks/pre-commit")
			cmd := exec.Command("make", "hooks-repair")
			cmd.Dir = repo
			if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("expected %q: %v\n%s", tc.want, err, out)
			}
			if !bytes.Equal(configBefore, read("config")) || !bytes.Equal(hookBefore, read("lopper-hooks/pre-commit")) {
				t.Fatal("failed repair modified configuration or hook")
			}
			if tc.name == "locked" && string(read("config.lock")) != "other writer\n" {
				t.Fatal("failed repair modified another writer's lock")
			}
		})
	}
}
