package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/benchinit"
	"github.com/ben-ranford/lopper/internal/testutil"
)

const (
	fixturePackage   = "example.org/reviewed/measure"
	fixtureSelection = "^(BenchmarkRead)$"
)

// Run the public comparator on two committed versions of a real benchmark. Both
// compiler graphs and their inventories come from the same Go toolchain used by
// the gate, including the generated test main and imported compiler archives.
func TestRunComparesReviewedPackageMove(t *testing.T) {
	base := t.TempDir()
	testutil.RunGit(t, base, "init", "-q")
	testutil.MustWriteFile(t, filepath.Join(base, "go.mod"), "module example.org/reviewed\n\ngo 1.23\n")
	testutil.MustWriteFile(t, filepath.Join(base, "callbacks/math.go"), "package callbacks\nfunc Triple(n int) int { return n * 3 }\n")
	testutil.MustWriteFile(t, filepath.Join(base, "measure/values.go"), "package measure\nimport \"example.org/reviewed/callbacks\"\nvar Values = []int{3, 5}\nvar Transforms = []func(int) int{twice, callbacks.Triple}\nfunc twice(n int) int { return n + n }\n")
	const benchmark = `package measure
import "testing"
func BenchmarkRead(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if Transforms[0](Values[0]) != 6 { b.Fatal("wrong value") }
	}
}
`
	const retainedTest = "func TestRetained(t *testing.T) { if Values[0] != 3 { t.Fatal(\"first value changed\") } }\n"
	const relocatedTest = "func TestRelocated(t *testing.T) { if Values[1] != 5 { t.Fatal(\"second value changed\") } }\n"
	testutil.MustWriteFile(t, filepath.Join(base, "measure/read_test.go"), benchmark+retainedTest+relocatedTest)
	commit := func(tree string) {
		testutil.RunGit(t, tree, "add", ".")
		testutil.RunGit(t, tree, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "fixture")
	}
	commit(base)
	head := filepath.Join(t.TempDir(), "head")
	testutil.RunGit(t, base, "worktree", "add", "--detach", head)
	testutil.MustWriteFile(t, filepath.Join(head, "values/values.go"), "package values\nimport \"example.org/reviewed/callbacks\"\nvar Values = []int{3, 5}\nvar Transforms = []func(int) int{twice, callbacks.Triple}\nfunc twice(n int) int { return 2 * n }\n")
	testutil.MustWriteFile(t, filepath.Join(head, "measure/values.go"), "package measure\nimport \"example.org/reviewed/values\"\nvar Values = values.Values\nvar Transforms = values.Transforms\n")
	testutil.MustWriteFile(t, filepath.Join(head, "measure/read_test.go"), benchmark+retainedTest)
	testutil.MustWriteFile(t, filepath.Join(head, "values/values_test.go"), "package values\nimport \"testing\"\n"+relocatedTest)
	commit(head)

	outputDir := t.TempDir()
	selector := buildFixtureSelector(t, outputDir)
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	goBin, err = filepath.EvalSymlinks(goBin)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Open(goBin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := binary.Close(); err != nil {
			t.Error(err)
		}
	})
	digest := sha256.New()
	if _, err := io.Copy(digest, binary); err != nil {
		t.Fatal(err)
	}
	fingerprint := fmt.Sprintf("sha256:%x", digest.Sum(nil))
	oldInput, baseFlags := fixtureSideFlags(t, selector, fingerprint, outputDir, "base", base)
	newInput, headFlags := fixtureSideFlags(t, selector, fingerprint, outputDir, "head", head)
	oldInput.goCommand = generatedGoCommand{bin: goBin, toolchain: "local", digest: fingerprint}
	newInput.goCommand = oldInput.goCommand
	flags := slices.Concat([]string{"-go-bin", goBin, "-go-bin-sha256", fingerprint, "-go-toolchain", "local"}, baseFlags, headFlags)
	variant := fixturePackage + " [" + fixturePackage + ".test]"
	harness := func(source string) string {
		return benchinit.HarnessSourcesDigest([]benchinit.HarnessSource{{
			Variant: variant, Kind: "test", Path: "read_test.go", SHA256: sha256Digest([]byte(source)),
		}})
	}
	old := benchinit.Symbol{Package: fixturePackage, Name: "Values"}
	moved := benchinit.Symbol{Package: "example.org/reviewed/values", Name: "Values"}
	pair := func(name string) benchinit.Pair {
		return benchinit.Pair{Before: benchinit.Symbol{Package: old.Package, Name: name}, After: benchinit.Symbol{Package: moved.Package, Name: name}}
	}
	transforms := pair("Transforms")
	triple := benchinit.Symbol{Package: "example.org/reviewed/callbacks", Name: "Triple"}
	plan := movePlan{Schema: planSchema, Package: fixturePackage, Selection: fixtureSelection,
		BaseChanged: []string{variant}, HeadChanged: []string{variant, moved.Package},
		Initializers: []benchinit.Pair{{Before: old, After: moved}, transforms}, Moves: []benchinit.Pair{pair("twice"), {Before: triple, After: triple}},
		HeadAliases:    []alias{{Alias: old, Target: moved}, {Alias: transforms.Before, Target: transforms.After}},
		HarnessSources: harnessSourceDigests{Base: harness(benchmark + retainedTest + relocatedTest), Head: harness(benchmark + retainedTest)},
	}
	compare := func(t *testing.T, plan movePlan) (bytes.Buffer, error) {
		t.Helper()
		data, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		file := fixture(t, "plan.json", string(data))
		var proof bytes.Buffer
		err = run(append([]string{"-plan", file.path, "-plan-sha256", file.digest}, flags...), &proof, io.Discard)
		return proof, err
	}
	output, err := compare(t, plan)
	if err != nil {
		t.Fatal(err)
	}
	var proof moveProof
	if err := json.Unmarshal(output.Bytes(), &proof); err != nil {
		t.Fatal(err)
	}
	if proof.BaseRevision == proof.HeadRevision ||
		proof.BaseRevision != strings.TrimSpace(testutil.GitOutput(t, base, "rev-parse", "HEAD")) ||
		proof.HeadRevision != strings.TrimSpace(testutil.GitOutput(t, head, "rev-parse", "HEAD")) ||
		len(proof.TypedInitializers.Initializers) != 2 || len(proof.HeadAliases) != 2 || proof.FunctionStorage == nil ||
		proof.HarnessSources != plan.HarnessSources || proof.HarnessSources.Base == proof.HarnessSources.Head {
		t.Fatalf("unexpected proof for the moved initializer: %+v", proof)
	}
	assertIncompleteMoveEvidence(t, plan, proof, oldInput, newInput)
	for _, tc := range []struct {
		name string
		edit func(*movePlan)
		want string
	}{
		{"omitted facade", func(p *movePlan) { p.HeadAliases = nil }, "uncovered"},
		{"unpaired base alias", func(p *movePlan) { p.BaseAliases = []alias{{Alias: old, Target: pair("missing").Before}} }, "lacks a paired initializer"},
		{"missing changed package", func(p *movePlan) { p.HeadChanged = []string{variant} }, "changed package inventory"},
		{"unknown old variable", func(p *movePlan) { p.Initializers[0].Before.Name = "Unknown" }, "base changed packages"},
		{"unused callback move", func(p *movePlan) { p.Moves = append(p.Moves, pair("unused")) }, "unused reviewed callback"},
		{"missing callback owner", func(p *movePlan) { p.Moves[0].Before.Package = "example.org/unlinked" }, "no linked package"},
		{"wrong facade target", func(p *movePlan) { p.HeadAliases[0].Target = transforms.After }, "alias"},
		{"unreviewed base harness", func(p *movePlan) { p.HarnessSources.Base = p.HarnessSources.Head }, "base reviewed harness source digest differs"},
		{"swapped initializer types", func(p *movePlan) {
			p.Initializers[0].After, p.Initializers[1].After = p.Initializers[1].After, p.Initializers[0].After
		}, "Values"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := plan
			candidate.Initializers = slices.Clone(plan.Initializers)
			candidate.Moves = slices.Clone(plan.Moves)
			candidate.HeadAliases = slices.Clone(plan.HeadAliases)
			tc.edit(&candidate)
			output, err := compare(t, candidate)
			if err == nil || !strings.Contains(err.Error(), tc.want) || output.Len() != 0 {
				t.Fatalf("invalid mapping returned %v, output %s", err, output.String())
			}
		})
	}

	t.Run("unrelated test body change", func(t *testing.T) {
		changed := strings.Replace(retainedTest, "first value changed", "incorrect first value", 1)
		testutil.MustWriteFile(t, filepath.Join(head, "measure/read_test.go"), benchmark+changed)
		commit(head)
		_, changedFlags := fixtureSideFlags(t, selector, fingerprint, t.TempDir(), "head", head)
		flags = slices.Concat([]string{"-go-bin", goBin, "-go-bin-sha256", fingerprint, "-go-toolchain", "local"}, baseFlags, changedFlags)
		output, err := compare(t, plan)
		if err == nil || !strings.Contains(err.Error(), "head reviewed harness source digest differs") || output.Len() != 0 {
			t.Fatalf("unreviewed test edit returned %v, output %s", err, output.String())
		}
	})
}

