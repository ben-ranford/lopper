package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/safeio"
)

func TestCommandOutputRootRelativePathUsesWorkspace(t *testing.T) {
	workspace := t.TempDir()
	canonicalWorkspace := chdirCanonicalWorkspace(t, workspace)

	root, err := commandOutputRoot("reports/output.json")
	if err != nil {
		t.Fatalf("command output root: %v", err)
	}
	if root != canonicalWorkspace {
		t.Fatalf("expected workspace root %q, got %q", canonicalWorkspace, root)
	}
}

func TestPersistCommandOutputBypassesFileWritesForEmptyAndDash(t *testing.T) {
	for _, outputPath := range []string{"   ", " - "} {
		status, err := persistCommandOutput("formatted output", outputPath, "dashboard report")
		if err != nil {
			t.Fatalf("persist command output %q: %v", outputPath, err)
		}
		if status != "formatted output" {
			t.Fatalf("expected passthrough output for %q, got %q", outputPath, status)
		}
	}
}

func TestPersistCommandOutputRejectsTrailingSeparator(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)

	existingFile := filepath.Join(workspace, "existing-file")
	if err := os.WriteFile(existingFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write existing file: %v", err)
	}

	for _, outputPath := range []string{"reports/", "existing-file/", "reports/.", "existing-file/."} {
		_, err := persistCommandOutput("{}", outputPath, "dashboard report")
		if err == nil || !strings.Contains(err.Error(), "output path must name a file") {
			t.Fatalf("expected directory-style output rejection for %q, got %v", outputPath, err)
		}
	}

	data, err := os.ReadFile(existingFile)
	if err != nil {
		t.Fatalf("read existing file: %v", err)
	}
	if string(data) != "keep" {
		t.Fatalf("expected existing file to remain unchanged, got %q", string(data))
	}
}

func TestCommandOutputRootPropagatesOutputPathResolutionError(t *testing.T) {
	withUnreadableWorkingDirectory(t, func() {
		_, err := commandOutputRoot("report.json")
		if err == nil || !strings.Contains(err.Error(), "resolve output path") {
			t.Fatalf("expected output path resolution failure, got %v", err)
		}
	})
}

func TestCommandOutputRootAllowsAbsolutePathWhenWorkspaceLookupFails(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "reports", "output.json")
	withUnreadableWorkingDirectory(t, func() {
		root, err := commandOutputRoot(outputPath)
		if err != nil {
			t.Fatalf("command output root: %v", err)
		}
		wantRoot := filepath.Dir(filepath.Dir(outputPath))
		if root != wantRoot {
			t.Fatalf("expected fallback output root %q, got %q", wantRoot, root)
		}
	})
}

func TestCommandOutputRootAllowsAbsolutePathWhenRelativeTrustedRootLookupFails(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "reports", "output.json")
	withRemovedWorkingDirectory(t, func() {
		root, err := commandOutputRoot(outputPath, ".")
		if err != nil {
			t.Fatalf("command output root: %v", err)
		}
		wantRoot := filepath.Dir(filepath.Dir(outputPath))
		if root != wantRoot {
			t.Fatalf("expected fallback output root %q, got %q", wantRoot, root)
		}
	})
}

func TestCommandOutputRootPropagatesTrustedRootLookupError(t *testing.T) {
	assertTrustedRootLookupError(t, "trusted root lookup failure", func(outputPath, trustedRoot string) error {
		_, err := commandOutputRoot(outputPath, trustedRoot)
		return err
	})
}

func TestCommandOutputRootUsesTrustedRoot(t *testing.T) {
	trustedRoot := t.TempDir()

	root, err := commandOutputRoot(filepath.Join(trustedRoot, "reports", "output.json"), trustedRoot)
	if err != nil {
		t.Fatalf("command output root: %v", err)
	}
	if root != trustedRoot {
		t.Fatalf("expected trusted root %q, got %q", trustedRoot, root)
	}
}

func TestPersistDashboardOutputUsesDashboardLabel(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)

	status, err := persistDashboardOutput("{}", "report.json")
	if err != nil {
		t.Fatalf("persist dashboard output: %v", err)
	}
	if status != "dashboard report written to report.json" {
		t.Fatalf("unexpected status: %q", status)
	}
}

func TestPersistCommandOutputAllowsAbsoluteExternalPathWhenWorkingDirectoryRemoved(t *testing.T) {
	assertPersistCommandOutputWritesAbsolutePath(t, withRemovedWorkingDirectory)
}

func TestPersistCommandOutputAllowsAbsoluteExternalPathWhenWorkingDirectoryUnreadable(t *testing.T) {
	assertPersistCommandOutputWritesAbsolutePath(t, withUnreadableWorkingDirectory)
}

func TestPersistCommandOutputPropagatesDirectoryTargetError(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)
	if err := os.MkdirAll(filepath.Join(workspace, "reports"), 0o755); err != nil {
		t.Fatalf("mkdir reports: %v", err)
	}

	_, err := persistCommandOutput("{}", "reports", "dashboard report")
	if err == nil {
		t.Fatal("expected directory target error")
	}
}

func TestPersistCommandOutputPropagatesParentCreationError(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)
	if err := os.WriteFile(filepath.Join(workspace, "reports"), []byte("block"), 0o600); err != nil {
		t.Fatalf("write blocking file: %v", err)
	}

	_, err := persistCommandOutput("{}", filepath.Join("reports", "output.json"), "dashboard report")
	if err == nil {
		t.Fatal("expected parent creation error")
	}
}

func TestOpenCommandOutputDestinationPropagatesOpenRootError(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)
	expectedErr := errors.New("open pinned root failure")
	originalOpen := openCommandOutputWriteRootFn
	openCommandOutputWriteRootFn = func(string) (*safeio.WriteRoot, error) {
		return nil, expectedErr
	}
	t.Cleanup(func() {
		openCommandOutputWriteRootFn = originalOpen
	})

	_, err := openCommandOutputDestination("report.json")
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected pinned root open error, got %v", err)
	}
}

func TestCommandOutputRootAbsolutePathUsesExistingParentOutsideWorkspace(t *testing.T) {
	outputRoot := filepath.Join(t.TempDir(), "reports")
	if err := os.MkdirAll(outputRoot, 0o755); err != nil {
		t.Fatalf("mkdir output root: %v", err)
	}

	root, err := commandOutputRoot(filepath.Join(outputRoot, "output.json"))
	if err != nil {
		t.Fatalf("command output root: %v", err)
	}
	if root != outputRoot {
		t.Fatalf("expected absolute output root %q, got %q", outputRoot, root)
	}
}

