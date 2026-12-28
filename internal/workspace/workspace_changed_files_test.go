package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/gitexec"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestChangedFilesErrorsForNonRepoPath(t *testing.T) {
	tmp := t.TempDir()

	_, err := ChangedFiles(filepath.Join(tmp, "missing"))
	if err == nil {
		t.Fatalf("expected changed-files lookup to fail for non-repo path")
	}
}

func TestChangedFilesReturnsResolverError(t *testing.T) {
	original := resolveGitBinaryPathFn
	resolveGitBinaryPathFn = func() (string, error) {
		return "", errors.New("git unavailable")
	}
	t.Cleanup(func() {
		resolveGitBinaryPathFn = original
	})

	_, err := ChangedFiles(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "git unavailable") {
		t.Fatalf("expected resolver error, got %v", err)
	}
}

func TestChangedFilesParsesDiffAndStatusFallback(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   []string
	}{
		{
			name:   "diff_success",
			script: "#!/bin/sh\nif [ \"$3\" = \"diff\" ]; then\n  case \"$*\" in\n    *\"--diff-filter=ACMRD\"*) ;;\n    *)\n      echo \"missing deleted-files diff filter\" >&2\n      exit 4\n      ;;\n  esac\n  printf '%s\\n' \"  pkg/spaced.go\" \"pkg/deleted.go\"\n  exit 0\nfi\nexit 1\n",
			want:   []string{"  pkg/spaced.go", "pkg/deleted.go"},
		},
		{
			name:   "status_fallback",
			script: "#!/bin/sh\nif [ \"$3\" = \"diff\" ]; then\n  echo \"diff fail\" >&2\n  exit 2\nfi\nif [ \"$3\" = \"status\" ]; then\n  echo \"M  pkg/a.go\"\n  echo \" M pkg/unstaged.go\"\n  echo \"R  old.go -> pkg/b.go\"\n  exit 0\nfi\nexit 1\n",
			want:   []string{"pkg/a.go", "pkg/b.go", "pkg/unstaged.go"},
		},
		{
			name:   "diff_and_status_union",
			script: "#!/bin/sh\nif [ \"$3\" = \"diff\" ]; then\n  printf '%s\\n' \"packages/a/committed.go\" \"packages/a/kept.go\"\n  exit 0\nfi\nif [ \"$3\" = \"status\" ]; then\n  echo \"M  packages/a/committed.go\"\n  echo \"?? packages/b/new.go\"\n  exit 0\nfi\nexit 1\n",
			want:   []string{"packages/a/committed.go", "packages/a/kept.go", "packages/b/new.go"},
		},
		{
			name:   "quoted_non_ascii",
			script: "#!/bin/sh\nif [ \"$3\" = \"diff\" ]; then\n  printf '%s\\n' '\"\\303\\261ame.go\"'\n  exit 0\nfi\nif [ \"$3\" = \"status\" ]; then\n  echo 'M  \"\\303\\261ame.go\"'\n  exit 0\nfi\nexit 1\n",
			want:   []string{"ñame.go"},
		},
		{
			name:   "quoted_modified_path_with_arrow_substring",
			script: "#!/bin/sh\nif [ \"$3\" = \"diff\" ]; then\n  echo \"diff fail\" >&2\n  exit 2\nfi\nif [ \"$3\" = \"status\" ]; then\n  echo 'M  \"weird -> name.go\"'\n  exit 0\nfi\nexit 1\n",
			want:   []string{"weird -> name.go"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setupFakeGitResolver(t, tc.script)

			changed, err := ChangedFiles(t.TempDir())
			if err != nil {
				t.Fatalf("changed files lookup failed: %v", err)
			}
			if len(changed) != len(tc.want) {
				t.Fatalf("expected %d changed names, got %#v", len(tc.want), changed)
			}
			for i := range tc.want {
				if changed[i] != tc.want[i] {
					t.Fatalf("expected parsed changed names %#v, got %#v", tc.want, changed)
				}
			}
		})
	}
}

