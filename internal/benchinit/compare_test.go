package benchinit

import (
	"crypto/sha256"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

func input(name, text string) Source {
	data := []byte(text)
	return Source{Name: name, Bytes: data, SHA256: sha256.Sum256(data)}
}

func checked(t *testing.T, path, text string, imports types.Importer) *Package {
	t.Helper()
	pkg, err := CheckPackage(path, []Source{input("source.go", text)}, types.Config{Importer: imports, Sizes: types.SizesFor("gc", "amd64"), GoVersion: "go1.27"})
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func pair(oldPath, oldName, newPath, newName string) Pair {
	return Pair{Before: Symbol{oldPath, oldName}, After: Symbol{newPath, newName}}
}

func TestCompareMovedInitializerForms(t *testing.T) {
	const before = `package fixture
import ("errors"; "regexp"; "strings"; "text/template")
type Store[T any] struct{ Callback func(T) T; Err error }
var missing = errors.New("missing")
var pairs = []string{"a", "b", "x", "y"}
var replacer = strings.NewReplacer(pairs...)
var pattern = regexp.MustCompile("^[ab]+$")
var display = template.Must(template.New("label").Parse("{{.}}"))
var labels = [...]string{"a", "b"}
var annotations = map[string]string{"ready": "yes"}
var compound = []struct{ value float64 }{{value: .5}}
var store = Store[string]{Callback: echo, Err: missing}
func echo(s string) string { return s }
`
	after := strings.NewReplacer(
		"var missing =", "var absent =",
		"Err: missing", "Err: absent",
		"pairs", "replacementPairs",
		"echo", "copyText",
		"return s }", "return s + \"\" }",
	).Replace(before)
	// The generic struct's own name is unchanged and is kept in the same package
	// in this test. An ordinary named type move is intentionally unsupported.
	beforePackage := checked(t, "fixture", before, importer.Default())
	afterPackage := checked(t, "fixture", after, importer.Default())
	pairs := []Pair{
		pair("fixture", "missing", "fixture", "absent"),
		pair("fixture", "pairs", "fixture", "replacementPairs"),
	}
	for _, name := range []string{"replacer", "pattern", "display", "labels", "annotations", "compound", "store"} {
		pairs = append(pairs, pair("fixture", name, "fixture", name))
	}
	result, err := CompareForms([]*Package{beforePackage}, []*Package{afterPackage}, pairs,
		[]Pair{pair("fixture", "echo", "fixture", "copyText")})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Initializers) != len(pairs) || len(result.FunctionBodies) != 1 {
		t.Fatalf("unexpected comparison inventory: %#v", result)
	}
	body := result.FunctionBodies[0]
	if body.Before.SpanSHA256 == body.After.SpanSHA256 || body.After.FileSHA256 == "" || body.Before.Length == 0 {
		t.Fatalf("changed callback must be an explicit, source-bound obligation: %#v", body)
	}
}

func TestCompareFormsRejectsUnsupportedOrChangedInputs(t *testing.T) {
	cases := []struct {
		name, before, after, want string
		names                     []string
	}{
		{"changed compiled regexp", `import "regexp"; var subject = regexp.MustCompile("a")`,
			`import "regexp"; var subject = regexp.MustCompile("b")`, "forms differ", []string{"subject"}},
		{"invalid compiled regexp", `import "regexp"; var subject = regexp.MustCompile("[")`,
			`import "regexp"; var subject = regexp.MustCompile("[")`, "can fail", []string{"subject"}},
		{"changed template", `import "text/template"; var subject = template.Must(template.New("name").Parse("{{.}}"))`,
			`import "text/template"; var subject = template.Must(template.New("name").Parse("x"))`, "forms differ", []string{"subject"}},
		{"changed replacement order", `import "strings"; var subject = strings.NewReplacer("a","b","c","d")`,
			`import "strings"; var subject = strings.NewReplacer("c","d","a","b")`, "forms differ", []string{"subject"}},
		{"mutable variadic inputs",
			`import "strings"; var values=[]string{"a","b"}; var earlier=mutate(); func mutate() int { values[0]="c"; return 0 }; var subject=strings.NewReplacer(values...)`,
			`import "strings"; var values=[]string{"a","b"}; var earlier=mutate(); func mutate() int { values[0]="c"; return 0 }; var subject=strings.NewReplacer(values...)`,
			"earlier initializer", []string{"values", "subject"}},
		{"unselected source variable", `var values=[]string{"s"}; var subject=values`,
			`var values=[]string{"s"}; var subject=values`, "outside the compared", []string{"subject"}},
		{"local constructor lookalike", `func New(string) error { return nil }; var subject=New("a")`,
			`func New(string) error { return nil }; var subject=New("a")`, "unsupported initializer call", []string{"subject"}},
		{"changed map data", `var subject=map[string]string{"k":"v"}`,
			`var subject=map[string]string{"k":"z"}`, "forms differ", []string{"subject"}},
		{"multi-target", `func f()(int,int){return 1,2}; var subject,b=f()`,
			`func f()(int,int){return 1,2}; var subject,b=f()`, "no single-target", []string{"subject"}},
		{"changed callback signature", `var subject=f; func f(){}`,
			`var subject=f; func f(int){}`, "forms differ", []string{"subject"}},
		{"ambiguous function mapping", `var subject=f; func f(){}; func g(){}`,
			`var subject=g; func f(){}; func g(){}`, "forms differ", []string{"subject"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforePackage := checked(t, "fixture", "package fixture\n"+tc.before, importer.Default())
			afterPackage := checked(t, "fixture", "package fixture\n"+tc.after, importer.Default())
			pairs := make([]Pair, 0, len(tc.names))
			for _, name := range tc.names {
				pairs = append(pairs, pair("fixture", name, "fixture", name))
			}
			_, err := CompareForms([]*Package{beforePackage}, []*Package{afterPackage}, pairs, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q rejection, got %v", tc.want, err)
			}
		})
	}
}

type fixtureImporter struct {
	*types.Package
}

func (imports fixtureImporter) Import(path string) (*types.Package, error) {
	if path == imports.Path() {
		return imports.Package, nil
	}
	return importer.Default().Import(path)
}

func TestVerifyDirectAliasAndRejectLookalike(t *testing.T) {
	const source = `package source; import "errors"; var Missing = errors.New("missing")`
	positions := token.NewFileSet()
	node, err := parser.ParseFile(positions, "source.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := types.Config{Importer: importer.Default()}
	dependency, err := cfg.Check("fixture/source", positions, []*ast.File{node}, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := checked(t, "fixture/source", source, importer.Default())
	for _, tc := range []struct {
		expression string
		wantError  bool
	}{
		{"src.Missing", false},
		{"identity(src.Missing)", true},
	} {
		facade := checked(t, "fixture/facade",
			`package facade; import src "fixture/source"; var Missing = `+tc.expression+`; func identity(err error) error { return err }`,
			fixtureImporter{dependency})
		from, to := Symbol{"fixture/facade", "Missing"}, Symbol{"fixture/source", "Missing"}
		result, err := VerifyAlias([]*Package{facade, target}, from, to)
		if (err != nil) != tc.wantError {
			t.Fatalf("expected error=%t for %s, got %v", tc.wantError, tc.expression, err)
		}
		if err == nil && (result.Before.SpanSHA256 == "" || result.After.SpanSHA256 == "") {
			t.Fatalf("alias did not bind both spans: %#v", result)
		}
	}
}

func TestCheckPackageRejectsChangedSourceBytes(t *testing.T) {
	source := input("fixture.go", "package fixture; var value = 1")
	source.Bytes[len(source.Bytes)-1] = '2'
	if _, err := CheckPackage("fixture", []Source{source}, types.Config{Sizes: types.SizesFor("gc", "amd64"), GoVersion: "go1.27"}); err == nil {
		t.Fatal("changed candidate source was accepted")
	}
}

func TestSourceBindingIgnoresLineDirectives(t *testing.T) {
	base := checked(t, "fixture/base", "package base\n//line virtual.go:99\nvar entry = \"same\"\n", importer.Default())
	head := checked(t, "fixture/head", "package head\nconst shared = \"same\"\nvar moved = shared\n", importer.Default())
	evidence, err := CompareForms([]*Package{base}, []*Package{head},
		[]Pair{pair("fixture/base", "entry", "fixture/head", "moved")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := evidence.Initializers[0]
	if source.Before.File != "source.go" || source.After.File != "source.go" ||
		source.Before.FileSHA256 == source.After.FileSHA256 || source.Before.SpanSHA256 == source.After.SpanSHA256 {
		t.Fatalf("source locations do not identify the exact original compiler inputs: %#v", source)
	}
}
