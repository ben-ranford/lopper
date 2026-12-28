package js

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

type workspaceCatalogScenario struct {
	files          map[string]string
	installedDeps  []string
	wantDeps       []string
	wantAbsentDeps []string
	wantRootDeps   []string
}

func TestListDependenciesWorkspaceCatalogScenarios(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		scenario workspaceCatalogScenario
	}{
		{
			name: "includes pnpm workspace catalog declarations",
			scenario: workspaceCatalogScenario{
				files: map[string]string{
					jsPnpmWorkspaceFile: `packages:
  - packages/*
catalog:
  react: ^18.3.1
catalogs:
  tooling:
    typescript: ^5.6.3
`,
					testPackageJSONName: `{"name":"root","private":true}`,
					filepath.Join("packages", "web", testPackageJSONName): `{
  "name": "web",
  "dependencies": {
    "react": "catalog:"
  },
  "devDependencies": {
    "typescript": "catalog:tooling"
  }
}`,
				},
				installedDeps: []string{"react", "typescript"},
				wantDeps:      []string{"react", "typescript"},
				wantRootDeps:  []string{"react", "typescript"},
			},
		},
		{
			name: "includes yarn workspace catalog declarations",
			scenario: workspaceCatalogScenario{
				files: map[string]string{
					jsYarnRCFile: `catalog:
  eslint: ^9.5.0
catalogs:
  react18:
    react: ^18.3.1
`,
					testPackageJSONName: `{
  "name": "root",
  "private": true,
  "packageManager": "yarn@4.10.0",
  "workspaces": ["packages/*"]
}`,
					filepath.Join("packages", "app", testPackageJSONName): `{
  "name": "app",
  "dependencies": {
    "react": "catalog:react18"
  }
}`,
				},
				installedDeps: []string{"eslint", "react"},
				wantDeps:      []string{"eslint", "react"},
				wantRootDeps:  []string{"eslint", "react"},
			},
		},
		{
			name: "does not treat nested package json as workspace without patterns",
			scenario: workspaceCatalogScenario{
				files: map[string]string{
					jsYarnRCFile: `catalog:
  eslint: ^9.5.0
`,
					testPackageJSONName: `{
  "name": "root",
  "private": true,
  "packageManager": "yarn@4.10.0"
}`,
					filepath.Join("examples", "demo", testPackageJSONName): `{
  "name": "demo",
  "dependencies": {
    "react": "^18.3.1"
  }
}`,
				},
				installedDeps:  []string{"eslint", "react"},
				wantDeps:       []string{"eslint"},
				wantAbsentDeps: []string{"react"},
				wantRootDeps:   []string{"eslint"},
			},
		},
		{
			name: "ignores root manifest dependencies without workspace signals",
			scenario: workspaceCatalogScenario{
				files: map[string]string{
					testPackageJSONName: `{
  "name": "single-package",
  "dependencies": {
    "lodash": "^4.17.21"
  }
}`,
				},
				installedDeps:  []string{"lodash"},
				wantAbsentDeps: []string{"lodash"},
			},
		},
	}

	for _, testCase := range testCases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			repo := t.TempDir()
			writeWorkspaceCatalogFiles(t, repo, testCase.scenario.files)
			installWorkspaceCatalogDependencies(t, repo, testCase.scenario.installedDeps...)

			deps, roots, warnings := listDependencies(repo, ScanResult{}, testWorkspaceCatalog(t, repo))
			assertWorkspaceCatalogDependencies(t, deps, testCase.scenario.wantDeps, true)
			assertWorkspaceCatalogDependencies(t, deps, testCase.scenario.wantAbsentDeps, false)
			assertWorkspaceCatalogRoots(t, repo, roots, testCase.scenario.wantRootDeps)
			assertWorkspaceCatalogRootAbsence(t, roots, testCase.scenario.wantAbsentDeps)
			if len(warnings) != 0 {
				t.Fatalf("expected no warnings, got %#v", warnings)
			}
		})
	}
}