func TestPersistCommandOutputRejectsAbsolutePathWithLexicalAncestorSymlink(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)

	base := filepath.Join(t.TempDir(), "base")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(filepath.Join(outside, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir outside nested: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "link")); err != nil {
		t.Fatalf("create escaping symlink: %v", err)
	}

	outputPath := filepath.Join(base, "link", "nested", "output.json")
	_, err := persistCommandOutput("{}", outputPath, "dashboard report")
	if err == nil || !strings.Contains(err.Error(), "output root contains symlink") {
		t.Fatalf("expected lexical ancestor symlink rejection, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "nested", "output.json")); !os.IsNotExist(statErr) {
		t.Fatalf("expected outside output to remain absent, got err=%v", statErr)
	}
}

func TestRejectLexicalOutputRootSymlinksAllowsRegularExistingPath(t *testing.T) {
	existingRoot := filepath.Join(t.TempDir(), "base", "nested")
	if err := os.MkdirAll(existingRoot, 0o755); err != nil {
		t.Fatalf("mkdir existing root: %v", err)
	}

	if err := rejectLexicalOutputRootSymlinks(existingRoot); err != nil {
		t.Fatalf("reject lexical output root symlinks: %v", err)
	}
}

func TestRejectLexicalOutputRootPathRejectsDisappearedPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "disappeared")

	err := rejectLexicalOutputRootPath(missing)
	if !os.IsNotExist(err) {
		t.Fatalf("expected missing output root error, got %v", err)
	}
}

func TestRejectLexicalOutputRootSymlinksAllowsKnownDarwinAliasRoot(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("known system alias roots only apply on darwin")
	}

	if err := rejectLexicalOutputRootSymlinks("/tmp"); err != nil {
		t.Fatalf("reject lexical output root symlinks: %v", err)
	}
}

func TestCommandOutputRootAllowsRelativeParentOutsideWorkspace(t *testing.T) {
	workspaceParent := t.TempDir()
	workspace := filepath.Join(workspaceParent, "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	chdirCanonicalWorkspace(t, workspace)

	outputPath := filepath.Join("..", "reports", "output.json")
	status, err := persistCommandOutput("{}", outputPath, "dashboard report")
	if err != nil {
		t.Fatalf("persist command output: %v", err)
	}
	if status != "dashboard report written to "+outputPath {
		t.Fatalf("unexpected status: %q", status)
	}

	outputAbs := filepath.Join(workspaceParent, "reports", "output.json")
	data, err := os.ReadFile(outputAbs)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(data) != "{}" {
		t.Fatalf("unexpected output content: %q", string(data))
	}
}

func TestPersistCommandOutputRejectsRelativeParentSymlinkEscape(t *testing.T) {
	workspaceParent := t.TempDir()
	workspace := filepath.Join(workspaceParent, "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, "app"), 0o755); err != nil {
		t.Fatalf("mkdir workspace app: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(filepath.Join(outside, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir outside nested: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "reports")); err != nil {
		t.Fatalf("create reports symlink: %v", err)
	}
	chdirCanonicalWorkspace(t, filepath.Join(workspace, "app"))

	outputPath := filepath.Join("..", "reports", "nested", "output.json")
	_, err := persistCommandOutput("{}", outputPath, "dashboard report")
	if err == nil || !strings.Contains(err.Error(), "output root contains symlink") {
		t.Fatalf("expected parent-relative symlink rejection, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "nested", "output.json")); !os.IsNotExist(statErr) {
		t.Fatalf("expected outside output to remain absent, got err=%v", statErr)
	}
}

func TestPersistCommandOutputRejectsParentTraversalAfterSymlink(t *testing.T) {
	workspace := t.TempDir()
	externalRoot := t.TempDir()
	outside := filepath.Join(externalRoot, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "reports")); err != nil {
		t.Fatalf("create reports symlink: %v", err)
	}
	chdirCanonicalWorkspace(t, workspace)

	outputPath := strings.Join([]string{"reports", "..", "report.json"}, string(os.PathSeparator))
	_, err := persistCommandOutput("after", outputPath, "dashboard report")
	if err == nil || !strings.Contains(err.Error(), "parent traversal after path component") {
		t.Fatalf("expected ambiguous parent traversal rejection, got %v", err)
	}
	for _, path := range []string{filepath.Join(workspace, "report.json"), filepath.Join(externalRoot, "report.json")} {
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("expected %q to remain absent, got err=%v", path, statErr)
		}
	}
}

func TestCommandOutputRootAllowsKnownDarwinSystemAliasRoots(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("known system alias roots only apply on darwin")
	}

	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)

	outputPath := filepath.Join("/tmp", "lopper-command-output-root", t.Name(), "report.json")
	root, err := commandOutputRoot(outputPath)
	if err != nil {
		t.Fatalf("command output root: %v", err)
	}
	if root != "/tmp" {
		t.Fatalf("expected /tmp root, got %q", root)
	}
}

func TestCommandOutputRootAllowsRootLevelSystemAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("root-level directory symlink discovery is not stable on windows")
	}

	var aliasRoot string
	for _, candidate := range []string{"/etc", "/home", "/bin", "/sbin", "/lib", "/lib64"} {
		linkInfo, err := os.Lstat(candidate)
		if err != nil || linkInfo.Mode()&os.ModeSymlink == 0 {
			continue
		}
		targetInfo, err := os.Stat(candidate)
		if err == nil && targetInfo.IsDir() {
			aliasRoot = candidate
			break
		}
	}
	if aliasRoot == "" {
		t.Skip("no root-level system directory alias is available")
	}

	outputPath := filepath.Join(aliasRoot, "lopper-system-alias-test-missing", "report.json")
	root, err := commandOutputRoot(outputPath)
	if err != nil {
		t.Fatalf("command output root: %v", err)
	}
	if root != aliasRoot {
		t.Fatalf("expected system alias root %q, got %q", aliasRoot, root)
	}
}

func TestCommandOutputRootRejectsSymlinkBoundary(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(workspace, "reports")); err != nil {
		t.Fatalf("create reports symlink: %v", err)
	}

	_, err := commandOutputRoot(filepath.Join(workspace, "reports", "output.json"))
	if err == nil || !strings.Contains(err.Error(), "output root contains symlink") {
		t.Fatalf("expected symlink boundary rejection, got %v", err)
	}
}

