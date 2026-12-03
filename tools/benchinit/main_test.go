package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/benchinit"
)

func fixture(t *testing.T, name, data string) boundFile {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return boundFile{file, sha256Digest([]byte(data))}
}

func TestComparisonStatusSeparatesMismatchFromInvalidEvidence(t *testing.T) {
	reader, writer := io.Pipe()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if code := comparisonStatus(benchinit.ErrHarnessChanged, writer); code != 2 {
		t.Fatalf("unreportable mismatch returned status %d", code)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{
		{nil, 0},
		{fmt.Errorf("mapped value: %w", benchinit.ErrHarnessChanged), 3},
		{io.ErrUnexpectedEOF, 2},
	} {
		var output bytes.Buffer
		if got := comparisonStatus(tc.err, &output); got != tc.code || (output.Len() == 0) != (tc.err == nil) {
			t.Fatalf("comparisonStatus(%v) = %d, diagnostic %q", tc.err, got, output.String())
		}
	}
}

const harnessFixtureDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

const validTestMovementPlanJSON = `{"Schema":"benchmark-initializer-move-v1","Package":"fixture","Selection":"^BenchmarkExample$",
	"HarnessSources":{"Base":"` + harnessFixtureDigest + `","Head":"` + harnessFixtureDigest + `"},
	"Initializers":[{"Before":{"Package":"fixture","Name":"old"},"After":{"Package":"fixture","Name":"new"}}]}`

func TestReadPlanRejectsUnapprovedOrAmbiguousInput(t *testing.T) {
	const valid = validTestMovementPlanJSON
	for _, c := range []struct {
		name, contents, digest, want string
	}{
		{"valid", valid, "", ""},
		{"non-UTF-8 text", string([]byte{0xff}), "", "not valid UTF-8"},
		{"empty file", "", "", "EOF"},
		{"excess nesting", strings.Repeat("[", 34) + "0" + strings.Repeat("]", 34), "", "nesting limit"},
		{"invalid object key", "{false:1}", "", "movement plan:"},
		{"truncated object", "{", "", "movement plan:"},
		{"wrong digest", valid, sha256Digest([]byte("different")), "does not match"},
		{"unknown input", strings.Replace(valid, `"Package":"fixture",`, `"Revision":"mutable","Package":"fixture",`, 1), "", "unknown field"},
		{"duplicate top-level key", strings.Replace(valid, `"Package":"fixture",`, `"Package":"fixture","package":"other",`, 1), "", "duplicate movement plan key"},
		{"duplicate nested key", strings.Replace(valid, `"Name":"old"`, `"Name":"old","Name":"new"`, 1), "", "duplicate movement plan key"},
		{"non-ASCII folded key", strings.Replace(valid, `"Schema":`, `"ſchema":`, 1), "", "invalid or duplicate movement plan key"},
		{"invalid selector", strings.Replace(valid, `"^BenchmarkExample$"`, `"["`, 1), "", "invalid benchmark selection"},
		{"missing reviewed head sources", strings.Replace(valid, `,"Head":"`+harnessFixtureDigest+`"`, "", 1), "", "harness source digests are required"},
		{"trailing document", valid + "{} ", "", "trailing JSON data"},
	} {
		t.Run(c.name, func(t *testing.T) {
			input := fixture(t, "plan.json", c.contents)
			if c.digest != "" {
				input.digest = c.digest
			}
			_, err := readPlan(input)
			if c.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("wanted %q, got %v", c.want, err)
			}
		})
	}
}

func TestRunDoesNotEmitProofForInvalidPlan(t *testing.T) {
	file := fixture(t, "plan.json", "{}")
	var output bytes.Buffer
	if err := run([]string{"-plan", file.path, "-plan-sha256", file.digest}, &output, io.Discard); err == nil {
		t.Fatal("invalid plan produced no diagnostic")
	}
	if output.Len() != 0 {
		t.Fatalf("invalid plan emitted a proof: %s", &output)
	}
}