func TestLoadWorkspaceDependencyCatalogAggregatesManifestAndCatalogDeclarations(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{
		testPackageJSONName: `{
  "name": "root",
  "private": true,
  "workspaces": {
    "packages": ["packages/*"]
  },
  "dependencies": {
    "root-dep": "^1.0.0"
  },
  "peerDependencies": {
    "root-peer": "^2.0.0"
  }
}`,
		jsPnpmWorkspaceFile: `packages:
  - packages/*
catalog:
  pnpm-catalog: ^1.0.0
`,
		jsYarnRCFile: `catalogs:
  tools:
    yarn-catalog: ^2.0.0
`,
		filepath.Join("packages", "app", testPackageJSONName): `{
  "name": "app",
  "dependencies": {
    "leaf-dep": "^3.0.0"
  },
  "optionalDependencies": {
    "leaf-optional": "^4.0.0"
  }
}`,
	})

	catalog := testWorkspaceCatalog(t, repo)
	assertWorkspaceCatalogDeclarationKeys(t, catalog.declarations, "leaf-dep", "leaf-optional", "pnpm-catalog", "root-dep", "root-peer", "yarn-catalog")
	if len(catalog.warnings) != 0 {
		t.Fatalf("expected no warnings, got %#v", catalog.warnings)
	}
}

func TestDiscoverWorkspacePackageDirsHonorsExcludesAndSkipsNodeModules(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{
		filepath.Join("packages", "web", testPackageJSONName):    `{"name":"web"}`,
		filepath.Join("packages", "legacy", testPackageJSONName): `{"name":"legacy"}`,
		filepath.Join("node_modules", "skip", testPackageJSONName): `{
  "name": "skip"
}`,
	})

	dirs, warnings := testWorkspacePackageDirs(t, repo, []string{"packages/*", "!packages/legacy"})
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings, got %#v", warnings)
	}
	want := []string{filepath.Join(repo, "packages", "web")}
	if !slices.Equal(dirs, want) {
		t.Fatalf("unexpected workspace dirs: got %#v want %#v", dirs, want)
	}
}

func TestDiscoverWorkspacePackageDirsScopesWalkToWorkspaceRoots(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{
		filepath.Join("packages", "web", testPackageJSONName): `{"name":"web"}`,
		filepath.Join("vendor", "locked", testPackageJSONName): `{
  "name": "locked"
}`,
	})

	lockedDir := filepath.Join(repo, "vendor", "locked")
	if err := os.Chmod(lockedDir, 0); err != nil {
		t.Fatalf("chmod locked dir: %v", err)
	}
	defer func() {
		if err := os.Chmod(lockedDir, 0o755); err != nil {
			t.Fatalf("restore locked dir permissions: %v", err)
		}
	}()

	dirs, warnings := testWorkspacePackageDirs(t, repo, []string{"packages/*"})
	if len(warnings) != 0 {
		t.Fatalf("expected scoped walk to avoid unrelated warnings, got %#v", warnings)
	}
	want := []string{filepath.Join(repo, "packages", "web")}
	if !slices.Equal(dirs, want) {
		t.Fatalf("unexpected workspace dirs from scoped walk: got %#v want %#v", dirs, want)
	}
}