func TestCommandOutputRootRejectsSymlinkBoundaryWhenTargetNestedExists(t *testing.T) {
	workspace := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(filepath.Join(outside, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir outside nested: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "reports")); err != nil {
		t.Fatalf("create reports symlink: %v", err)
	}
	canonicalWorkspace := chdirCanonicalWorkspace(t, workspace)

	_, err := commandOutputRoot(filepath.Join(canonicalWorkspace, "reports", "nested", "output.json"))
	if err == nil || !strings.Contains(err.Error(), "output root contains symlink") {
		t.Fatalf("expected nested symlink boundary rejection, got %v", err)
	}
}

func TestCommandOutputRootUsesWorkspaceBoundary(t *testing.T) {
	workspace := t.TempDir()
	canonicalWorkspace := chdirCanonicalWorkspace(t, workspace)
	outputPath := filepath.Join(canonicalWorkspace, "reports", "existing", "output.json")
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		t.Fatalf("mkdir output parent: %v", err)
	}

	root, err := commandOutputRoot(outputPath)
	if err != nil {
		t.Fatalf("command output root: %v", err)
	}
	if root != canonicalWorkspace {
		t.Fatalf("expected workspace root %q, got %q", canonicalWorkspace, root)
	}
}

func TestTrustedCommandOutputRootUsesWorkspaceAlias(t *testing.T) {
	workspace := t.TempDir()
	workspaceAlias := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(workspace, workspaceAlias); err != nil {
		t.Fatalf("create workspace alias: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, "reports"), 0o755); err != nil {
		t.Fatalf("mkdir reports: %v", err)
	}
	chdirCanonicalWorkspace(t, workspace)

	root, err := trustedCommandOutputRoot(filepath.Join(workspaceAlias, "reports", "output.json"))
	if err != nil {
		t.Fatalf("trusted command output root: %v", err)
	}
	if root != workspaceAlias {
		t.Fatalf("expected workspace alias root %q, got %q", workspaceAlias, root)
	}
}

func TestTrustedCommandOutputRootForRootsUsesFirstMatchingRoot(t *testing.T) {
	workspace := t.TempDir()
	outputPath := filepath.Join(workspace, "reports", "output.json")
	root, err := trustedCommandOutputRootForRoots(outputPath, "", filepath.Join(t.TempDir(), "other"), workspace)
	if err != nil {
		t.Fatalf("trusted command output root for roots: %v", err)
	}
	if root != workspace {
		t.Fatalf("expected matching trusted root %q, got %q", workspace, root)
	}
}

func TestTrustedCommandOutputRootForRootsReturnsEmptyWhenRootsDoNotMatch(t *testing.T) {
	root, err := trustedCommandOutputRootForRoots(filepath.Join(t.TempDir(), "reports", "output.json"), filepath.Join(t.TempDir(), "repo"))
	if err != nil {
		t.Fatalf("trusted command output root for roots: %v", err)
	}
	if root != "" {
		t.Fatalf("expected no trusted root, got %q", root)
	}
}

func TestTrustedCommandOutputRootForRootsSkipsInvalidNonMatchingRoot(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	writeBlockedFile(t, blocker)
	validRoot := t.TempDir()
	outputPath := filepath.Join(validRoot, "reports", "output.json")

	root, err := trustedCommandOutputRootForRoots(outputPath, filepath.Join(blocker, "repo"), validRoot)
	if err != nil {
		t.Fatalf("trusted command output root for roots: %v", err)
	}
	if root != validRoot {
		t.Fatalf("expected later valid trusted root %q, got %q", validRoot, root)
	}
}

func TestTrustedCommandOutputRootForRootsFailsClosedForInvalidMatchingRoot(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	writeBlockedFile(t, blocker)
	invalidRoot := filepath.Join(blocker, "repo")
	outputPath := filepath.Join(invalidRoot, "reports", "output.json")

	_, err := trustedCommandOutputRootForRoots(outputPath, invalidRoot, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "resolve trusted output workspace") {
		t.Fatalf("expected invalid matching trusted root to fail closed, got %v", err)
	}
}

func TestTrustedCommandOutputRootForRootIgnoresMissingRootOutsideOutputPath(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "reports", "output.json")
	root, err := trustedCommandOutputRootForRoot(outputPath, filepath.Join(t.TempDir(), "missing", "repo"))
	if err != nil {
		t.Fatalf("trusted command output root for missing root: %v", err)
	}
	if root != "" {
		t.Fatalf("expected no trusted root for missing path, got %q", root)
	}
}

func TestTrustedCommandOutputRootForRootIgnoresRelativeRootWhenLookupFailsForAbsoluteOutput(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "reports", "output.json")
	withRemovedWorkingDirectory(t, func() {
		root, err := trustedCommandOutputRootForRoot(outputPath, ".")
		if err != nil {
			t.Fatalf("trusted command output root for relative root: %v", err)
		}
		if root != "" {
			t.Fatalf("expected no trusted root when relative lookup fails, got %q", root)
		}
	})
}

func TestTrustedCommandOutputRootForRootRejectsFileRoot(t *testing.T) {
	rootFile := filepath.Join(t.TempDir(), "repo")
	if err := os.WriteFile(rootFile, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatalf("write root file: %v", err)
	}

	_, err := trustedCommandOutputRootForRoot(filepath.Join(rootFile, "reports", "output.json"), rootFile)
	if err == nil || !strings.Contains(err.Error(), "trusted output workspace is not a directory") {
		t.Fatalf("expected file-root rejection, got %v", err)
	}
}

func TestPersistCommandOutputAllowsTrustedRootAlias(t *testing.T) {
	workspace, trustedRootAlias := createWorkspaceAlias(t)
	outputPath := filepath.Join(trustedRootAlias, "reports", "report.json")

	status, err := persistCommandOutput("{}", outputPath, "dashboard report", trustedRootAlias)
	if err != nil {
		t.Fatalf("persist command output through trusted root alias: %v", err)
	}
	if status != "dashboard report written to "+outputPath {
		t.Fatalf("unexpected status: %q", status)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "reports", "report.json"))
	if err != nil {
		t.Fatalf("read output through trusted root alias: %v", err)
	}
	if string(data) != "{}" {
		t.Fatalf("unexpected output content: %q", string(data))
	}
}

