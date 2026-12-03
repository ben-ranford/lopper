package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/zip"
)

func TestReconstructionAuthenticatesOfflineModuleSources(t *testing.T) {
	const dependency = "example.org/library"
	const version = "v1.0.0"
	tree, source, cache := t.TempDir(), t.TempDir(), t.TempDir()
	archiveDir := filepath.Join(cache, "cache", "download", dependency, "@v")
	libMod := "module " + dependency + "\n\ngo 1.23\n"
	for name, contents := range map[string]string{
		filepath.Join(source, "go.mod"):            libMod,
		filepath.Join(source, "library.go"):        "package library\nconst Value = 4\n",
		filepath.Join(archiveDir, version+".mod"):  libMod,
		filepath.Join(archiveDir, version+".info"): `{"Version":"v1.0.0","Time":"2024-01-01T00:00:00Z"}`,
	} {
		testutil.MustWriteFile(t, name, contents)
	}
	archive := filepath.Join(archiveDir, version+".zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	err = zip.CreateFromDir(f, module.Version{Path: dependency, Version: version}, source)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("prepare module archive: %v, close: %v", err, closeErr)
	}
	archiveSum, err := dirhash.HashZip(archive, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	manifestSum, err := moduleFileSum(filepath.Join(source, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	records := []string{dependency + " " + version + " " + archiveSum, dependency + " " + version + "/go.mod " + manifestSum}
	sums := strings.Join(records, "\n") + "\n"
	testutil.RunGit(t, tree, "init", "-q")
	goMod := "module example.org/reviewed\n\ngo 1.23\n\nrequire " + dependency + " " + version + "\n"
	testutil.MustWriteFile(t, filepath.Join(tree, "go.mod"), goMod)
	testutil.MustWriteFile(t, filepath.Join(tree, "go.sum"), sums)
	testutil.MustWriteFile(t, filepath.Join(tree, "measure/read_test.go"), `package measure
import ("testing"; "example.org/library")
func BenchmarkRead(b *testing.B) { if library.Value != 4 { b.Fatal("value") } }
`)
	commit := func(message string) string {
		testutil.RunGit(t, tree, "add", ".")
		testutil.RunGit(t, tree, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", message)
		return strings.TrimSpace(testutil.GitOutput(t, tree, "rev-parse", "HEAD"))
	}
	command, inventory := verifiedGoFixture(t, tree)
	input := sideInput{tree: tree, revision: commit("module fixture"), goCommand: command}
	goEnv := filepath.Join(t.TempDir(), "goenv")
	testutil.MustWriteFile(t, goEnv, "GOMODCACHE="+cache+"\n")
	t.Setenv("GOENV", goEnv)
	t.Setenv("GOMODCACHE", "")
	t.Setenv("GOCACHEPROG", filepath.Join(tree, "unused-cache-helper"))
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	result, err := reconstructTestMain(t.Context(), input, inventory)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(records)
	got := slices.Clone(result.modules.Downloads)
	slices.Sort(got)
	if !slices.Equal(got, records) || result.modules.GoModSHA256 != sha256Digest([]byte(goMod)) ||
		result.modules.GoSumSHA256 != sha256Digest([]byte(sums)) || len(result.files) == 0 {
		t.Fatalf("incorrect module provenance: %+v", result.modules)
	}
	// Keep the positive control's cache. The next revision must supply its own
	// checksum even when the exact archive was available for the first one.
	testutil.MustWriteFile(t, filepath.Join(tree, "go.sum"), records[1]+"\n")
	input.revision = commit("omit archive checksum")
	if result, err := reconstructTestMain(t.Context(), input, inventory); err == nil || result != nil {
		t.Fatal("module without a committed archive checksum supplied a proof")
	}

	// A replacement inside the committed tree works without an archive cache.
	testutil.MustWriteFile(t, filepath.Join(tree, "go.mod"), goMod+"replace "+dependency+" => ./library\n")
	testutil.MustWriteFile(t, filepath.Join(tree, "library/go.mod"), libMod)
	testutil.MustWriteFile(t, filepath.Join(tree, "library/library.go"), "package library\nconst Value = 4\n")
	if err := os.Remove(filepath.Join(tree, "go.sum")); err != nil {
		t.Fatal(err)
	}
	input.revision = commit("use committed library")
	t.Setenv("GOMODCACHE", t.TempDir())
	result, err = reconstructTestMain(t.Context(), input, inventory)
	if err != nil || result == nil || len(result.modules.Downloads) != 0 || result.modules.GoSumSHA256 != "" || len(result.files) == 0 {
		t.Fatalf("committed module replacement: %v, %v", result, err)
	}
}

func TestModuleSourcesStayInRevision(t *testing.T) {
	for _, tc := range []struct {
		location string
		valid    bool
	}{{"./library", true}, {"../library", false}} {
		tree := t.TempDir()
		testutil.MustWriteFile(t, filepath.Join(tree, "go.mod"), fmt.Sprintf("module example.org/reviewed\n\nreplace example.org/library => %s\n", tc.location))
		input, err := revisionModules(tree)
		if (err == nil) != tc.valid {
			t.Fatalf("%q: %v", tc.location, err)
		}
		if tc.valid {
			provenance, err := input.verifyDownloads(t.TempDir())
			if err != nil || len(provenance.Downloads) != 0 || provenance.GoSumSHA256 != "" {
				t.Fatalf("dependency-free revision: %+v, %v", provenance, err)
			}
		}
	}
}