func TestDiscoverWorkspacePackageDirsInRootGuardsAndFiltering(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	rootManifestPath := filepath.Join(repo, testPackageJSONName)
	testutil.MustWriteFile(t, rootManifestPath, `{"name":"root"}`)
	writeWorkspaceCatalogFiles(t, repo, map[string]string{
		filepath.Join("packages", "web", testPackageJSONName):    `{"name":"web"}`,
		filepath.Join("packages", "legacy", testPackageJSONName): `{"name":"legacy"}`,
		filepath.Join("packages", "web", "README.md"):            "notes",
	})

	compiled, warnings := compileWorkspacePatterns([]string{"packages/web"})
	if len(warnings) != 0 {
		t.Fatalf("expected no compile warnings, got %#v", warnings)
	}

	_, invalidRootWarnings := testWorkspacePackageDirsInRoot(t, repo, rootManifestPath, string([]byte{0}), compiled)
	if len(invalidRootWarnings) != 1 || !strings.Contains(invalidRootWarnings[0], "unable to access workspace search root") {
		t.Fatalf("expected invalid search-root warning, got %#v", invalidRootWarnings)
	}

	notDirPath := filepath.Join(repo, "not-a-dir")
	testutil.MustWriteFile(t, notDirPath, "x")
	notDirDirs, notDirWarnings := testWorkspacePackageDirsInRoot(t, repo, rootManifestPath, notDirPath, compiled)
	if len(notDirDirs) != 0 || len(notDirWarnings) != 0 {
		t.Fatalf("expected file search root to be ignored without warnings, dirs=%#v warnings=%#v", notDirDirs, notDirWarnings)
	}

	dirs, rootWarnings := testWorkspacePackageDirsInRoot(t, repo, rootManifestPath, repo, compiled)
	if len(rootWarnings) != 0 {
		t.Fatalf("expected no root walk warnings, got %#v", rootWarnings)
	}
	if len(dirs) != 1 {
		t.Fatalf("expected one matched workspace dir, got %#v", dirs)
	}
	if _, ok := dirs[filepath.Join(repo, "packages", "web")]; !ok {
		t.Fatalf("expected matched workspace dir to include packages/web, got %#v", dirs)
	}

	outsideDir := t.TempDir()
	if matched, err := workspacePackageDirMatches(repo, outsideDir, compiled, newWorkspaceDiscoveryBudget(defaultWorkspaceCatalogLimits(), "", compiled)); err != nil || matched {
		t.Fatalf("expected outside dir to fail workspace package match")
	}
}

func TestWorkspaceSearchRootRequiresRepositoryContainment(t *testing.T) {
	repo := t.TempDir()
	emptyDir := t.TempDir()
	dirs, warnings := testWorkspacePackageDirsInRoot(t, repo, filepath.Join(repo, jsPackageFile), emptyDir, nil)
	if len(dirs) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0], "outside repository") {
		t.Fatalf("expected empty result and containment diagnostic, got %v and %v", dirs, warnings)
	}
}

func TestDiscoverWorkspacePackageDirsReportsWalkErrors(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	lockedDir := filepath.Join(repo, "packages", "locked")
	if err := os.MkdirAll(lockedDir, 0o755); err != nil {
		t.Fatalf("mkdir locked dir: %v", err)
	}
	testutil.MustWriteFile(t, filepath.Join(lockedDir, testPackageJSONName), `{"name":"locked"}`)
	if err := os.Chmod(lockedDir, 0); err != nil {
		t.Fatalf("chmod locked dir: %v", err)
	}
	defer func() {
		if err := os.Chmod(lockedDir, 0o755); err != nil {
			t.Fatalf("restore locked dir permissions: %v", err)
		}
	}()

	dirs, warnings := testWorkspacePackageDirs(t, repo, []string{"packages/*"})
	if len(dirs) != 0 {
		t.Fatalf("expected unreadable workspace directory to be skipped, got %#v", dirs)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "unable to scan workspace package manifests") {
		t.Fatalf("expected walk warning, got %#v", warnings)
	}
}