func TestPersistCommandOutputRejectsTrustedRootWithSymlinkAncestor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink ancestor semantics are covered on Unix")
	}

	rootParent := t.TempDir()
	outside := t.TempDir()
	trustedRoot := filepath.Join(rootParent, "reports", "nested")
	outsideRoot := filepath.Join(outside, "nested")
	if err := os.MkdirAll(outsideRoot, 0o755); err != nil {
		t.Fatalf("mkdir outside root: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(rootParent, "reports")); err != nil {
		t.Fatalf("create trusted root ancestor symlink: %v", err)
	}

	for name, outputPath := range map[string]string{
		"lexical output":   filepath.Join(trustedRoot, "report-lexical.json"),
		"canonical output": filepath.Join(outsideRoot, "report-canonical.json"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := persistCommandOutput("after", outputPath, "dashboard report", trustedRoot)
			if err == nil || !strings.Contains(err.Error(), "trusted output workspace") {
				t.Fatalf("expected trusted root ancestor symlink rejection, got %v", err)
			}
		})
	}
	for _, name := range []string{"report-lexical.json", "report-canonical.json"} {
		if _, statErr := os.Stat(filepath.Join(outsideRoot, name)); !os.IsNotExist(statErr) {
			t.Fatalf("expected outside output %q to remain absent, got err=%v", name, statErr)
		}
	}
}

func TestPersistCommandOutputPinsTrustedRootAliasBeforeWrite(t *testing.T) {
	workspace, trustedRootAlias := createWorkspaceAlias(t)
	outside := t.TempDir()
	outsideTarget := filepath.Join(outside, "reports", "report.json")
	if err := os.MkdirAll(filepath.Dir(outsideTarget), 0o755); err != nil {
		t.Fatalf("mkdir outside reports: %v", err)
	}
	if err := os.WriteFile(outsideTarget, []byte("outside-before"), 0o600); err != nil {
		t.Fatalf("seed outside target: %v", err)
	}

	originalWrite := writeCommandOutputFileFn
	writeCommandOutputFileFn = func(root *safeio.WriteRoot, outputPath string, data []byte, perm, parentPerm os.FileMode) error {
		if err := os.Remove(trustedRootAlias); err != nil {
			return err
		}
		if err := os.Symlink(outside, trustedRootAlias); err != nil {
			return err
		}
		return originalWrite(root, outputPath, data, perm, parentPerm)
	}
	t.Cleanup(func() {
		writeCommandOutputFileFn = originalWrite
	})

	outputPath := filepath.Join(trustedRootAlias, "reports", "report.json")
	status, err := persistCommandOutput("workspace-after", outputPath, "dashboard report", trustedRootAlias)
	if err != nil {
		t.Fatalf("persist command output through retargeted alias: %v", err)
	}
	if status != "dashboard report written to "+outputPath {
		t.Fatalf("unexpected status: %q", status)
	}
	if got := readTextFile(t, filepath.Join(workspace, "reports", "report.json")); got != "workspace-after" {
		t.Fatalf("unexpected workspace output: %q", got)
	}
	if got := readTextFile(t, outsideTarget); got != "outside-before" {
		t.Fatalf("unexpected outside output: %q", got)
	}
}

func TestPersistCommandOutputPinsCanonicalRootBeforeAcceptedBoundaryRetarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory replacement semantics are covered on Unix")
	}

	rootParent := t.TempDir()
	workspace := filepath.Join(rootParent, "workspace")
	relocatedWorkspace := filepath.Join(rootParent, "workspace-relocated")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	workspaceAlias := filepath.Join(t.TempDir(), "workspace-alias")
	if err := os.Symlink(workspace, workspaceAlias); err != nil {
		t.Fatalf("create workspace alias: %v", err)
	}
	outside := t.TempDir()
	outsideTarget := filepath.Join(outside, "reports", "report.json")
	if err := os.MkdirAll(filepath.Dir(outsideTarget), 0o755); err != nil {
		t.Fatalf("mkdir outside reports: %v", err)
	}
	if err := os.WriteFile(outsideTarget, []byte("outside-before"), 0o600); err != nil {
		t.Fatalf("seed outside target: %v", err)
	}

	originalAccepted := commandOutputBoundaryAcceptedFn
	commandOutputBoundaryAcceptedFn = func() error {
		if err := os.Rename(workspace, relocatedWorkspace); err != nil {
			return err
		}
		return os.Symlink(outside, workspace)
	}
	t.Cleanup(func() {
		commandOutputBoundaryAcceptedFn = originalAccepted
	})

	outputPath := filepath.Join(workspaceAlias, "reports", "report.json")
	status, err := persistCommandOutput("workspace-after", outputPath, "dashboard report", workspaceAlias)
	if err != nil {
		t.Fatalf("persist through retargeted canonical root: %v", err)
	}
	if status != "dashboard report written to "+outputPath {
		t.Fatalf("unexpected status: %q", status)
	}
	if got := readTextFile(t, filepath.Join(relocatedWorkspace, "reports", "report.json")); got != "workspace-after" {
		t.Fatalf("unexpected pinned workspace output: %q", got)
	}
	if got := readTextFile(t, outsideTarget); got != "outside-before" {
		t.Fatalf("unexpected outside output: %q", got)
	}
}

func TestOpenCommandOutputDestinationClosesRootOnBoundaryError(t *testing.T) {
	workspace := t.TempDir()
	outputPath := filepath.Join(workspace, "report.json")
	boundaryErr := errors.New("boundary failure")
	originalOpen := openCommandOutputWriteRootFn
	originalAccepted := commandOutputBoundaryAcceptedFn
	var openedRoot *safeio.WriteRoot
	openCommandOutputWriteRootFn = func(rootPath string) (*safeio.WriteRoot, error) {
		root, err := safeio.OpenWriteRoot(rootPath)
		if err != nil {
			return nil, err
		}
		openedRoot = root
		return root, nil
	}
	commandOutputBoundaryAcceptedFn = func() error { return boundaryErr }
	t.Cleanup(func() {
		openCommandOutputWriteRootFn = originalOpen
		commandOutputBoundaryAcceptedFn = originalAccepted
	})

	destination, err := openCommandOutputDestination(outputPath, workspace)
	if destination.root != nil {
		if closeErr := destination.root.Close(); closeErr != nil {
			t.Fatalf("close unexpected destination root: %v", closeErr)
		}
		t.Fatal("expected destination root to remain nil")
	}
	if !errors.Is(err, boundaryErr) {
		t.Fatalf("expected boundary error, got %v", err)
	}
	if openedRoot == nil {
		t.Fatal("expected output root to be opened")
	}
	if _, rootErr := openedRoot.RootInfo(); rootErr == nil {
		t.Fatal("expected output root to be closed after boundary error")
	}
}

