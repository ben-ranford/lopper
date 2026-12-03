package main

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/benchinit"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestAffectedImportersIncludeIndirectDependencies(t *testing.T) {
	side := &compilerSide{variants: map[string]packageRecord{
		"dep": {}, "left": {Imports: []string{"dep"}}, "right": {Imports: []string{"dep"}},
		"measure": {Imports: []string{"left", "right"}}, "measure.test": {Imports: []string{"measure"}},
		"unrelated": {},
	}}
	got, err := withAffectedImporters(side, "measure.test", []string{"dep"})
	if err != nil || !slices.Equal(got, []string{"dep", "left", "measure", "right"}) {
		t.Fatalf("affected packages = %v, error = %v", got, err)
	}
	side.variants["right"] = packageRecord{Imports: []string{"dep"}, Opaque: []string{"native"}}
	if _, err := withAffectedImporters(side, "measure.test", []string{"dep"}); err == nil {
		t.Fatal("accepted a changed dependency of an opaque package")
	}
}

// The source of Cached is identical in the two commits. Only its dependency
// changes. The compiler now gives the variable a different initialization type.
func TestMoveProofChecksUnchangedImporterAgainstBothCompilerArchives(t *testing.T) {
	const dependency = "example.org/reviewed/dep"
	base := t.TempDir()
	testutil.RunGit(t, base, "init", "-q")
	testutil.MustWriteFile(t, filepath.Join(base, "go.mod"), "module example.org/reviewed\n\ngo 1.23\n")
	testutil.MustWriteFile(t, filepath.Join(base, "dep/value.go"), "package dep\nconst Value int32 = 7\nvar Reference = 11\n")
	testutil.MustWriteFile(t, filepath.Join(base, "measure/cached.go"), "package measure\nimport \""+dependency+"\"\nvar Cached = dep.Value\n")
	testutil.MustWriteFile(t, filepath.Join(base, "measure/read_test.go"), "package measure\nimport \"testing\"\nfunc BenchmarkRead(b *testing.B) { for b.Loop() { _ = Cached } }\n")
	commit := func(tree string) {
		testutil.RunGit(t, tree, "add", ".")
		testutil.RunGit(t, tree, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "fixture")
	}
	commit(base)
	head := filepath.Join(t.TempDir(), "head")
	testutil.RunGit(t, base, "worktree", "add", "--detach", head)
	testutil.MustWriteFile(t, filepath.Join(head, "dep/value.go"), "package dep\nconst Value int64 = 7\nvar Reference = 11\n")
	commit(head)

	dir := t.TempDir()
	selector := buildFixtureSelector(t, dir)
	reference := benchinit.Symbol{Package: dependency, Name: "Reference"}
	plan := movePlan{Package: fixturePackage, Selection: fixtureSelection,
		Initializers: []benchinit.Pair{{Before: reference, After: reference}},
		BaseChanged:  []string{dependency}, HeadChanged: []string{dependency}}
	load := func(role, tree string) *compilerSide {
		fingerprint := sha256Digest([]byte("fixture compiler"))
		input, _ := fixtureSideFlags(t, selector, fingerprint, dir, role, tree)
		input.goCommand.digest = fingerprint
		side, err := loadSide(t.Context(), &input, plan)
		if err != nil {
			t.Fatal(err)
		}
		return side
	}
	before, after := load("base", base), load("head", head)
	if _, err := proveMoveContext(t.Context(), plan, "fixture", before, after); err == nil || !strings.Contains(err.Error(), "changed package inventory differs") {
		t.Fatalf("plan omitted the unchanged importer: %v", err)
	}
	variant := fixturePackage + " [" + fixturePackage + ".test]"
	plan.BaseChanged = append(plan.BaseChanged, variant)
	plan.HeadChanged = append(plan.HeadChanged, variant)
	cached := benchinit.Symbol{Package: fixturePackage, Name: "Cached"}
	plan.Initializers = append(plan.Initializers, benchinit.Pair{Before: cached, After: cached})
	if _, err := proveMoveContext(t.Context(), plan, "fixture", before, after); !errors.Is(err, benchinit.ErrHarnessChanged) {
		t.Fatalf("expected the compiler to find the changed type of Cached: %v", err)
	}
}