func TestReadExportBindsExactCompilerArchive(t *testing.T) {
	file := fixture(t, "package.a", "archive bytes")
	side := &compilerSide{
		graph:    map[string]compilerPackage{"dep": {Export: file.path}},
		variants: map[string]packageRecord{"dep": {ExportSHA256: file.digest}},
	}
	consumer := compilerPackage{ImportMap: map[string]string{"old/dep": "dep"}, Imports: []string{"dep"}}
	archive, err := side.readExport(consumer, "old/dep")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(archive)
	if err != nil || string(data) != "archive bytes" {
		t.Fatalf("unexpected compiler archive: %q %v", data, err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file.path, []byte("another archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := side.readExport(consumer, "old/dep"); err == nil || !strings.Contains(err.Error(), "export data changed") {
		t.Fatalf("expected changed export rejection, got %v", err)
	}
}

func TestReadSourceBindsGitObjectAndNotDirtyWorktree(t *testing.T) {
	ctx := context.Background()
	tree := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", tree}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	file := filepath.Join(tree, "fixture.go")
	const committed = "package fixture; var Number = 1\n"
	const dirty = "package fixture; var Number = 2\n"
	if err := os.WriteFile(file, []byte(committed), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "fixture.go")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "fixture")
	revision := git("rev-parse", "HEAD")
	if err := os.WriteFile(file, []byte(dirty), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyCheckout(ctx, tree, revision); err != nil {
		t.Fatal(err)
	}
	if err := verifyCheckout(ctx, tree, strings.Repeat("1", len(revision))); err == nil {
		t.Fatal("accepted an incorrect live checkout revision")
	}
	side := compilerSide{input: sideInput{tree: tree, revision: revision}}
	record := inputRecord{Kind: "go", Path: "fixture.go", SHA256: sha256Digest([]byte(committed))}
	got, err := side.readSource(ctx, compilerPackage{Dir: tree}, "fixture.go", record, "go", 0)
	if err != nil || string(got.Bytes) != committed {
		t.Fatalf("did not bind committed Go source: %q %v", got.Bytes, err)
	}
	record.SHA256 = sha256Digest([]byte(dirty))
	if _, err := side.readSource(ctx, compilerPackage{Dir: tree}, "fixture.go", record, "go", 0); err == nil ||
		!strings.Contains(err.Error(), "do not match") {
		t.Fatalf("dirty worktree source digest should fail: %v", err)
	}
}

func TestChangedPackageCoverageCannotOmitInitialization(t *testing.T) {
	before := &compilerSide{variants: map[string]packageRecord{
		"example": {Variant: "example", Inputs: []inputRecord{{Kind: "compiled-go", Path: "old.go"}}},
	}}
	after := &compilerSide{variants: map[string]packageRecord{
		"example":       {Variant: "example", Inputs: []inputRecord{{Kind: "compiled-go", Path: "new.go"}}},
		"example/moved": {Variant: "example/moved", Inputs: []inputRecord{{Kind: "compiled-go", Path: "new.go"}}},
	}}
	plan := movePlan{BaseChanged: []string{"example"}, HeadChanged: []string{"example"}}
	if _, _, err := changedPackages(before, after, "example.test", plan); err == nil ||
		!strings.Contains(err.Error(), "example/moved") {
		t.Fatalf("omitted changed package should fail: %v", err)
	}
	plan.HeadChanged = append(plan.HeadChanged, "example/moved")
	if _, _, err := changedPackages(before, after, "example.test", plan); err != nil {
		t.Fatal(err)
	}
	after.variants["foreign"] = packageRecord{Variant: "foreign", Opaque: []string{"native"}}
	if _, _, err := changedPackages(before, after, "example.test", plan); err == nil ||
		!strings.Contains(err.Error(), "changed opaque") {
		t.Fatalf("unverified opaque move should fail: %v", err)
	}
}

func TestChangedPackagesRequiresReviewedRemoval(t *testing.T) {
	const removed = "fixture/old"
	const generated = "fixture.test"
	before := &compilerSide{variants: map[string]packageRecord{
		generated: {Variant: generated, Imports: []string{removed}},
		removed:   {Variant: removed},
	}}
	after := &compilerSide{variants: map[string]packageRecord{generated: {Variant: generated}}}
	if _, _, err := changedPackages(before, after, generated, movePlan{}); err == nil ||
		!strings.Contains(err.Error(), "base=[fixture/old] head=[]") {
		t.Fatalf("unreviewed removal should appear in the base inventory: %v", err)
	}
	plan := movePlan{BaseChanged: []string{removed}}
	base, head, err := changedPackages(before, after, generated, plan)
	if err != nil || !sameSet(base, plan.BaseChanged) || len(head) != 0 {
		t.Fatalf("reviewed typed removal rejected: %v %v %v", base, head, err)
	}
	before.variants[removed] = packageRecord{Variant: removed, Opaque: []string{"native"}}
	if _, _, err := changedPackages(before, after, generated, plan); err == nil ||
		!strings.Contains(err.Error(), "unsupported changed opaque or native package "+removed) {
		t.Fatalf("opaque removal accepted despite incomplete evidence: %v", err)
	}
}

func TestChangedPackagesPreservesRetainedInitializationOrder(t *testing.T) {
	const root = "example.test"
	stable := packageRecord{Variant: "example/stable", ExportSHA256: "base-archive",
		Inputs: []inputRecord{{Kind: "compiled-go", Path: "stable.go", SHA256: "stable-source"}}}
	stableHead := stable
	stableHead.ExportSHA256 = "head-archive"
	opaque := packageRecord{Variant: "opaque", ExportSHA256: "opaque-archive", Opaque: []string{"toolchain"}}
	opaqueHead := opaque
	opaqueHead.ExportSHA256 = "different-opaque-archive"
	otherStable := packageRecord{Variant: "example/other"}
	otherOpaque := packageRecord{Variant: "opaque/other", Opaque: []string{"assembly"}}
	old := packageRecord{Variant: "example/old"}
	moved := packageRecord{Variant: "example/new"}
	generated := packageRecord{Variant: root, Imports: []string{old.Variant}, Inputs: []inputRecord{{Path: "base-generated.go"}}}
	generatedHead := packageRecord{Variant: root, Imports: []string{moved.Variant}, Inputs: []inputRecord{{Path: "head-generated.go"}}}

	side := func(packages ...packageRecord) *compilerSide {
		result := &compilerSide{inventory: initInventory{Packages: packages}, variants: make(map[string]packageRecord)}
		for _, pkg := range packages {
			result.variants[pkg.Variant] = pkg
		}
		return result
	}
	before := side(stable, otherStable, old, opaque, otherOpaque, generated)
	plan := movePlan{BaseChanged: []string{old.Variant}, HeadChanged: []string{moved.Variant}}
	for _, tc := range []struct {
		name string
		head *compilerSide
		want string
	}{
		{"mapped move with unchanged retained order", side(stableHead, otherStable, opaque, moved, otherOpaque, generatedHead), ""},
		{"source-stable order changed", side(otherStable, stableHead, opaque, moved, otherOpaque, generatedHead), "retained package initialization order differs"},
		{"opaque order changed", side(stableHead, otherStable, otherOpaque, moved, opaque, generatedHead), "retained package initialization order differs"},
		{"opaque crosses source-stable", side(stableHead, opaque, otherStable, moved, otherOpaque, generatedHead), "retained package initialization order differs"},
		{"opaque archive changed", side(stableHead, otherStable, opaqueHead, moved, otherOpaque, generatedHead), "changed opaque"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left, right, err := changedPackages(before, tc.head, root, plan)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("wanted %q, got %v", tc.want, err)
				}
				return
			}
			if err != nil || !sameSet(left, plan.BaseChanged) || !sameSet(right, plan.HeadChanged) {
				t.Fatalf("covered move rejected or changed: %v %v %v", left, right, err)
			}
		})
	}
}