func TestOpenResolvedCommandOutputDestinationClosesRootOnIdentityError(t *testing.T) {
	workspace := t.TempDir()
	openedRoot, err := safeio.OpenWriteRoot(workspace)
	if err != nil {
		t.Fatalf("open write root: %v", err)
	}
	if err := openedRoot.Close(); err != nil {
		t.Fatalf("pre-close write root: %v", err)
	}

	destination, err := openResolvedCommandOutputDestination(commandOutputDestination{rootAbs: workspace}, func(rootPath string) (*safeio.WriteRoot, error) {
		if rootPath != workspace {
			t.Fatalf("unexpected root path: %q", rootPath)
		}
		return openedRoot, nil
	})
	if destination.root != nil {
		if closeErr := destination.root.Close(); closeErr != nil {
			t.Fatalf("close unexpected destination root: %v", closeErr)
		}
		t.Fatal("expected destination root to remain nil")
	}
	if err == nil {
		t.Fatal("expected root identity error")
	}
}

func TestTrustedCommandOutputRootIgnoresRelativeRootWhenCWDUnavailable(t *testing.T) {
	withRemovedWorkingDirectory(t, func() {
		root, err := trustedCommandOutputRootBoundaryForRoot(filepath.Join(string(os.PathSeparator), "output.json"), "relative-root")
		if err != nil {
			t.Fatalf("expected unavailable relative root to be ignored, got %v", err)
		}
		if root.path != "" || root.resolved != "" {
			t.Fatalf("expected empty trusted root, got %+v", root)
		}
	})
}

func TestTrustedCommandOutputRootReturnsErrorForRelativePathsWhenCWDUnavailable(t *testing.T) {
	withRemovedWorkingDirectory(t, func() {
		root, err := trustedCommandOutputRootBoundaryForRoot("relative-output.json", "relative-root")
		if root.path != "" || root.resolved != "" {
			t.Fatalf("expected empty trusted root, got %+v", root)
		}
		if err == nil {
			t.Fatal("expected trusted root resolution error")
		}
	})
}

func TestRejectSymlinkedPathPropagatesLookupError(t *testing.T) {
	root := t.TempDir()
	nonDirectory := filepath.Join(root, "file")
	if err := os.WriteFile(nonDirectory, []byte("file"), 0o600); err != nil {
		t.Fatalf("write non-directory path: %v", err)
	}
	target := filepath.Join(nonDirectory, "child", "output.json")

	err := rejectSymlinkedPath(root, target, "escape: %s", "symlink: %s")
	if err == nil {
		t.Fatal("expected lookup error below non-directory path")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("expected path lookup error, got %v", err)
	}
}

func TestPersistCommandOutputAllowsRelativeOutputFromSymlinkedWorkspace(t *testing.T) {
	workspace, workspaceAlias := createWorkspaceAlias(t)
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	t.Setenv("PWD", workspaceAlias)
	if err := os.Chdir(workspaceAlias); err != nil {
		t.Fatalf("chdir workspace alias: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})

	outputPath := filepath.Join("reports", "report.json")
	status, err := persistCommandOutput("{}", outputPath, "dashboard report", ".")
	if err != nil {
		t.Fatalf("persist relative command output from workspace alias: %v", err)
	}
	if status != "dashboard report written to "+outputPath {
		t.Fatalf("unexpected status: %q", status)
	}
	if got := readTextFile(t, filepath.Join(workspace, outputPath)); got != "{}" {
		t.Fatalf("unexpected aliased output: %q", got)
	}
}

func TestPersistCommandOutputResolvesParentRelativeOutputFromPhysicalWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("logical PWD symlink semantics are covered on Unix")
	}

	physicalParent := t.TempDir()
	workspace := filepath.Join(physicalParent, "app")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatalf("mkdir physical workspace: %v", err)
	}
	workspaceAlias := filepath.Join(t.TempDir(), "workspace-alias")
	if err := os.Symlink(workspace, workspaceAlias); err != nil {
		t.Fatalf("create workspace alias: %v", err)
	}
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	if err := os.Chdir(workspaceAlias); err != nil {
		t.Fatalf("chdir workspace alias: %v", err)
	}
	t.Setenv("PWD", workspaceAlias)
	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})

	outputPath := filepath.Join("..", "report.json")
	status, err := persistCommandOutput("{}", outputPath, "dashboard report", ".")
	if err != nil {
		t.Fatalf("persist parent-relative output from workspace alias: %v", err)
	}
	if status != "dashboard report written to "+outputPath {
		t.Fatalf("unexpected status: %q", status)
	}
	if got := readTextFile(t, filepath.Join(physicalParent, "report.json")); got != "{}" {
		t.Fatalf("unexpected physical parent output: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(workspaceAlias), "report.json")); !os.IsNotExist(statErr) {
		t.Fatalf("expected logical alias parent output to remain absent, got err=%v", statErr)
	}
}