func assertMoveRequiresLinkedSources(t *testing.T, plan movePlan, planDigest string, before, after *compilerSide) {
	t.Helper()
	for _, side := range []string{"base", "head"} {
		left, right := *before, *after
		left.checked = make(map[string]*benchinit.Package)
		right.checked = make(map[string]*benchinit.Package)
		incomplete := &left
		if side == "head" {
			incomplete = &right
		}
		incomplete.graph = maps.Clone(incomplete.graph)
		pkg := incomplete.graph["runtime"]
		pkg.GoFiles = append(slices.Clone(pkg.GoFiles), "unrecorded.go")
		incomplete.graph["runtime"] = pkg
		result, err := proveMoveContext(t.Context(), plan, planDigest, &left, &right)
		wantEvidenceError(t, err, side+" linked sources: runtime: missing linked go source record")
		if result.Schema != "" {
			t.Fatalf("issued a move proof with incomplete %s runtime sources", side)
		}
	}
}

func assertIncompleteMoveEvidence(t *testing.T, plan movePlan, proof moveProof, oldInput, newInput sideInput) {
	t.Helper()
	ctx := t.Context()
	before, err := loadSide(ctx, &oldInput, plan)
	if err != nil {
		t.Fatal(err)
	}
	after, err := loadSide(ctx, &newInput, plan)
	if err != nil {
		t.Fatal(err)
	}
	root := plan.Package + ".test"
	variant := plan.Package + " [" + root + "]"
	for _, compiler := range []*compilerSide{before, after} {
		main := compiler.variants[root]
		if main.ImportMap[plan.Package] != variant || !slices.Contains(main.Imports, variant) {
			t.Fatalf("generated test main did not bind its source path to the actual test variant: %+v", main)
		}
	}
	if !slices.Contains(proof.FunctionStorage.Before.Packages, root) || !slices.Contains(proof.FunctionStorage.After.Packages, root) {
		t.Fatal("mapped test main was omitted from the callback startup closure")
	}
	opaque := *before
	opaque.variants = maps.Clone(before.variants)
	opaque.variants["unreviewed/native"] = packageRecord{Variant: "unreviewed/native", Opaque: []string{"assembly"}}
	if _, _, err := changedPackages(&opaque, after, root, plan); err == nil || !strings.Contains(err.Error(), "opaque") {
		t.Fatalf("removing an opaque package was accepted: %v", err)
	}
	if _, err := prepareSide(ctx, before, []string{"missing/variant"}, plan, true, nil); err == nil {
		t.Fatal("accepted a changed package without selected compiler inputs")
	}
	withoutMain := *after
	withoutMain.variants = maps.Clone(after.variants)
	delete(withoutMain.variants, root)
	if _, err := proveMoveContext(ctx, plan, proof.PlanSHA256, before, &withoutMain); err == nil {
		t.Fatal("accepted an unbound generated test main")
	}
	if _, err := verifyGenerated(ctx, root, &withoutMain, before); err == nil {
		t.Fatal("accepted missing base test main")
	}
	if _, err := proveMoveContext(ctx, plan, proof.PlanSHA256, before, before); err == nil {
		t.Fatal("accepted one checkout as both revisions")
	}
	assertMoveRequiresLinkedSources(t, plan, proof.PlanSHA256, before, after)
	if data, err := verifyFunctionStorage(ctx, benchinit.Comparison{}, root, before, after, nil); err != nil || data != nil {
		t.Fatalf("value-only initializers unexpectedly required a callback proof: %v, %v", data, err)
	}

	// A reference to a stored function can originate in an unchanged package.
	// Both sides need source-bound evidence for every package which can call it.
	withoutCallbacks := func(side *compilerSide) *compilerSide {
		result := *side
		result.variants = maps.Clone(side.variants)
		delete(result.variants, "example.org/reviewed/callbacks")
		return &result
	}
	for _, sides := range [][2]*compilerSide{{withoutCallbacks(before), after}, {before, withoutCallbacks(after)}} {
		if _, err := verifyFunctionStorage(ctx, proof.TypedInitializers, root, sides[0], sides[1], nil); err == nil {
			t.Fatal("accepted missing source evidence for a callback owner")
		}
	}
	changed := proof.TypedInitializers
	changed.FunctionBodies = slices.Clone(changed.FunctionBodies)
	changed.FunctionBodies[0].After.FileSHA256 = strings.Repeat("0", 64)
	if _, err := verifyFunctionStorage(ctx, changed, root, before, after, nil); err == nil {
		t.Fatal("accepted altered callback declaration evidence")
	}
}