func TestAliasTargetsMustBeCompared(t *testing.T) {
	before, after := benchinit.Symbol{Package: "fixture", Name: "left"}, benchinit.Symbol{Package: "fixture", Name: "right"}
	pairs := []benchinit.Pair{{Before: before, After: after}}
	sample := alias{Alias: benchinit.Symbol{Package: "fixture", Name: "facade"}, Target: before}
	if _, err := coveredSymbols(pairs, []alias{sample}, false); err == nil {
		t.Fatal("accepted a target absent from the head initializer mapping")
	}
	if got, err := coveredSymbols(pairs, []alias{sample}, true); err != nil || len(got) != 2 {
		t.Fatalf("lost coverage of paired initializer and alias: %v %v", got, err)
	}
}

func TestCallbackMappingsMustBeUsedOnce(t *testing.T) {
	move := benchinit.Pair{
		Before: benchinit.Symbol{Package: "fixture", Name: "old"},
		After:  benchinit.Symbol{Package: "fixture", Name: "new"},
	}
	callbacks := []benchinit.SourcePair{{Symbols: move}}
	retainedSymbol := benchinit.Symbol{Package: "fixture", Name: "retained"}
	retained := benchinit.Pair{Before: retainedSymbol, After: retainedSymbol}
	withRetained := []benchinit.SourcePair{{Symbols: move}, {Symbols: retained}}
	if err := verifySymbolMoves([]benchinit.Pair{move}, callbacks); err != nil {
		t.Fatal(err)
	}
	if err := verifySymbolMoves([]benchinit.Pair{retained, move}, withRetained); err != nil {
		t.Fatalf("explicit unchanged callback mapping was rejected: %v", err)
	}
	for _, c := range []struct {
		name, want string
		moves      []benchinit.Pair
		callbacks  []benchinit.SourcePair
	}{
		{"unused", "duplicate or unused", []benchinit.Pair{move}, nil},
		{"duplicate", "duplicate or unused", []benchinit.Pair{move, move}, callbacks},
		{"omitted", "omits 1 callback", nil, callbacks},
		{"unlisted unchanged callback", "omits 1 callback", []benchinit.Pair{move}, withRetained},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := verifySymbolMoves(c.moves, c.callbacks); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("wanted %q for unverifiable callback movement, got %v", c.want, err)
			}
		})
	}
}

func TestRunRejectsIncompleteInvocation(t *testing.T) {
	valid := fixture(t, "plan.json", validTestMovementPlanJSON)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"-unknown"}, "flag provided"},
		{"positional argument", []string{"unexpected"}, "unexpected positional"},
		{"missing plan", nil, "digest are required"},
		{"missing file", []string{"-plan", filepath.Join(t.TempDir(), "absent"), "-plan-sha256", valid.digest}, "movement plan:"},
		{"missing checkout", []string{"-plan", valid.path, "-plan-sha256", valid.digest}, "base compiler evidence:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			err := run(tc.args, &output, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) || output.Len() != 0 {
				t.Fatalf("error=%v, output=%s", err, output.String())
			}
		})
	}
}