func TestPersistCommandOutputRejectsSymlinkEscapeUnderTrustedRootAlias(t *testing.T) {
	workspace, trustedRootAlias := createWorkspaceAlias(t)
	outside := t.TempDir()
	outsideTarget := filepath.Join(outside, "report.json")
	if err := os.WriteFile(outsideTarget, []byte("before"), 0o600); err != nil {
		t.Fatalf("seed outside target: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "reports")); err != nil {
		t.Fatalf("create escaping output symlink: %v", err)
	}

	outputPath := filepath.Join(trustedRootAlias, "reports", "report.json")
	_, err := persistCommandOutput("after", outputPath, "dashboard report", trustedRootAlias)
	if err == nil || !strings.Contains(err.Error(), "output root contains symlink") {
		t.Fatalf("expected symlink escape rejection under trusted root alias, got %v", err)
	}
	data, readErr := os.ReadFile(outsideTarget)
	if readErr != nil {
		t.Fatalf("read outside target: %v", readErr)
	}
	if string(data) != "before" {
		t.Fatalf("expected outside target to remain unchanged, got %q", string(data))
	}
}

func TestTrustedCommandOutputRootForRootUsesAliasPath(t *testing.T) {
	_, workspaceAlias := createWorkspaceAlias(t)

	root, err := trustedCommandOutputRootForRoot(filepath.Join(workspaceAlias, "reports", "output.json"), workspaceAlias)
	if err != nil {
		t.Fatalf("trusted command output root for alias: %v", err)
	}
	if root != workspaceAlias {
		t.Fatalf("expected alias trusted root %q, got %q", workspaceAlias, root)
	}
}

func TestTrustedCommandOutputRootForRootUsesResolvedRootForRealPath(t *testing.T) {
	workspace, workspaceAlias := createWorkspaceAlias(t)

	root, err := trustedCommandOutputRootForRoot(filepath.Join(workspace, "reports", "output.json"), workspaceAlias)
	if err != nil {
		t.Fatalf("trusted command output root for real path: %v", err)
	}
	if root != workspace {
		t.Fatalf("expected resolved trusted root %q, got %q", workspace, root)
	}
}

func TestTrustedCommandOutputRootForRootsPropagatesRootError(t *testing.T) {
	assertTrustedRootLookupError(t, "trusted root resolution error", func(outputPath, trustedRoot string) error {
		_, err := trustedCommandOutputRootForRoots(outputPath, trustedRoot)
		return err
	})
}

func TestPersistCommandOutputAllowsNewDirectoriesThroughWorkspaceAlias(t *testing.T) {
	workspace := t.TempDir()
	workspaceAlias := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(workspace, workspaceAlias); err != nil {
		t.Fatalf("create workspace alias: %v", err)
	}
	chdirCanonicalWorkspace(t, workspace)

	outputPath := filepath.Join(workspaceAlias, "new", "report.json")
	status, err := persistCommandOutput("{}", outputPath, "dashboard report")
	if err != nil {
		t.Fatalf("persist command output: %v", err)
	}
	if status != "dashboard report written to "+outputPath {
		t.Fatalf("unexpected status: %q", status)
	}

	data, err := os.ReadFile(filepath.Join(workspace, "new", "report.json"))
	if err != nil {
		t.Fatalf("read aliased output: %v", err)
	}
	if string(data) != "{}" {
		t.Fatalf("unexpected aliased output content: %q", string(data))
	}
}

func TestTrustedCommandOutputRootUsesWorkspaceSubdirectoryAlias(t *testing.T) {
	workspace := t.TempDir()
	workspaceAlias := filepath.Join(t.TempDir(), "reports-alias")
	if err := os.MkdirAll(filepath.Join(workspace, "reports"), 0o755); err != nil {
		t.Fatalf("mkdir reports: %v", err)
	}
	if err := os.Symlink(filepath.Join(workspace, "reports"), workspaceAlias); err != nil {
		t.Fatalf("create reports alias: %v", err)
	}
	chdirCanonicalWorkspace(t, workspace)

	root, err := trustedCommandOutputRoot(filepath.Join(workspaceAlias, "nested", "output.json"))
	if err != nil {
		t.Fatalf("trusted command output root: %v", err)
	}
	if root != workspaceAlias {
		t.Fatalf("expected workspace subdirectory alias root %q, got %q", workspaceAlias, root)
	}
}

func TestTrustedCommandOutputRootUsesResolvedWorkspaceForRealPathWhenCwdIsAlias(t *testing.T) {
	workspace := t.TempDir()
	workspaceAlias := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(workspace, workspaceAlias); err != nil {
		t.Fatalf("create workspace alias: %v", err)
	}
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	if err := os.Chdir(workspaceAlias); err != nil {
		t.Fatalf("chdir workspace alias: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})
	t.Setenv("PWD", workspaceAlias)

	root, err := trustedCommandOutputRoot(filepath.Join(workspace, "reports", "output.json"))
	if err != nil {
		t.Fatalf("trusted command output root: %v", err)
	}
	if root != workspace {
		t.Fatalf("expected resolved workspace root %q, got %q", workspace, root)
	}
}

func TestTrustedCommandOutputRootPropagatesBrokenWorkspaceAliasError(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)

	brokenAlias := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), brokenAlias); err != nil {
		t.Fatalf("create broken alias: %v", err)
	}

	_, err := trustedCommandOutputRoot(filepath.Join(brokenAlias, "reports", "output.json"))
	if err == nil {
		t.Fatal("expected broken workspace alias lookup to fail")
	}
}

func TestTrustedCommandOutputRootReturnsEmptyOutsideWorkspace(t *testing.T) {
	workspace := t.TempDir()
	chdirCanonicalWorkspace(t, workspace)

	root, err := trustedCommandOutputRoot(filepath.Join(t.TempDir(), "reports", "output.json"))
	if err != nil {
		t.Fatalf("trusted command output root: %v", err)
	}
	if root != "" {
		t.Fatalf("expected no trusted workspace root, got %q", root)
	}
}

func TestTrustedCommandOutputRootReturnsWorkspaceForWorkspaceRootPath(t *testing.T) {
	workspace := t.TempDir()
	canonicalWorkspace := chdirCanonicalWorkspace(t, workspace)

	root, err := trustedCommandOutputRoot(canonicalWorkspace)
	if err != nil {
		t.Fatalf("trusted command output root: %v", err)
	}
	if root != canonicalWorkspace {
		t.Fatalf("expected trusted workspace root %q, got %q", canonicalWorkspace, root)
	}
}

func TestTrustedCommandOutputRootPropagatesWorkspaceLookupError(t *testing.T) {
	withUnreadableWorkingDirectory(t, func() {
		_, err := trustedCommandOutputRoot(filepath.Join(t.TempDir(), "reports", "output.json"))
		if err == nil || !strings.Contains(err.Error(), "resolve output workspace") {
			t.Fatalf("expected workspace lookup failure, got %v", err)
		}
	})
}

func TestCommandOutputRootRejectsFileBoundary(t *testing.T) {
	workspace := t.TempDir()
	blocker := filepath.Join(workspace, "reports")
	writeBlockedFile(t, blocker)

	_, err := commandOutputRoot(filepath.Join(blocker, "output.json"))
	if err == nil || !strings.Contains(err.Error(), "output root is not a directory") {
		t.Fatalf("expected file boundary rejection, got %v", err)
	}
}

