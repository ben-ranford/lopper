package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestReconstructTestMainUsesCommittedBenchmarkRegistrations(t *testing.T) {
	worktree := t.TempDir()
	testutil.RunGit(t, worktree, "init", "-q")
	testutil.MustWriteFile(t, filepath.Join(worktree, "go.mod"), "module example.org/reviewed\n\ngo 1.23\n")
	testFile := filepath.Join(worktree, "measure/read_test.go")
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	goBin, err = filepath.EvalSymlinks(goBin)
	if err != nil {
		t.Fatal(err)
	}
	goBytes, err := os.ReadFile(goBin)
	if err != nil {
		t.Fatal(err)
	}
	env := fixtureCommand(t, worktree, nil, goBin, "env", "-json", "GOVERSION", "GOHOSTOS", "GOOS", "GOARCH",
		"GOAMD64", "GOARM64", "GOEXPERIMENT", "GOTOOLDIR", "CGO_ENABLED", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS")
	inventory := initInventory{Package: fixturePackage}
	if err := json.Unmarshal(env, &inventory.Environment); err != nil {
		t.Fatal(err)
	}
	writeBenchmark := func(name string) {
		testutil.MustWriteFile(t, testFile, "package measure\nimport \"testing\"\nfunc "+name+"(b *testing.B) {}\n")
	}
	revision := func(name string) string {
		writeBenchmark(name)
		testutil.RunGit(t, worktree, "add", ".")
		testutil.RunGit(t, worktree, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", name)
		return strings.TrimSpace(testutil.GitOutput(t, worktree, "rev-parse", "HEAD"))
	}
	before, after := revision("BenchmarkBefore"), revision("BenchmarkAfter")
	writeBenchmark("BenchmarkInWorkingTree")
	testutil.MustWriteFile(t, filepath.Join(worktree, "measure/untracked_test.go"),
		"package measure\nimport \"testing\"\nfunc BenchmarkUntracked(b *testing.B) {}\n")

	input := sideInput{tree: worktree, goCommand: generatedGoCommand{bin: goBin, toolchain: "local", digest: sha256Digest(goBytes)}}
	for _, example := range []struct{ revision, expected string }{{before, "BenchmarkBefore"}, {after, "BenchmarkAfter"}} {
		input.revision = example.revision
		files, err := reconstructTestMain(t.Context(), input, inventory)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatal("Go did not generate any test main source")
		}
		for _, data := range files {
			if !bytes.Contains(data, []byte(example.expected)) ||
				bytes.Contains(data, []byte("BenchmarkInWorkingTree")) || bytes.Contains(data, []byte("BenchmarkUntracked")) {
				t.Fatalf("generated test main used the wrong benchmark registrations for %s", example.revision)
			}
		}
	}

	side := compilerSide{input: input, inventory: inventory}
	_, err = side.readGeneratedSource(t.Context(), "@generated/go/0099")
	wantEvidenceError(t, err, "no independently generated source")
	inventory.Environment["GOAMD64"] = "unexpected"
	_, err = reconstructTestMain(t.Context(), input, inventory)
	wantEvidenceError(t, err, "reconstructed Go environment differs")
	input.goCommand.digest = sha256Digest([]byte("another tool"))
	_, err = reconstructTestMain(t.Context(), input, inventory)
	wantEvidenceError(t, err, "selected Go executable differs from the protected fingerprint")
}

func TestRevisionSnapshotValidatesGitObjectStream(t *testing.T) {
	id := strings.Repeat("a", 40)
	for _, entry := range []struct{ tree, want string }{
		{"120000 blob " + id + " 2\tlink\x00", "unsupported Git tree entry"},
		{"100644 blob " + id + " 2\t../outside\x00", "invalid Git snapshot path"},
		{"100644 blob " + id + " 999999999\tlarge\x00", "revision snapshot exceeds supported size"},
	} {
		_, _, err := readSnapshotTree(entry.tree)
		wantEvidenceError(t, err, entry.want)
	}
	entry := "100644 blob " + id + " 2\tmeasure/data.txt\x00"
	blobs, ids, err := readSnapshotTree(entry)
	if err != nil || ids != id+"\n" {
		t.Fatalf("parse a regular Git object: %q %v", ids, err)
	}
	for _, tc := range []struct{ data, want string }{
		{id + " blob 1\n00\n", "unexpected Git blob framing"},
		{id + " blob 2\n00\ntrailing", "unexpected trailing Git snapshot bytes"},
	} {
		err := unpackSnapshot(blobs, []byte(tc.data), t.TempDir())
		wantEvidenceError(t, err, tc.want)
	}
	destination := t.TempDir()
	obj := []byte(id + " blob 2\n00\n")
	if err := unpackSnapshot(blobs, obj, destination); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(destination, "measure", "data.txt"))
	if err != nil || string(file) != "00" {
		t.Fatalf("Git object differs from the written snapshot: %q %v", file, err)
	}
	if err := unpackSnapshot(blobs, obj, destination); !errors.Is(err, os.ErrExist) {
		t.Fatalf("allowed an existing tree entry to be replaced: %v", err)
	}
}

func TestPrivateSnapshotCannotWriteOutsideItsRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "checkout")
	blob := snapshotBlob{name: filepath.Join("..", "outside.txt"), id: strings.Repeat("a", 40), size: 2}
	data := []byte(blob.id + " blob 2\n00\n")
	if err := unpackSnapshot([]snapshotBlob{blob}, data, root); err == nil {
		t.Fatal("snapshot writer wrote beyond its allocated root")
	}
	if _, err := os.Stat(filepath.Join(parent, "outside.txt")); !os.IsNotExist(err) {
		t.Fatalf("found an unexpected file outside the snapshot: %v", err)
	}
}

func TestBoundedCommandOutputChecksSubprocessPipe(t *testing.T) {
	tree := t.TempDir()
	gitVersion := func(limit int) ([]byte, error) {
		cmd := gitObjectCommand(t.Context(), tree, "--version")
		return boundedCommandOutput(cmd, limit)
	}
	got, err := gitVersion(128)
	if err != nil || !bytes.HasPrefix(got, []byte("git version ")) {
		t.Fatalf("could not read a small Git response: %q %v", got, err)
	}
	_, err = gitVersion(len(got) - 1)
	wantEvidenceError(t, err, "command output exceeded the supported size")
}

func TestGeneratedGoProcessRejectsMissingExecutableIdentity(t *testing.T) {
	_, err := newGeneratedGoProcess(t.Context(), "relative-go", sha256Digest([]byte("fixture")))
	wantEvidenceError(t, err, "validated Go executable is required")
	_, err = newGeneratedGoProcess(t.Context(), filepath.Join(t.TempDir(), "missing-go"), sha256Digest([]byte("fixture")))
	if err == nil {
		t.Fatal("constructed a process for a missing executable")
	}
}
