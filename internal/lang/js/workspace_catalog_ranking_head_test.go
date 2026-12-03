package js

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
	"github.com/ben-ranford/lopper/internal/thresholds"
)

func TestBuildTopDependenciesNoResolvedDependencies(t *testing.T) {
	repo := t.TempDir()
	reports, warnings := buildTopDependencies(repo, ScanResult{}, 5, testTopDependencyOptions(t, repo, thresholds.Defaults().MinUsagePercentForRecommendations))
	if len(reports) != 0 {
		t.Fatalf("expected nil reports when no dependencies are discovered, got %#v", reports)
	}
	if len(warnings) != 0 {
		t.Fatalf("did not expect warnings from empty scan result, got %#v", warnings)
	}
}

func TestListDependenciesMissingAndBuiltinFiltering(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, testIndexJS), []byte(""), 0o600); err != nil {
		t.Fatalf("write index.js: %v", err)
	}
	scan := ScanResult{
		Files: []FileScan{
			{
				Path: testIndexJS,
				Imports: []ImportBinding{
					{Module: "left-pad", ExportName: "default", LocalName: "leftPad", Kind: ImportDefault},
					{Module: "node:fs", ExportName: "default", LocalName: "fs", Kind: ImportDefault},
				},
			},
		},
	}
	deps, roots, warnings := listDependencies(repo, scan, testWorkspaceCatalog(t, repo))
	if len(deps) != 0 {
		t.Fatalf("expected no existing dependencies, got %#v", deps)
	}
	if len(roots) != 0 {
		t.Fatalf("expected no dependency roots, got %#v", roots)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "dependency not found") {
		t.Fatalf("expected missing dependency warning, got %#v", warnings)
	}
}

func TestListDependenciesPreservesMissingWarningsAlongsideResolvedDependency(t *testing.T) {
	repo := t.TempDir()
	installedRoot := filepath.Join(repo, "apps", "installed")
	missingRoot := filepath.Join(repo, "apps", "missing")
	installedFile := filepath.Join(installedRoot, "src", testIndexJS)
	missingFile := filepath.Join(missingRoot, "src", testIndexJS)
	for _, sourcePath := range []string{installedFile, missingFile} {
		if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
			t.Fatalf("mkdir source: %v", err)
		}
		if err := os.WriteFile(sourcePath, []byte("import 'dep'\n"), 0o600); err != nil {
			t.Fatalf("write source: %v", err)
		}
	}
	if err := writeDependency(installedRoot, "dep", testModuleExportsStub); err != nil {
		t.Fatalf("write installed dependency: %v", err)
	}

	deps, roots, warnings := listDependencies(repo, ScanResult{Files: []FileScan{
		{Path: filepath.Join("apps", "installed", "src", testIndexJS), Imports: []ImportBinding{{Module: "dep"}}},
		{Path: filepath.Join("apps", "missing", "src", testIndexJS), Imports: []ImportBinding{{Module: "dep"}}},
	}}, testWorkspaceCatalog(t, repo))
	if !slices.Equal(deps, []string{"dep"}) {
		t.Fatalf("expected installed dependency, got %#v", deps)
	}
	if roots["dep"] != filepath.Join(installedRoot, "node_modules", "dep") {
		t.Fatalf("unexpected dependency root: %#v", roots)
	}
	if !slices.Contains(warnings, "dependency not found in node_modules: dep") {
		t.Fatalf("expected missing dependency warning, got %#v", warnings)
	}
}

func TestListDependenciesNestedWorkspaceNodeModules(t *testing.T) {
	repo := t.TempDir()
	appDir := filepath.Join(repo, "apps", "api")
	assertWorkspaceExpressRoot(t, repo, appDir, appDir)
}

func TestListDependenciesHoistedNodeModulesFromWorkspace(t *testing.T) {
	repo := t.TempDir()
	appDir := filepath.Join(repo, "apps", "api")
	assertWorkspaceExpressRoot(t, repo, appDir, repo)
}