func TestCommandOutputRootRejectsSymlinkBoundaryViaWorkspaceSubdirectoryAlias(t *testing.T) {
	workspace := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(filepath.Join(workspace, "reports"), 0o755); err != nil {
		t.Fatalf("mkdir reports: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir outside nested: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "reports", "link")); err != nil {
		t.Fatalf("create reports link symlink: %v", err)
	}
	reportsAlias := filepath.Join(t.TempDir(), "reports-alias")
	if err := os.Symlink(filepath.Join(workspace, "reports"), reportsAlias); err != nil {
		t.Fatalf("create reports alias: %v", err)
	}
	chdirCanonicalWorkspace(t, workspace)

	_, err := commandOutputRoot(filepath.Join(reportsAlias, "link", "nested", "output.json"))
	if err == nil || !strings.Contains(err.Error(), "output root contains symlink") {
		t.Fatalf("expected symlink boundary rejection via subdirectory alias, got %v", err)
	}
}

func TestCommandOutputRootPropagatesLookupError(t *testing.T) {
	workspace := t.TempDir()
	locked := filepath.Join(workspace, "locked")
	writeBlockedFile(t, locked)

	_, err := commandOutputRoot(filepath.Join(locked, "missing", "output.json"))
	if err == nil {
		t.Fatal("expected lookup error for inaccessible parent")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "lstat" || pathErr.Path != filepath.Join(locked, "missing") {
		t.Fatalf("expected propagated lstat path error for child under file, got %v", err)
	}
}

func TestInspectOutputRootPathPropagatesLookupError(t *testing.T) {
	workspace := t.TempDir()
	locked := filepath.Join(workspace, "locked")
	writeBlockedFile(t, locked)

	_, _, err := inspectOutputRootPath(filepath.Join(locked, "missing"), "output.json")
	if err == nil {
		t.Fatal("expected lookup error for child under file")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "lstat" || pathErr.Path != filepath.Join(locked, "missing") {
		t.Fatalf("expected propagated lstat path error for child under file, got %v", err)
	}
}

func TestPathWithinRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}

	within, err := dashboardPathWithinRoot(root, filepath.Join(root, "nested", "report.json"))
	if err != nil {
		t.Fatalf("dashboardPathWithinRoot within root: %v", err)
	}
	if !within {
		t.Fatal("expected nested path to remain within root")
	}

	within, err = dashboardPathWithinRoot(root, filepath.Join(filepath.Dir(root), "outside", "report.json"))
	if err != nil {
		t.Fatalf("dashboardPathWithinRoot outside root: %v", err)
	}
	if within {
		t.Fatal("expected sibling path to escape root")
	}
}

func TestPathWithinRootAllowsRootPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}

	within, err := dashboardPathWithinRoot(root, root)
	if err != nil {
		t.Fatalf("dashboardPathWithinRoot root path: %v", err)
	}
	if !within {
		t.Fatal("expected root path to remain within root")
	}
}

func TestPathWithinRootTreatsDifferentWindowsVolumesAsOutside(t *testing.T) {
	within, err := dashboardPathWithinRoot(`C:\repo`, `D:\reports\output.json`)
	if err != nil {
		t.Fatalf("pathWithinRoot different volumes: %v", err)
	}
	if within {
		t.Fatal("expected different-volume path to be treated as outside root")
	}
}

func TestPathVolumeNameFallsBackToWindowsDrivePrefix(t *testing.T) {
	if got := dashboardPathVolumeName(`D:\reports\output.json`); got != "d:" {
		t.Fatalf("expected windows drive prefix, got %q", got)
	}
	if got := dashboardPathVolumeName("/tmp/report.json"); got != "" {
		t.Fatalf("expected no volume for posix path, got %q", got)
	}
}

func TestFallbackCommandOutputRootPropagatesRelativeWorkspaceError(t *testing.T) {
	outputAbs := filepath.Join(t.TempDir(), "reports", "output.json")
	workspaceErr := errors.New("workspace lookup failed")

	_, err := fallbackCommandOutputRoot(outputAbs, filepath.Join("reports", "output.json"), workspaceErr)
	if !errors.Is(err, workspaceErr) {
		t.Fatalf("expected workspace lookup error, got %v", err)
	}
}

func TestValidateTrustedCommandOutputRootRejectsFile(t *testing.T) {
	rootFile := filepath.Join(t.TempDir(), "repo")
	if err := os.WriteFile(rootFile, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatalf("write root file: %v", err)
	}

	err := validateTrustedCommandOutputRoot(rootFile)
	if err == nil || !strings.Contains(err.Error(), "trusted output workspace is not a directory") {
		t.Fatalf("expected trusted root file rejection, got %v", err)
	}
}

func TestValidateTrustedCommandOutputRootRejectsMissingAndSymlinkRoots(t *testing.T) {
	missingRoot := filepath.Join(t.TempDir(), "missing")
	if err := validateTrustedCommandOutputRoot(missingRoot); err == nil || !strings.Contains(err.Error(), "resolve trusted output workspace") {
		t.Fatalf("expected missing trusted root rejection, got %v", err)
	}

	rootAlias := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(t.TempDir(), rootAlias); err != nil {
		t.Fatalf("create trusted root alias: %v", err)
	}
	if err := validateTrustedCommandOutputRoot(rootAlias); err == nil || !strings.Contains(err.Error(), "trusted output workspace is a symlink") {
		t.Fatalf("expected symlink trusted root rejection, got %v", err)
	}
}

func TestValidateTrustedCommandOutputRootRejectsSymlinkAncestor(t *testing.T) {
	canonicalParent := t.TempDir()
	if err := os.MkdirAll(filepath.Join(canonicalParent, "repo"), 0o755); err != nil {
		t.Fatalf("mkdir canonical repo: %v", err)
	}
	parentAlias := filepath.Join(t.TempDir(), "parent-alias")
	if err := os.Symlink(canonicalParent, parentAlias); err != nil {
		t.Fatalf("create parent alias: %v", err)
	}

	err := validateTrustedCommandOutputRoot(filepath.Join(parentAlias, "repo"))
	if err == nil || !strings.Contains(err.Error(), "validate trusted output workspace") {
		t.Fatalf("expected trusted root ancestor symlink rejection, got %v", err)
	}
}

func TestValidateTrustedCommandOutputRootBoundaryPropagatesLexicalLookupError(t *testing.T) {
	resolvedRoot := t.TempDir()
	missingRoot := filepath.Join(t.TempDir(), "missing")

	err := validateTrustedCommandOutputRootBoundary(missingRoot, resolvedRoot)
	if err == nil || !strings.Contains(err.Error(), "resolve trusted output workspace") {
		t.Fatalf("expected lexical trusted root lookup error, got %v", err)
	}
}

func TestHasDirectoryStyleOutputPath(t *testing.T) {
	if !hasTrailingOutputPathSeparator("reports/") {
		t.Fatal("expected trailing slash to be treated as a path separator")
	}
	if !hasDirectoryStyleOutputPath("reports/.") {
		t.Fatal("expected trailing dot path element to be rejected")
	}
	if !hasDirectoryStyleOutputPath("reports/..") {
		t.Fatal("expected trailing dotdot path element to be rejected")
	}
	if hasDirectoryStyleOutputPath(filepath.Join("reports", "out.json")) {
		t.Fatal("expected ordinary file path to remain valid")
	}
}

