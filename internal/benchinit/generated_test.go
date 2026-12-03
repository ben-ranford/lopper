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

func TestVerifyGeneratedStartupChecksAssignmentsWithoutRequiringTestRegistryEquality(t *testing.T) {
	position := token.NewFileSet()
	source, err := parser.ParseFile(position, "deps.go", "package deps; var ModulePath string", 0)
	if err != nil {
		t.Fatal(err)
	}
	config := types.Config{Importer: importer.Default()}
	dep, err := config.Check("fixture/deps", position, []*ast.File{source}, nil)
	if err != nil {
		t.Fatal(err)
	}
	imports := &fixtureImporter{dep}
	const original = `package main
import ("testing"; "fixture/deps")
var tests = []testing.InternalTest{{"TestFirst", func(*testing.T){}}}
var benchmarks = []testing.InternalBenchmark{}
var fuzzTargets = []testing.InternalFuzzTarget{}
var examples = []testing.InternalExample{}
func init() { deps.ModulePath = "example" }
`
	before := checked(t, "fixture.test", original, imports)
	for _, c := range []struct{ from, to, want string }{
		{"TestFirst", "TestMoved", ""},
		{`"example"`, `"other"`, "explicit init bytes differ"},
		{"[]testing.InternalExample{}", "make([]testing.InternalExample, 0)", "not a noncalling composite"},
		{"func init()", "var extra = 1; func init()", "unsupported generated test-main variable inventory"},
		{"var examples =", "var unexpected =", "missing generated registry examples"},
		{"[]testing.InternalExample{}", "[1]testing.InternalExample{}", "is not a slice"},
		{"[]testing.InternalExample{}", "[]testing.InternalTest{}", "is not the expected standard testing type"},
		{"func init() { deps.ModulePath = \"example\" }", "func helper() { deps.ModulePath = \"example\" }", "explicit init inventory differs"},
		{"deps.ModulePath = \"example\"", "println(deps.ModulePath)", "explicit init contains an unverified startup statement"},
	} {
		after := checked(t, "fixture.test", strings.Replace(original, c.from, c.to, 1), imports)
		result, err := VerifyGeneratedStartup(before, after)
		if c.want == "" {
			if err != nil || len(result.HeadInitializers) != 1 {
				t.Fatalf("registry label change should pass: %#v %v", result, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("expected %q rejection: %#v %v", c.want, result, err)
		}
	}
	_, err = VerifyGeneratedStartup(nil, before)
	wantError(t, err, "base generated test main: unsupported generated test-main variable inventory")
	unbound := checked(t, "fixture.test", original, imports)
	delete(unbound.sources, "source.go")
	_, err = VerifyGeneratedStartup(before, unbound)
	wantError(t, err, "invalid compiler source span")
}

func TestVerifyGeneratedStartupBindsTypedAssignmentEffects(t *testing.T) {
	const testMain = `package main
import ("testing"; deps "fixture/deps")
var tests = []testing.InternalTest{}
var benchmarks = []testing.InternalBenchmark{}
var fuzzTargets = []testing.InternalFuzzTarget{}
var examples = []testing.InternalExample{}
func init() { deps.Setting = deps.Default }
`
	imports := func(path, constant string) *fixtureImporter {
		t.Helper()
		position := token.NewFileSet()
		const definition = "package deps; type Value interface{}; var Setting Value; const Default = "
		source, err := parser.ParseFile(position, "deps.go", definition+constant, 0)
		if err != nil {
			t.Fatal(err)
		}
		config := types.Config{}
		dep, err := config.Check(path, position, []*ast.File{source}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return &fixtureImporter{dep}
	}
	before := checked(t, "fixture.test", testMain, imports("fixture/deps", "int8(1)"))
	for _, c := range []struct{ name, source, importPath, constant string }{
		{"typed target", strings.Replace(testMain, "fixture/deps", "fixture/replacement", 1), "fixture/replacement", "int8(1)"},
		{"constant value", testMain, "fixture/deps", "int8(2)"},
		{"constant type", testMain, "fixture/deps", "int16(1)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			after := checked(t, "fixture.test", c.source, imports(c.importPath, c.constant))
			if _, err := VerifyGeneratedStartup(before, after); err == nil || !strings.Contains(err.Error(), "init assignments differ") {
				t.Fatalf("changed assignment effect should fail: %v", err)
			}
		})
	}
}