func TestWorkspacePathAndDedupeHelpers(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	insideDir := filepath.Join(repo, "packages", "web")
	if err := os.MkdirAll(insideDir, 0o755); err != nil {
		t.Fatalf("mkdir inside dir: %v", err)
	}
	rel, ok := workspaceRelativeDir(repo, insideDir)
	if !ok || rel != filepath.ToSlash(filepath.Join("packages", "web")) {
		t.Fatalf("unexpected relative dir: rel=%q ok=%v", rel, ok)
	}

	outsideDir := t.TempDir()
	if _, ok := workspaceRelativeDir(repo, outsideDir); ok {
		t.Fatalf("expected outside directory to be rejected")
	}
	if _, ok := workspaceRelativeDir(repo, "packages/web"); ok {
		t.Fatalf("expected relative path comparison against absolute root to fail")
	}

	displayInside := workspaceDisplayPath(repo, filepath.Join(insideDir, testPackageJSONName))
	if displayInside != filepath.Join("packages", "web", testPackageJSONName) {
		t.Fatalf("unexpected workspace display path: %q", displayInside)
	}
	if got := workspaceDisplayPath(repo, filepath.Join(outsideDir, testPackageJSONName)); got != testPackageJSONName {
		t.Fatalf("expected outside display path to fall back to basename, got %q", got)
	}

	warnings := dedupeWorkspaceWarnings([]string{"", "alpha", "alpha", "beta"})
	if !slices.Equal(warnings, []string{"alpha", "beta"}) {
		t.Fatalf("unexpected deduped warnings: %#v", warnings)
	}

	patterns := dedupeWorkspacePatterns([]string{"", "packages/*", "packages/*", " apps/* "})
	if !slices.Equal(patterns, []string{"packages/*", "apps/*"}) {
		t.Fatalf("unexpected deduped patterns: %#v", patterns)
	}

	catalog := testWorkspaceCatalog(t, "")
	if len(catalog.declarations) != 0 || len(catalog.warnings) != 0 {
		t.Fatalf("expected empty catalog for blank repo path, got %#v", catalog)
	}
}

func TestLoadWorkspaceDependencyCatalogKeepsWarningsWithoutWorkspaceSignals(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(repo, testPackageJSONName), "{")
	testutil.MustWriteFile(t, filepath.Join(repo, jsYarnRCFile), "catalog: [\n")

	catalog := testWorkspaceCatalog(t, repo)
	if len(catalog.declarations) != 0 {
		t.Fatalf("expected no declarations, got %#v", catalog.declarations)
	}
	if len(catalog.warnings) != 2 {
		t.Fatalf("expected parse warnings to be preserved, got %#v", catalog.warnings)
	}
}

func TestLoadWorkspaceDependencyCatalogCollectsWorkspaceWarnings(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{
		testPackageJSONName: `{
  "name": "root",
  "private": true,
  "workspaces": ["packages/*"]
}`,
		jsPnpmWorkspaceFile: "packages: [\n",
		filepath.Join("packages", "app", testPackageJSONName): `{
  "name": "app",
  "dependencies": {
    "react": "^18.3.1"
  }
}`,
		filepath.Join("packages", "broken", testPackageJSONName): "{",
	})

	catalog := testWorkspaceCatalog(t, repo)
	assertWorkspaceCatalogDeclarationKeys(t, catalog.declarations, "react")
	if len(catalog.warnings) != 2 {
		t.Fatalf("expected workspace manifest warnings to be preserved, got %#v", catalog.warnings)
	}
	joinedWarnings := strings.Join(catalog.warnings, "\n")
	if !strings.Contains(joinedWarnings, "failed to parse "+jsPnpmWorkspaceFile) {
		t.Fatalf("expected pnpm warning in %#v", catalog.warnings)
	}
	if !strings.Contains(joinedWarnings, filepath.Join("packages", "broken", testPackageJSONName)) {
		t.Fatalf("expected broken workspace manifest warning in %#v", catalog.warnings)
	}
}

func TestDiscoverWorkspacePackageDirsSkipsExcludedSearchRoots(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeWorkspaceCatalogFiles(t, repo, map[string]string{
		filepath.Join("packages", "app", testPackageJSONName):    `{"name":"app"}`,
		filepath.Join("vendor", "vendored", testPackageJSONName): `{"name":"vendored"}`,
		filepath.Join(".next", "generated", testPackageJSONName): `{"name":"generated"}`,
	})

	dirs, warnings := testWorkspacePackageDirs(t, repo, []string{"vendor/*", ".next/*", "packages/*"})
	if !slices.Equal(dirs, []string{filepath.Join(repo, "packages", "app")}) || len(warnings) != 0 {
		t.Fatalf("expected only the regular workspace package, got %v and warnings %v", dirs, warnings)
	}
}