func assertWorkspaceExpressRoot(t *testing.T, repo, appDir, installRoot string) {
	t.Helper()
	srcFile := filepath.Join(appDir, "src", testIndexJS)
	if err := os.MkdirAll(filepath.Dir(srcFile), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(srcFile, []byte(""), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	if err := writeDependency(installRoot, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write express dependency: %v", err)
	}

	scan := ScanResult{
		Files: []FileScan{
			{
				Path: filepath.Join("apps", "api", "src", testIndexJS),
				Imports: []ImportBinding{
					{Module: "express", ExportName: "default", LocalName: "express", Kind: ImportDefault},
				},
			},
		},
	}

	deps, roots, warnings := listDependencies(repo, scan, testWorkspaceCatalog(t, repo))
	if len(warnings) != 0 {
		t.Fatalf("expected no missing dependency warning, got %#v", warnings)
	}
	if len(deps) != 1 || deps[0] != "express" {
		t.Fatalf("expected express dependency, got %#v", deps)
	}
	if got := roots["express"]; got != filepath.Join(installRoot, "node_modules", "express") {
		t.Fatalf("unexpected resolved dependency root: %q", got)
	}
}

func TestListDependenciesWarnsWhenDependencyHasMultipleRoots(t *testing.T) {
	repo := t.TempDir()
	apiDir := filepath.Join(repo, "apps", "api")
	webDir := filepath.Join(repo, "apps", "web")

	if err := writeDependency(apiDir, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write api express dependency: %v", err)
	}
	if err := writeDependency(webDir, "express", testModuleExportsStub); err != nil {
		t.Fatalf("write web express dependency: %v", err)
	}

	scan := ScanResult{
		Files: []FileScan{
			{
				Path: filepath.Join("apps", "api", "src", testIndexJS),
				Imports: []ImportBinding{
					{Module: "express", ExportName: "default", LocalName: "express", Kind: ImportDefault},
				},
			},
			{
				Path: filepath.Join("apps", "web", "src", testIndexJS),
				Imports: []ImportBinding{
					{Module: "express", ExportName: "default", LocalName: "express", Kind: ImportDefault},
				},
			},
		},
	}
	_, _, warnings := listDependencies(repo, scan, testWorkspaceCatalog(t, repo))
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "dependency resolves to multiple node_modules roots: express") {
		t.Fatalf("expected multi-root warning, got %#v", warnings)
	}
}

func TestListDependenciesPreservesWorkspaceManifestWarning(t *testing.T) {
	repo := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(repo, "package.json"), "{")
	deps, roots, warnings := listDependencies(repo, ScanResult{}, testWorkspaceCatalog(t, repo))
	if len(deps) != 0 || len(roots) != 0 {
		t.Fatalf("malformed manifest produced dependencies: %v %v", deps, roots)
	}
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "failed to parse workspace manifest package.json:") {
		t.Fatalf("workspace parse warning lost or duplicated: %v", warnings)
	}
}

func TestJSIncompleteScanDisablesTopNRemovalRanking(t *testing.T) {
	repo, _ := setupOversizedSourceRepo(t)
	result, err := ScanRepo(context.Background(), repo)
	if err != nil {
		t.Fatalf("expected oversized source to be skipped, got %v", err)
	}
	for _, dependency := range []string{"alpha", "beta"} {
		if err := writeDependency(repo, dependency, "export const value = 1\n"); err != nil {
			t.Fatalf("write %s dependency: %v", dependency, err)
		}
	}
	result.Files = []FileScan{{
		Path: "valid.js",
		Imports: []ImportBinding{
			{Module: "beta"},
			{Module: "alpha"},
		},
	}}

	topReports, topWarnings := buildTopDependencies(repo, result, 1, testTopDependencyOptions(t, repo, 1))
	if len(topReports) != 2 || topReports[0].Name != "alpha" || topReports[1].Name != "beta" {
		t.Fatalf("expected deterministic unranked reports from incomplete usage, got %#v", topReports)
	}
	for _, topReport := range topReports {
		if topReport.RemovalCandidate != nil {
			t.Fatalf("did not expect incomplete top-N report to be scored, got %#v", topReport)
		}
	}
	if !strings.Contains(strings.Join(topWarnings, "\n"), "top-N removal ranking disabled") {
		t.Fatalf("expected incomplete top-N warning, got %#v", topWarnings)
	}
}

func TestJSIncompleteDependencySurfaceDisablesTopNRemovalRanking(t *testing.T) {
	repo := t.TempDir()
	source := "import { broken } from \"alpha\"\nimport { used } from \"beta\"\nused()\n"
	if err := os.WriteFile(filepath.Join(repo, "index.js"), []byte(source), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	alphaRoot := filepath.Join(repo, "node_modules", "alpha")
	if err := os.MkdirAll(alphaRoot, 0o755); err != nil {
		t.Fatalf("mkdir alpha dependency: %v", err)
	}
	if err := os.WriteFile(filepath.Join(alphaRoot, "package.json"), []byte("{"), 0o644); err != nil {
		t.Fatalf("write malformed alpha package metadata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(alphaRoot, "index.js"), []byte("export const broken = 1\n"), 0o644); err != nil {
		t.Fatalf("write alpha entrypoint: %v", err)
	}
	if err := writeDependency(repo, "beta", "export const used = 1\n"); err != nil {
		t.Fatalf("write beta dependency: %v", err)
	}

	result, err := ScanRepo(context.Background(), repo)
	if err != nil {
		t.Fatalf("scan repo: %v", err)
	}
	topReports, topWarnings := buildTopDependencies(repo, result, 1, testTopDependencyOptions(t, repo, 1))
	if len(topReports) != 2 || topReports[0].Name != "alpha" || topReports[1].Name != "beta" {
		t.Fatalf("expected deterministic unranked reports from incomplete dependency coverage, got %#v", topReports)
	}
	if !topReports[0].UsageIncomplete {
		t.Fatalf("expected malformed alpha metadata to mark its report incomplete, got %#v", topReports[0])
	}
	for _, topReport := range topReports {
		if topReport.RemovalCandidate != nil {
			t.Fatalf("did not expect incomplete top-N report to be scored, got %#v", topReport)
		}
	}
	if !strings.Contains(strings.Join(topWarnings, "\n"), "top-N removal ranking disabled") {
		t.Fatalf("expected incomplete top-N warning, got %#v", topWarnings)
	}
}
