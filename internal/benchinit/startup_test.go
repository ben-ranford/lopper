package benchinit

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

const ownerSource = `package owner
type store struct { Apply func(int) int }
var Config = store{Apply: mapper}
var Later = func() int { return Config.Apply(3) }
func mapper(value int) int { return value + 2 }
`

func ownerComparison(t *testing.T, before, after *Package) Comparison {
	t.Helper()
	comparison, err := CompareForms([]*Package{before}, []*Package{after},
		[]Pair{pair("fixture/owner", "Config", "fixture/owner", "Config")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return comparison
}

func startupGraph(owner, dependent *Package) StartupGraph {
	packages := []StartupPackage{{Path: "fixture/owner", Checked: owner}}
	root := "fixture/owner"
	if dependent != nil {
		root = "fixture/runner"
		packages = append(packages, StartupPackage{Path: root, Imports: []string{"fixture/owner"}, Checked: dependent})
	}
	return StartupGraph{Root: root, Packages: packages}
}

func runnerSource(t *testing.T, source, runner string) *Package {
	t.Helper()
	positions := token.NewFileSet()
	node, err := parser.ParseFile(positions, "source.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := types.Config{Importer: importer.Default()}
	owner, err := cfg.Check("fixture/owner", positions, []*ast.File{node}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return checked(t, "fixture/runner", runner, &fixtureImporter{owner})
}

func TestProveFunctionStorageDoesNotRequireRuntimeBodyEquality(t *testing.T) {
	newSource := strings.Replace(ownerSource, "value + 2", "value - 3", 1)
	beforePackage := checked(t, "fixture/owner", ownerSource, importer.Default())
	afterPackage := checked(t, "fixture/owner", newSource, importer.Default())
	comparison := ownerComparison(t, beforePackage, afterPackage)
	const runner = `package runner
import "fixture/owner"
var registry = []func() int{owner.Later}
var label string
func init() {label = "benchmarks"}
`
	result, err := ProveFunctionStorage(comparison,
		startupGraph(beforePackage, runnerSource(t, ownerSource, runner)),
		startupGraph(afterPackage, runnerSource(t, newSource, runner)))
	if err != nil {
		t.Fatal(err)
	}
	for _, proof := range []StartupProof{result.Before, result.After} {
		if proof.Initializers != 3 || proof.InitFunctions != 1 ||
			len(proof.Packages) != 2 || len(proof.Functions) != 1 || len(proof.Functions[0].StoredAt) != 1 {
			t.Fatalf("unexpected startup proof %#v", proof)
		}
	}
	if result.Before.Functions[0].Declaration.SpanSHA256 == result.After.Functions[0].Declaration.SpanSHA256 {
		t.Fatal("runtime body change was not captured by declaration evidence")
	}
}

func TestProveFunctionStorageRejectsPossibleStartupInvocation(t *testing.T) {
	tests := []struct {
		name   string
		local  string
		runner string
		err    string
	}{
		{
			name:  "direct call",
			local: "var invoked = mapper(3)",
			err:   "may invoke a callback",
		},
		{
			name:  "call through struct",
			local: "var invoked = Config.Apply(3)",
			err:   "may invoke a callback",
		},
		{
			name:  "call in explicit init",
			local: "func init() { _ = Config.Apply(3) }",
			err:   "nonconstant package assignment",
		},
		{
			name:  "ordinary statement in explicit init",
			local: "func init() { if false {} }",
			err:   "unverified startup statement",
		},
		{
			name:   "call through importing package",
			runner: `package runner; import "fixture/owner"; var invoked = owner.Later()`,
			err:    "may invoke a callback",
		},
		{
			name:  "callback used by immediately invoked literal",
			local: "var invoked = func() int { return Config.Apply(3) }()",
			err:   "may invoke a callback",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			withStartup := ownerSource + "\n" + tc.local
			beforePackage := checked(t, "fixture/owner", ownerSource, importer.Default())
			afterPackage := checked(t, "fixture/owner", withStartup, importer.Default())
			comparison := ownerComparison(t, beforePackage, afterPackage)
			var runner *Package
			if tc.runner != "" {
				runner = runnerSource(t, withStartup, tc.runner)
			}
			_, err := ProveFunctionStorage(comparison, startupGraph(beforePackage, nil), startupGraph(afterPackage, runner))
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("expected %q rejection, got %v", tc.err, err)
			}
		})
	}
}

func TestProveFunctionStorageRejectsUnverifiedGraphOrSource(t *testing.T) {
	owner := checked(t, "fixture/owner", ownerSource, importer.Default())
	comparison := ownerComparison(t, owner, owner)
	withRunner := startupGraph(owner, runnerSource(t, ownerSource,
		`package runner; import "fixture/owner"; var registry = []func() int{owner.Later}`))
	for _, tc := range []struct {
		name, want string
		mutate     func(*StartupGraph)
	}{
		{"owner not reachable", "outside the linked closure", func(graph *StartupGraph) {
			graph.Packages[1].Imports = nil
		}},
		{"opaque dependent", "has no checked startup source", func(graph *StartupGraph) {
			graph.Packages[1].Checked = nil
		}},
		{"missing transitive import", "missing startup import", func(graph *StartupGraph) {
			graph.Packages[1].Imports = []string{"fixture/owner", "fixture/absent"}
		}},
		{"wrong typed owner", "unrelated checked source", func(graph *StartupGraph) {
			graph.Packages[1].Checked = owner
		}},
		{"duplicate package", "missing or duplicate startup package", func(graph *StartupGraph) {
			graph.Packages = append(graph.Packages, graph.Packages[0])
		}},
		{"cycle", "cycle in startup imports", func(graph *StartupGraph) {
			graph.Packages[0].Imports = []string{graph.Root}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := StartupGraph{Root: withRunner.Root, Packages: append([]StartupPackage(nil), withRunner.Packages...)}
			tc.mutate(&bad)
			if _, err := ProveFunctionStorage(comparison, withRunner, bad); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q rejection, got %v", tc.want, err)
			}
		})
	}
	comparison.FunctionBodies[0].After.SpanSHA256 = strings.Repeat("0", 64)
	if _, err := ProveFunctionStorage(comparison, withRunner, withRunner); err == nil || !strings.Contains(err.Error(), "function source differs") {
		t.Fatalf("mismatched callback evidence should fail, got %v", err)
	}
}

func TestProveFunctionStorageChecksSourceImportEdges(t *testing.T) {
	owner := checked(t, "fixture/owner", ownerSource, importer.Default())
	comparison := ownerComparison(t, owner, owner)
	runner := runnerSource(t, ownerSource, `package runner
import ("fixture/owner"; "strings")
var registry = []func() int{owner.Later}
var replace = strings.NewReplacer("a", "b")
`)
	// The root actually imports strings. An unsupported or incomplete compiler
	// graph cannot justify its startup behavior.
	withoutStrings := startupGraph(owner, runner)
	if _, err := ProveFunctionStorage(comparison, withoutStrings, withoutStrings); err == nil ||
		!strings.Contains(err.Error(), "checked startup import strings is absent") {
		t.Fatalf("expected omitted compiler import rejection, got %v", err)
	}
	withStrings := withoutStrings
	withStrings.Packages[1].Imports = append(withStrings.Packages[1].Imports, "strings")
	withStrings.Packages[0].Imports = []string{"strings"}
	withStrings.Packages = append(withStrings.Packages, StartupPackage{Path: "strings"})
	if _, err := ProveFunctionStorage(comparison, withStrings, withStrings); err != nil {
		t.Fatalf("constructor-only import is not callback-reachable: %v", err)
	}
}

func TestStartupProofDoesNotAdmitAbsentOrUnstoredCallback(t *testing.T) {
	owner := checked(t, "fixture/owner", ownerSource, importer.Default())
	comparison := ownerComparison(t, owner, owner)
	graph := startupGraph(owner, nil)
	_, err := ProveFunctionStorage(Comparison{}, graph, graph)
	wantError(t, err, "no compared function values")

	missing := StartupGraph{Root: "fixture/other", Packages: []StartupPackage{{Path: "fixture/other"}}}
	_, err = ProveFunctionStorage(comparison, graph, missing)
	wantError(t, err, "no verified startup declaration")

	duplicate := comparison
	duplicate.FunctionBodies = append(append([]SourcePair(nil), duplicate.FunctionBodies...), duplicate.FunctionBodies[0])
	_, err = ProveFunctionStorage(duplicate, graph, graph)
	wantError(t, err, "duplicate stored function")

	withoutStorage := `package owner; func mapper(value int) int { return value + 2 }`
	newOwner := checked(t, "fixture/owner", withoutStorage, importer.Default())
	location, err := newOwner.location(newOwner.functions["mapper"])
	if err != nil {
		t.Fatal(err)
	}
	comparison.FunctionBodies[0].After = location
	_, err = ProveFunctionStorage(comparison, graph, startupGraph(newOwner, nil))
	wantError(t, err, "startup does not store")
}

func TestStartupProofChecksCandidateFunctionTypes(t *testing.T) {
	const path = "fixture/owner"
	left := checked(t, path, "package owner; var Store = mapper; func mapper(int) {}", importer.Default())
	right := checked(t, path, "package owner; var Store = mapper; func mapper(string) {}", importer.Default())
	leftLocation, err := left.location(left.functions["mapper"])
	if err != nil {
		t.Fatal(err)
	}
	rightLocation, err := right.location(right.functions["mapper"])
	if err != nil {
		t.Fatal(err)
	}
	compared := Comparison{FunctionBodies: []SourcePair{{Symbols: pair(path, "mapper", path, "mapper"), Before: leftLocation, After: rightLocation}}}
	_, err = ProveFunctionStorage(compared, startupGraph(left, nil), startupGraph(right, nil))
	wantError(t, err, "startup function signatures differ")
}

func TestStartupProofChecksImportedStorageBindings(t *testing.T) {
	const source = `package owner
var Config = Callback
func Callback(value int) int { return value }
`
	const consumer = `package runner; import "fixture/owner"; var Stored = []any{owner.Callback, owner.Callback}`
	const ownerPath = "fixture/owner"
	owner := checked(t, ownerPath, source, importer.Default())
	comparison, err := CompareForms([]*Package{owner}, []*Package{owner}, []Pair{pair(ownerPath, "Config", ownerPath, "Config")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	valid := startupGraph(owner, runnerSource(t, source, consumer))
	wrongType := strings.Replace(source, "Callback(value int) int", "Callback(value string) string", 1)
	_, err = ProveFunctionStorage(comparison, valid, startupGraph(owner, runnerSource(t, wrongType, consumer)))
	wantError(t, err, "startup reference signature differs")

	unbound := runnerSource(t, source, consumer)
	delete(unbound.sources, "source.go")
	_, err = ProveFunctionStorage(comparison, valid, startupGraph(owner, unbound))
	wantError(t, err, "invalid compiler source span")
}
