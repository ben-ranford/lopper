package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestReconstructTestMainRejectsUnavailableWorkload(t *testing.T) {
	tree := t.TempDir()
	testutil.RunGit(t, tree, "init", "-q")
	testutil.MustWriteFile(t, filepath.Join(tree, "go.mod"), "module example.org/reviewed\n\ngo 1.23\n")
	testutil.RunGit(t, tree, "add", "go.mod")
	testutil.RunGit(t, tree, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "module without benchmark")
	revision := strings.TrimSpace(testutil.GitOutput(t, tree, "rev-parse", "HEAD"))
	command, inventory := verifiedGoFixture(t, tree)

	for _, tc := range []struct {
		name, packagePath, revision, diagnostic string
	}{
		{"empty package", "", revision, "invalid benchmark package"},
		{"abbreviated revision", fixturePackage, revision[:12], "full Git object identity is required"},
		{"missing package", fixturePackage, revision, "list reconstructed test package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := sideInput{tree: tree, revision: tc.revision, goCommand: command}
			current := inventory
			current.Package = tc.packagePath
			files, err := reconstructTestMain(t.Context(), input, current)
			wantEvidenceError(t, err, tc.diagnostic)
			if files != nil {
				t.Fatal("unavailable workload supplied generated files")
			}
		})
	}
}

func verifiedGoFixture(t *testing.T, tree string) (generatedGoCommand, initInventory) {
	t.Helper()
	binary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	raw := fixtureCommand(t, tree, nil, binary, "env", "-json", "GOVERSION", "GOHOSTOS", "GOOS", "GOARCH",
		"GOAMD64", "GOARM64", "GOEXPERIMENT", "GOTOOLDIR", "CGO_ENABLED", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS")
	var env map[string]string
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	suffix := ""
	if env["GOHOSTOS"] == "windows" {
		suffix = ".exe"
	}
	fingerprint := func(name string) string {
		t.Helper()
		contents, err := os.ReadFile(filepath.Join(env["GOTOOLDIR"], name+suffix))
		if err != nil {
			t.Fatal(err)
		}
		return sha256Digest(contents)
	}
	return generatedGoCommand{bin: binary, toolchain: "local", digest: sha256Digest(data)}, initInventory{
		Package: fixturePackage, Environment: env, CompilerSHA256: fingerprint("compile"), LinkerSHA256: fingerprint("link"),
	}
}

func TestReconstructedGraphRequiresTestMainAndPrivateCacheFile(t *testing.T) {
	tree, cache := t.TempDir(), t.TempDir()
	outside := filepath.Join(tree, "other.go")
	testutil.MustWriteFile(t, outside, "package main\n")
	cacheDir := filepath.Join(cache, "generated-dir")
	if err := os.Mkdir(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	testMain := compilerPackage{ImportPath: fixturePackage + ".test", Name: "main", Dir: tree}
	for _, tc := range []struct {
		name, file, diagnostic string
	}{
		{"relative generated file", "generated.go", "outside the private Go cache"},
		{"non-cache input", outside, "outside the private Go cache"},
		{"missing cache file", filepath.Join(cache, "missing.go"), "outside the private Go cache"},
		{"cache entry is a directory", cacheDir, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := testMain
			root.GoFiles = []string{tc.file}
			graph, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			files, err := readReconstructedMain(graph, fixturePackage, tree, cache)
			if tc.diagnostic != "" {
				wantEvidenceError(t, err, tc.diagnostic)
			}
			if err == nil || files != nil {
				t.Fatalf("invalid compiler input supplied generated files: %v, %v", files, err)
			}
		})
	}
	_, err := readReconstructedMain([]byte("?"), fixturePackage, tree, cache)
	var syntaxError *json.SyntaxError
	if !errors.As(err, &syntaxError) {
		t.Fatalf("expected a graph decoding error, got %v", err)
	}
	ordinary := []byte(`{"ImportPath":"example.org/reviewed/measure","Name":"measure"}`)
	_, err = readReconstructedMain(ordinary, fixturePackage, tree, cache)
	wantEvidenceError(t, err, "go list did not generate the exact-revision test main")
}

func TestRevisionSnapshotRejectsMissingOrEmptyGitInput(t *testing.T) {
	repo := t.TempDir()
	testutil.RunGit(t, repo, "init", "-q")
	destination := filepath.Join(t.TempDir(), "snapshot")
	emptyTree := strings.TrimSpace(testutil.GitOutput(t, repo, "write-tree"))
	err := writeRevisionSnapshot(t.Context(), sideInput{tree: repo, revision: emptyTree}, destination)
	wantEvidenceError(t, err, "unsupported Git tree entry")
	err = writeRevisionSnapshot(t.Context(), sideInput{tree: repo, revision: strings.Repeat("a", len(emptyTree))}, destination)
	var gitFailure *exec.ExitError
	if !errors.As(err, &gitFailure) {
		t.Fatalf("expected Git to reject an absent object, got %v", err)
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("invalid Git input reached snapshot materialization: %v", err)
	}
}

func TestRevisionSnapshotRequiresDirectoryDestination(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "occupied")
	testutil.MustWriteFile(t, blocked, "existing file")
	if err := unpackSnapshot(nil, nil, blocked); err == nil {
		t.Fatal("the checkout destination was not a directory")
	}
}