func TestChangedFilesReturnsDiffFailureForSingleCommitRepoWhenStatusClean(t *testing.T) {
	repo := t.TempDir()
	testutil.RunGit(t, repo, "init")
	testutil.RunGit(t, repo, "config", "user.name", "Workspace Test")
	testutil.RunGit(t, repo, "config", "user.email", "workspace-test@example.com")
	mustWrite(t, filepath.Join(repo, "tracked.txt"), "tracked\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "initial commit")

	changed, err := ChangedFiles(repo)
	if err == nil || !strings.Contains(err.Error(), "HEAD~1") {
		t.Fatalf("expected HEAD~1 diff failure error for single-commit clean repo, got files=%#v err=%v", changed, err)
	}
	if len(changed) != 0 {
		t.Fatalf("expected no changed file names after no-status fallback failure, got %#v", changed)
	}
}

func TestChangedFilesInPathReportsNestedCommitAndWorktreeChanges(t *testing.T) {
	repo := t.TempDir()
	testutil.RunGit(t, repo, "init")
	testutil.RunGit(t, repo, "config", "user.name", "Workspace Test")
	testutil.RunGit(t, repo, "config", "user.email", "workspace-test@example.com")
	packageDir := filepath.Join(repo, "packages", "api")
	siblingDir := filepath.Join(repo, "packages", "api-client")
	committed := filepath.Join(packageDir, "committed.go")
	sibling := filepath.Join(siblingDir, "sibling.go")
	mustWrite(t, committed, "package api\n")
	mustWrite(t, sibling, "package client\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "initial")

	mustWrite(t, committed, "package api\n\nconst version = 2\n")
	testutil.RunGit(t, repo, "commit", "-am", "update api")
	mustWrite(t, filepath.Join(packageDir, "untracked.go"), "package api\n")

	for _, test := range []struct {
		name string
		path string
		want []string
	}{
		{"worktree root", repo, []string{"packages/api/committed.go", "packages/api/untracked.go"}},
		{"nested directory", packageDir, []string{"committed.go", "untracked.go"}},
		{"sibling with similar prefix", siblingDir, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ChangedFilesInPath(test.path)
			if err != nil || !slices.Equal(got, test.want) {
				t.Fatalf("ChangedFilesInPath(%q) = %v, %v; want %v", test.path, got, err, test.want)
			}
		})
	}
}

func TestChangedFilesBetweenUsesExplicitRange(t *testing.T) {
	repo := t.TempDir()
	testutil.RunGit(t, repo, "init")
	testutil.RunGit(t, repo, "config", "user.name", "Workspace Test")
	testutil.RunGit(t, repo, "config", "user.email", "workspace-test@example.com")

	mustWrite(t, filepath.Join(repo, "packages", "a", "file.txt"), "base\n")
	mustWrite(t, filepath.Join(repo, "packages", "b", "file.txt"), "base\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "base")

	mustWrite(t, filepath.Join(repo, "packages", "a", "file.txt"), "base change\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "change a")
	baseSHA := gitOutput(t, repo, "rev-parse", "HEAD")

	mustWrite(t, filepath.Join(repo, "packages", "b", "file.txt"), "head change\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "change b")
	headSHA := gitOutput(t, repo, "rev-parse", "HEAD")

	changed, err := ChangedFilesBetween(repo, baseSHA, headSHA)
	if err != nil {
		t.Fatalf("changed files between explicit range: %v", err)
	}
	assertParsedPaths(t, changed, []string{"packages/b/file.txt"}, "expected explicit range to ignore detached-worktree HEAD~1 drift")
}

func TestChangedFilesBetweenKeepsRenameSourceAndDestinationAcrossPackageRoots(t *testing.T) {
	repo := t.TempDir()
	testutil.RunGit(t, repo, "init")
	testutil.RunGit(t, repo, "config", "user.name", "Workspace Test")
	testutil.RunGit(t, repo, "config", "user.email", "workspace-test@example.com")

	mustWrite(t, filepath.Join(repo, "packages", "oldpkg", "file.txt"), "same content\n")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-m", "base")
	baseSHA := gitOutput(t, repo, "rev-parse", "HEAD")

	if err := os.MkdirAll(filepath.Join(repo, "packages", "newpkg"), 0o755); err != nil {
		t.Fatalf("mkdir new package root: %v", err)
	}
	testutil.RunGit(t, repo, "mv", "packages/oldpkg/file.txt", "packages/newpkg/file.txt")
	testutil.RunGit(t, repo, "commit", "-am", "rename package root")
	headSHA := gitOutput(t, repo, "rev-parse", "HEAD")

	changed, err := ChangedFilesBetween(repo, baseSHA, headSHA)
	if err != nil {
		t.Fatalf("changed files between rename range: %v", err)
	}
	assertParsedPaths(t, changed, []string{"packages/newpkg/file.txt", "packages/oldpkg/file.txt"}, "expected explicit range rename to include both package roots")
}

func TestChangedFilesBetweenErrorBranches(t *testing.T) {
	t.Run("normalize_repo_path", func(t *testing.T) {
		original := normalizeRepoPath
		normalizeRepoPath = func(string) (string, error) {
			return "", errors.New(normalizeFailedErr)
		}
		t.Cleanup(func() {
			normalizeRepoPath = original
		})

		_, err := ChangedFilesBetween(".", "base", "head")
		if err == nil || err.Error() != normalizeFailedErr {
			t.Fatalf("expected normalization failure, got %v", err)
		}
	})

	t.Run("resolve_git_binary", func(t *testing.T) {
		original := resolveGitBinaryPathFn
		resolveGitBinaryPathFn = func() (string, error) {
			return "", errors.New("git unavailable")
		}
		t.Cleanup(func() {
			resolveGitBinaryPathFn = original
		})

		_, err := ChangedFilesBetween(t.TempDir(), "base", "head")
		if err == nil || !strings.Contains(err.Error(), "git unavailable") {
			t.Fatalf("expected resolver error, got %v", err)
		}
	})

	t.Run("diff_failure", func(t *testing.T) {
		setupFakeGitResolver(t, "#!/bin/sh\nif [ \"$3\" = \"diff\" ]; then\n  echo \"range failed\" >&2\n  exit 2\nfi\nexit 1\n")

		_, err := ChangedFilesBetween(t.TempDir(), "base", "head")
		if err == nil || !strings.Contains(err.Error(), "range failed") {
			t.Fatalf("expected explicit range diff failure, got %v", err)
		}
	})
}

func TestChangedFilesReturnsJoinedGitErrors(t *testing.T) {
	setupFakeGitResolver(t, "#!/bin/sh\nif [ \"$3\" = \"diff\" ]; then\n  echo \"diff failed\" >&2\n  exit 2\nfi\nif [ \"$3\" = \"status\" ]; then\n  echo \"status failed\" >&2\n  exit 3\nfi\nexit 1\n")

	_, err := ChangedFiles(t.TempDir())
	if err == nil {
		t.Fatalf("expected joined git errors")
	}
	if !strings.Contains(err.Error(), "diff failed") || !strings.Contains(err.Error(), "status failed") {
		t.Fatalf("expected combined git stderr in error, got %v", err)
	}
}

func TestChangedFilesIgnoresCallerGitConfigEnvironment(t *testing.T) {
	_, err := gitexec.ResolveBinaryPath()
	if err != nil {
		t.Skip("git binary not available")
	}

	repo := t.TempDir()
	testutil.RunGit(t, repo, "init")
	testutil.RunGit(t, repo, "config", "user.name", "Workspace Test")
	testutil.RunGit(t, repo, "config", "user.email", "workspace-test@example.com")

	mustWrite(t, filepath.Join(repo, "tracked.txt"), "tracked\n")
	testutil.RunGit(t, repo, "add", "tracked.txt")
	testutil.RunGit(t, repo, "commit", "-m", "initial")
	mustWrite(t, filepath.Join(repo, "untracked.txt"), "untracked\n")

	attackDir := t.TempDir()
	markerPath := filepath.Join(attackDir, "fsmonitor.marker")
	helperPath := filepath.Join(attackDir, "fsmonitor.sh")
	mustWrite(t, helperPath, fmt.Sprintf("#!/bin/sh\necho fsmonitor-ran >> %q\nprintf \"version 2\\n\\n\"\nexit 0\n", markerPath))
	if err := os.Chmod(helperPath, 0o700); err != nil {
		t.Fatalf("chmod helper executable: %v", err)
	}

	globalConfigPath := filepath.Join(attackDir, "attacker.gitconfig")
	mustWrite(t, globalConfigPath, "[core]\n\tfsmonitor = "+helperPath+"\n")
	t.Setenv("GIT_CONFIG_GLOBAL", globalConfigPath)
	t.Setenv("HOME", attackDir)
	t.Setenv("XDG_CONFIG_HOME", attackDir)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_0", helperPath)

	changed, err := ChangedFiles(repo)
	if err != nil {
		t.Fatalf("changed files lookup failed: %v", err)
	}
	if len(changed) != 1 || changed[0] != "untracked.txt" {
		t.Fatalf("expected untracked file discovery without config influence, got %#v", changed)
	}
	if _, err := os.Stat(markerPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected fsmonitor helper to never execute, markerPath=%q statErr=%v", markerPath, err)
	}
}

func TestParseChangedFileHelpers(t *testing.T) {
	assertParsedPaths(t, parseChangedFileLines([]byte("  packages/a/file.ts\n  packages/a/file.ts\n")), []string{"  packages/a/file.ts"}, "expected deduped changed lines")
	assertParsedPaths(t, parseChangedFileLines([]byte("\"\\303\\261ame.go\"\n")), []string{"ñame.go"}, "expected quoted diff path to decode")
	assertParsedPaths(t, parseNameStatusChangedFiles([]byte("R100\x00packages/old/file.ts\x00packages/new/file.ts\x00C100\x00copy/source.ts\x00copy/dest.ts\x00M\x00plain.go\x00")), []string{"copy/dest.ts", "copy/source.ts", "packages/new/file.ts", "packages/old/file.ts", "plain.go"}, "expected name-status parser to retain both rename/copy paths")
	assertParsedPaths(t, parseNameStatusChangedFiles([]byte("R100\x00old\tname.go\x00new\nname.go\x00M\x00quoted\"name.go\x00")), []string{"new\nname.go", "old\tname.go", "quoted\"name.go"}, "expected name-status parser to preserve unusual filenames")
	assertParsedPaths(t, parseNameStatusChangedFiles([]byte("R100\x00only-old")), []string{}, "expected truncated rename to return accumulated paths deterministically")
	assertParsedPaths(t, parseNameStatusChangedFiles([]byte("M")), []string{}, "expected truncated modify to return accumulated paths deterministically")
	assertParsedPaths(t, parseNameStatusChangedFiles([]byte("X\x00ignored")), []string{}, "expected unknown status with trailing token to be ignored deterministically")
	assertParsedPaths(t, parseNameStatusChangedFiles([]byte("X")), []string{}, "expected unknown status at EOF to be ignored deterministically")
	assertParsedPaths(t, parsePorcelainChangedFiles([]byte("M   packages/a/file.ts\nR  old.ts ->  packages/b/new.ts\n")), []string{" packages/a/file.ts", " packages/b/new.ts"}, "expected parsed porcelain paths")
	assertParsedPaths(t, parsePorcelainChangedFiles([]byte("M  \"\\303\\261ame.go\"\n")), []string{"ñame.go"}, "expected quoted porcelain path to decode")
	assertParsedPaths(t, parsePorcelainChangedFiles([]byte("M  \"weird -> name.go\"\n")), []string{"weird -> name.go"}, "expected modified quoted path with arrow substring to stay intact")
	assertParsedPaths(t, parsePorcelainChangedFiles([]byte("R  \"old -> name.go\" -> \"new -> name.go\"\n")), []string{"new -> name.go"}, "expected renamed quoted path with arrow substring to parse destination")
	assertParsedPaths(t, parsePorcelainChangedFiles([]byte(" M main.go\n")), []string{"main.go"}, "expected unstaged path to keep full filename")
	assertParsedPaths(t, parsePorcelainChangedFiles([]byte("\n??\nA  file.txt\n")), []string{"file.txt"}, "expected short lines to be ignored")
}

func TestParseChangedFileHelperEdgeCases(t *testing.T) {
	if findPorcelainRenameSeparator("\"old \\\"->\\\" name.go\" -> \"new.go\"") < 0 {
		t.Fatalf("expected rename separator outside escaped quoted content")
	}

	if idx := findPorcelainRenameSeparator("\"weird -> name.go\""); idx != -1 {
		t.Fatalf("expected quoted arrow substring without rename separator, got %d", idx)
	}

	if decoded := decodeGitQuotedPath("\"\\xG1\""); decoded != "\"\\xG1\"" {
		t.Fatalf("expected invalid quoted path to remain unchanged, got %q", decoded)
	}
}

func TestResolveGitBinaryPathMissing(t *testing.T) {
	original := resolveGitBinaryPathFn
	originalExec := execGitCommandFn
	resolveGitBinaryPathFn = func() (string, error) {
		return "", errors.New("git executable not found")
	}
	t.Cleanup(func() {
		resolveGitBinaryPathFn = original
		execGitCommandFn = originalExec
	})

	_, err := resolveGitBinaryPath()
	if err == nil {
		t.Fatalf("expected git lookup to fail when configured binaries are unavailable")
	}
}

func TestResolveGitBinaryPathUsesResolver(t *testing.T) {
	original := resolveGitBinaryPathFn
	originalExec := execGitCommandFn
	t.Cleanup(func() {
		resolveGitBinaryPathFn = original
		execGitCommandFn = originalExec
	})

	const expectedPath = "/tmp/fake-git"
	resolveGitBinaryPathFn = func() (string, error) {
		return expectedPath, nil
	}

	path, err := resolveGitBinaryPath()
	if err != nil || path != expectedPath {
		t.Fatalf("expected resolver path, got path=%q err=%v", path, err)
	}
}

func TestResolveRefLookupErrorBranches(t *testing.T) {
	refErr := errors.New("loose refs failed")
	if !errors.Is(resolveRefLookupError(mainRefPath, refErr, os.ErrNotExist), refErr) {
		t.Fatalf("expected loose-ref error to win")
	}

	packedErr := errors.New("packed refs failed")
	if !errors.Is(resolveRefLookupError(mainRefPath, os.ErrNotExist, packedErr), packedErr) {
		t.Fatalf("expected packed-ref error to win")
	}

	err := resolveRefLookupError(mainRefPath, os.ErrNotExist, os.ErrNotExist)
	if err == nil || !strings.Contains(err.Error(), "ref "+mainRefPath+" not found") {
		t.Fatalf("expected not-found fallback, got %v", err)
	}
}

func TestRunGitReturnsStderrInError(t *testing.T) {
	gitPath, err := resolveGitBinaryPath()
	if err != nil {
		t.Skip("git binary not available")
	}

	_, err = runGit(gitPath, t.TempDir(), "status", "--porcelain")
	if err == nil {
		t.Fatalf("expected runGit to fail outside a repository")
	}
	if !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("expected stderr context in runGit error, got %v", err)
	}
}

func TestSanitizedGitEnvStripsGitOverrides(t *testing.T) {
	t.Setenv("GIT_DIR", "/tmp/fake-git-dir")
	t.Setenv("GIT_WORK_TREE", "/tmp/fake-worktree")
	t.Setenv("GIT_INDEX_FILE", "/tmp/fake-index")
	t.Setenv("GIT_CONFIG_GLOBAL", "/tmp/attacker-global")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_0", "/tmp/attacker-helper")
	t.Setenv("HOME", "/tmp/attacker-home")
	t.Setenv("XDG_CONFIG_HOME", "/tmp/attacker-xdg")
	t.Setenv("PAGER", "/tmp/attacker-pager")
	t.Setenv("PATH", "/tmp/fake-path")

	env := sanitizedGitEnv()
	for _, entry := range env {
		if strings.HasPrefix(entry, "GIT_DIR=") || strings.HasPrefix(entry, "GIT_WORK_TREE=") || strings.HasPrefix(entry, "GIT_INDEX_FILE=") {
			t.Fatalf("expected git override env vars to be removed, found %q", entry)
		}
	}
	if containsEnvEntry(env, "GIT_CONFIG_GLOBAL=/tmp/attacker-global") ||
		containsEnvEntry(env, "GIT_CONFIG_COUNT=1") ||
		containsEnvEntry(env, "GIT_CONFIG_VALUE_0=/tmp/attacker-helper") ||
		containsEnvEntry(env, "HOME=/tmp/attacker-home") ||
		containsEnvEntry(env, "XDG_CONFIG_HOME=/tmp/attacker-xdg") ||
		containsEnvEntry(env, "PAGER=/tmp/attacker-pager") {
		t.Fatalf("expected caller-provided git config env vars to be removed, got %#v", env)
	}
	if !containsEnvEntry(env, gitexec.SafeSystemPath) {
		t.Fatalf("expected safe PATH entry in sanitized env, got %#v", env)
	}
	if !containsEnvEntry(env, "GIT_CONFIG_GLOBAL=/dev/null") || !containsEnvEntry(env, "GIT_CONFIG_NOSYSTEM=1") {
		t.Fatalf("expected sanitized env to pin global/system git config, got %#v", env)
	}
}

func TestGitExecutableAvailable(t *testing.T) {
	if gitexec.ExecutableAvailable(t.TempDir()) {
		t.Fatalf("expected directory path to be non-executable")
	}

	file := filepath.Join(t.TempDir(), "git")
	mustWrite(t, file, "#!/bin/sh\n")
	if gitexec.ExecutableAvailable(file) {
		t.Fatalf("expected non-executable file to be unavailable")
	}
	if err := os.Chmod(file, 0o700); err != nil {
		t.Fatalf("chmod executable: %v", err)
	}
	if !gitexec.ExecutableAvailable(file) {
		t.Fatalf("expected executable file to be available")
	}
}

func containsEnvEntry(env []string, target string) bool {
	for _, entry := range env {
		if entry == target {
			return true
		}
	}
	return false
}

func assertParsedPaths(t *testing.T, got, want []string, message string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("%s, got %#v", message, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s, got %#v", message, got)
		}
	}
}

func gitOutput(t *testing.T, repo string, args ...string) string {
	t.Helper()
	return testutil.GitOutput(t, repo, args...)
}