func TestIsRootLevelSystemAlias(t *testing.T) {
	if runtime.GOOS == "darwin" {
		for _, path := range []string{"/tmp", "/var"} {
			if !isRootLevelSystemAlias(path) {
				t.Fatalf("expected %q to be treated as a root-level system alias", path)
			}
		}
	}
	for _, path := range []string{"reports", filepath.Join(t.TempDir(), "reports")} {
		if isRootLevelSystemAlias(path) {
			t.Fatalf("expected %q not to be treated as a root-level system alias", path)
		}
	}
}

func TestResolveAliasedWorkspaceRootPropagatesBrokenAliasError(t *testing.T) {
	workspace := t.TempDir()
	brokenAlias := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), brokenAlias); err != nil {
		t.Fatalf("create broken alias: %v", err)
	}

	_, err := resolveAliasedWorkspaceRoot(filepath.Join(brokenAlias, "reports", "output.json"), workspace)
	if err == nil {
		t.Fatal("expected broken alias resolution to fail")
	}
}

func TestResolveAliasedWorkspaceRootPropagatesLookupError(t *testing.T) {
	workspace := t.TempDir()
	locked := filepath.Join(t.TempDir(), "locked")
	writeBlockedFile(t, locked)

	_, err := resolveAliasedWorkspaceRoot(filepath.Join(locked, "reports", "output.json"), workspace)
	if err == nil {
		t.Fatal("expected lookup error for child under file")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "lstat" || pathErr.Path != filepath.Join(locked, "reports") {
		t.Fatalf("expected propagated lstat path error for child under file, got %v", err)
	}
}

func TestResolveAliasedWorkspaceRootReturnsTopmostWorkspaceAlias(t *testing.T) {
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, "reports", "existing"), 0o755); err != nil {
		t.Fatalf("mkdir reports existing: %v", err)
	}
	resolvedWorkspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatalf("resolve workspace symlinks: %v", err)
	}
	reportsAlias := filepath.Join(t.TempDir(), "reports-alias")
	if err := os.Symlink(filepath.Join(workspace, "reports"), reportsAlias); err != nil {
		t.Fatalf("create reports alias: %v", err)
	}

	root, err := resolveAliasedWorkspaceRoot(filepath.Join(reportsAlias, "existing", "output.json"), resolvedWorkspace)
	if err != nil {
		t.Fatalf("resolve aliased workspace root: %v", err)
	}
	if root != reportsAlias {
		t.Fatalf("expected topmost workspace alias %q, got %q", reportsAlias, root)
	}
}

func withUnreadableWorkingDirectory(t *testing.T, fn func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("working directory permission errors are not stable on windows")
	}

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	workspace := t.TempDir()
	if err := os.Chdir(workspace); err != nil {
		t.Fatalf("chdir unreadable workspace: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
		if err := restoreWorkingDirectoryPermissions(workspace); err != nil {
			t.Errorf("restore workspace permissions: %v", err)
		}
	})
	if err := os.Chmod(workspace, 0); err != nil {
		t.Fatalf("chmod unreadable workspace: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		if err := os.Chmod(workspace, 0o755); err != nil {
			t.Fatalf("restore workspace permissions for removal: %v", err)
		}
		if err := os.RemoveAll(workspace); err != nil {
			t.Fatalf("remove unreadable workspace fallback: %v", err)
		}
	}

	fn()
}

func restoreWorkingDirectoryPermissions(workspace string) error {
	if err := os.Chmod(workspace, 0o755); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func withRemovedWorkingDirectory(t *testing.T, fn func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("removed working directory semantics are not stable on windows")
	}

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	workspace := t.TempDir()
	if err := os.Chdir(workspace); err != nil {
		t.Fatalf("chdir removed workspace: %v", err)
	}
	if err := os.RemoveAll(workspace); err != nil {
		t.Fatalf("remove workspace: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})

	fn()
}

func assertPersistCommandOutputWritesAbsolutePath(t *testing.T, withWorkspaceFailure func(*testing.T, func())) {
	t.Helper()

	outputPath := filepath.Join(t.TempDir(), "reports", "output.json")
	withWorkspaceFailure(t, func() {
		status, err := persistCommandOutput("{}", outputPath, "dashboard report")
		if err != nil {
			t.Fatalf("persist command output: %v", err)
		}
		if status != "dashboard report written to "+outputPath {
			t.Fatalf("unexpected status: %q", status)
		}
	})

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(data) != "{}" {
		t.Fatalf("unexpected output content: %q", string(data))
	}
}

func assertTrustedRootLookupError(t *testing.T, label string, lookup func(outputPath string, trustedRoot string) error) {
	t.Helper()

	root := t.TempDir()
	blocker := filepath.Join(root, "blocked")
	writeBlockedFile(t, blocker)
	trustedRoot := filepath.Join(blocker, "repo")

	err := lookup(filepath.Join(trustedRoot, "reports", "output.json"), trustedRoot)
	if err == nil || !strings.Contains(err.Error(), "resolve trusted output workspace") {
		t.Fatalf("expected %s, got %v", label, err)
	}
}

func createWorkspaceAlias(t *testing.T) (string, string) {
	t.Helper()

	workspace := t.TempDir()
	workspaceAlias := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(workspace, workspaceAlias); err != nil {
		t.Fatalf("create workspace alias: %v", err)
	}
	return workspace, workspaceAlias
}

func TestRestoreWorkingDirectoryPermissionsIgnoresRemovedDirectory(t *testing.T) {
	workspace := t.TempDir()
	if err := os.RemoveAll(workspace); err != nil {
		t.Fatalf("remove workspace: %v", err)
	}

	if err := restoreWorkingDirectoryPermissions(workspace); err != nil {
		t.Fatalf("restore working directory permissions: %v", err)
	}
}

func TestDashboardPathWithinRootRetainsRelError(t *testing.T) {
	root := t.TempDir()
	within, err := dashboardPathWithinRoot(root, "relative")
	if within || err == nil || !strings.HasPrefix(err.Error(), "compute relative dashboard path: ") {
		t.Fatalf("containment = %t, error = %v", within, err)
	}
	if dashboardPathWithinDir(root, "relative") {
		t.Fatal("checkout accepted an uncomparable path")
	}
}