func fixtureCommand(t *testing.T, tree string, input []byte, executable string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(executable, args...)
	cmd.Dir = tree
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOWORK=off", "GOFLAGS=-buildvcs=false", "GOPROXY=off")
	cmd.Stdin = bytes.NewReader(input)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", executable, args, err, diagnostics.String())
	}
	return data
}

func buildFixtureSelector(t *testing.T, dir string) string {
	t.Helper()
	script, err := os.ReadFile("../../scripts/bench-gate.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(script), "<<'GOEOF';\n")
	source, _, closed := strings.Cut(rest, "\nGOEOF\n")
	if !found || !closed {
		t.Fatal("benchmark selector source missing")
	}
	name := filepath.Join(dir, "selector.go")
	testutil.MustWriteFile(t, name, source)
	exe := filepath.Join(dir, "selector.exe")
	fixtureCommand(t, dir, nil, "go", "build", "-trimpath", "-o", exe, name)
	return exe
}

func fixtureSideFlags(t *testing.T, selector, fingerprint, dir, role, tree string) (sideInput, []string) {
	t.Helper()
	revision := strings.TrimSpace(testutil.GitOutput(t, tree, "rev-parse", "HEAD"))
	environment := fixtureCommand(t, tree, nil, "go", "env", "-json", "GOVERSION", "GOHOSTOS", "GOOS", "GOARCH", "GOAMD64", "GOARM64", "GOEXPERIMENT", "GOTOOLDIR", "CGO_ENABLED", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS")
	envPath := filepath.Join(dir, role+"-env.json")
	testutil.MustWriteFile(t, envPath, string(environment))
	graph := fixtureCommand(t, tree, nil, "go", "list", "-deps", "-test", "-compiled", "-export", "-json", "./measure")
	inventory := fixtureCommand(t, tree, graph, selector, "init-inventory", envPath, fixturePackage, revision, fixtureSelection, "", fingerprint)
	graphFile := fixture(t, "graph.json", string(graph))
	inventoryFile := fixture(t, "inventory.json", string(inventory))
	return sideInput{tree: tree, revision: revision, inventory: inventoryFile, graph: graphFile}, []string{"-" + role + "-tree", tree, "-" + role + "-revision", revision,
		"-" + role + "-graph", graphFile.path, "-" + role + "-graph-sha256", graphFile.digest,
		"-" + role + "-inventory", inventoryFile.path, "-" + role + "-inventory-sha256", inventoryFile.digest}
}
