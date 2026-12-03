package benchinit

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"strings"
	"testing"
)

func TestCompilerInputBoundaries(t *testing.T) {
	config := types.Config{Sizes: types.SizesFor("gc", "amd64"), GoVersion: "go1.27"}
	valid := input("fixture.go", "package fixture; var value = 1")
	for _, tc := range []struct {
		name, want string
		inputs     []Source
		config     types.Config
	}{
		{"missing selection", "incomplete compiler inputs", nil, config},
		{"missing configuration", "incomplete compiler inputs", []Source{valid}, types.Config{}},
		{"outside source path", "invalid compiler input name", []Source{input("../fixture.go", string(valid.Bytes))}, config},
		{"duplicate source", "unknown or mismatched source identity", []Source{valid, valid}, config},
		{"invalid Go syntax", "expected operand", []Source{input("fixture.go", "package fixture; var value =")}, config},
		{"invalid Go types", "type-check fixture", []Source{input("fixture.go", "package fixture; var value = missing")}, config},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CheckPackage("fixture", tc.inputs, tc.config)
			wantError(t, err, tc.want)
		})
	}
}

func TestInitializerMappingBoundaries(t *testing.T) {
	file := checked(t, "fixture", "package fixture; var first = 1; var second = 2", importer.Default())
	valid := []*Package{file}
	first := pair("fixture", "first", "fixture", "first")
	second := pair("fixture", "second", "fixture", "second")
	for _, tc := range []struct {
		name, want    string
		before, after []*Package
		moves         []Pair
	}{
		{"empty", "no initializer pairs", valid, valid, nil},
		{"empty package", "missing namespace or name", valid, valid, []Pair{{Before: first.Before}}},
		{"previous source ambiguous", "ambiguous previous symbol", valid, valid, []Pair{first, {Before: second.Before, After: first.After}}},
		{"destination ambiguous", "ambiguous destination symbol", valid, valid, []Pair{first, {Before: first.Before, After: second.After}}},
		{"duplicate pair", "duplicate initializer pair", valid, valid, []Pair{first, first}},
		{"duplicate package", "missing or ambiguous typed package", []*Package{file, file}, valid, []Pair{first}},
		{"missing head input", "missing or ambiguous typed package", valid, []*Package{nil}, []Pair{first}},
		{"unknown head package", "no verified package input", valid, nil, []Pair{first}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompareForms(tc.before, tc.after, tc.moves, nil)
			wantError(t, err, tc.want)
		})
	}
	wantError(t, VerifyCoverage([]*Package{file, file}, nil), "missing or duplicate changed package")
}

func TestSupportedAndUnsupportedInitializerShapes(t *testing.T) {
	for _, tc := range []struct {
		name, declaration, want string
		variables               []string
	}{
		{"signed constant", "var value = -42", "", []string{"value"}},
		{"nested data", "var value = map[string][]int{\"first\": {3, -4}}", "", []string{"value"}},
		{"nil value", "var value []string = nil", "unsupported initializer expression", []string{"value"}},
		{"anonymous interface field", "var value = struct{ Field any }{Field: \"a\"}", "unsupported Go type", []string{"value"}},
		{"named composite with unsupported field", "type Record struct { Field any }; var value = Record{Field: \"a\"}", "unsupported Go type", []string{"value"}},
		{"generic composite with unsupported argument", "type Record[T any] struct { Field T }; var value = Record[any]{Field: \"a\"}", "unsupported Go type", []string{"value"}},
		{"map with unsupported key type", "var value = map[any]int{}", "unsupported Go type", []string{"value"}},
		{"callback with unsupported parameter", "var value = callback; func callback(any) {}", "unsupported Go type", []string{"value"}},
		{"callback with unsupported result", "var value = callback; func callback() any { return nil }", "unsupported Go type", []string{"value"}},
		{"named callback with unsupported underlying signature", "type Callback func(any); var value Callback = callback; func callback(any) {}", "unsupported Go type", []string{"value"}},
		{"function literal child", "var value = []func(){func(){}}", "unsupported initializer expression", []string{"value"}},
		{"runtime map key", "var key = 1; var value = map[int]int{key: 2}", "expected a Go constant", []string{"value"}},
		{"variable constructor input", "import \"regexp\"; var spec = \"a\"; var value = regexp.MustCompile(spec)", "constructor input is not a constant string", []string{"value"}},
		{"dynamic template name", "import \"text/template\"; var name = \"x\"; var value = template.Must(template.New(name).Parse(\"ok\"))", "constructor input is not a constant string", []string{"value"}},
		{"dynamic template body", "import \"text/template\"; var src = \"x\"; var value = template.Must(template.New(\"name\").Parse(src))", "constructor input is not a constant string", []string{"value"}},
		{"existing template", "import \"text/template\"; var entry = template.New(\"x\"); var value = template.Must(entry.Parse(\"ok\"))", "must parse a newly created", []string{"value"}},
		{"subroutine template", "import \"text/template\"; func open() (*template.Template,error) { return nil,nil }; var value = template.Must(open())", "unsupported template.Parse form", []string{"value"}},
		{"invalid template", "import \"text/template\"; var value = template.Must(template.New(\"name\").Parse(\"{{\"))", "template initializer can fail", []string{"value"}},
		{"odd replacer", "import \"strings\"; var value = strings.NewReplacer(\"a\")", "requires ordered pairs", []string{"value"}},
		{"dynamic replacer", "import \"strings\"; var from = \"a\"; var value = strings.NewReplacer(from, \"b\")", "constructor input is not a constant string", []string{"value"}},
		{"expanded literal", "import \"strings\"; var value = strings.NewReplacer([]string{\"a\", \"b\"}...)", "requires a verified local initializer", []string{"value"}},
		{"expanded alias", "import \"strings\"; var input = []string{\"a\", \"b\"}; var records = input; var value = strings.NewReplacer(records...)", "requires a literal []string initializer", []string{"input", "records", "value"}},
		{"expanded odd keys", "import \"strings\"; var records = []string{\"a\"}; var value = strings.NewReplacer(records...)", "requires ordered pairs", []string{"records", "value"}},
		{"earlier receive", "var records = []int{1}; var events chan int; var blocked = <-events; var value = records", "earlier initializer", []string{"records", "value"}},
		{"missing callback sources", "import \"strings\"; var value = strings.TrimSpace", "no verified function declaration", []string{"value"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg := checked(t, "fixture", "package fixture; "+tc.declaration, importer.Default())
			pairs := make([]Pair, 0, len(tc.variables))
			for _, name := range tc.variables {
				pairs = append(pairs, pair("fixture", name, "fixture", name))
			}
			result, err := CompareForms([]*Package{pkg}, []*Package{pkg}, pairs, nil)
			if tc.want != "" {
				wantError(t, err, tc.want)
			} else if err != nil || len(result.Initializers) != len(pairs) {
				t.Fatalf("expected matched initializer evidence, got %#v %v", result, err)
			}
		})
	}
}

func TestTypedPackageReferencesRejectDifferentCompilerBindings(t *testing.T) {
	const ownerPath = "fixture/owner"
	const consumerPath = "fixture/consumer"
	const ownerSource = `package owner
var Text = "label"
func Parse(s string) string { return s }
func Format(s string) string { return s }
`
	owner := checked(t, ownerPath, ownerSource, importer.Default())
	imports := &fixtureImporter{fixtureDependency(t, ownerPath, ownerSource)}
	consumer := checked(t, consumerPath, `package consumer
import "fixture/owner"
var Text = owner.Text
var Field any = owner.Text
var Imported = []func(string) string{owner.Parse, owner.Format}
`, imports)
	functions := []Pair{pair(consumerPath, "Imported", consumerPath, "Imported")}
	packages := []*Package{consumer, owner}
	result, err := CompareForms(packages, packages, functions, nil)
	if err != nil || len(result.FunctionBodies) != 2 || result.FunctionBodies[0].Symbols.Before.Name != "Format" {
		t.Fatalf("expected sorted bindings for two ordinary imported callbacks, got %#v %v", result, err)
	}
	for _, tc := range []struct{ missing, want string }{
		{"func Parse(s string) string { return s }", "missing function source"},
		{"var Text = \"label\"", "no single-target initializer"},
	} {
		other := checked(t, ownerPath, strings.Replace(ownerSource, tc.missing, "", 1), importer.Default())
		if strings.HasPrefix(tc.missing, "func ") {
			_, err = CompareForms(packages, []*Package{consumer, other}, functions, nil)
		} else {
			_, err = VerifyAlias([]*Package{consumer, other}, Symbol{consumerPath, "Text"}, Symbol{ownerPath, "Text"})
		}
		wantError(t, err, tc.want)
	}

	wrongFunction := checked(t, ownerPath, strings.Replace(ownerSource, "Parse(s string) string { return s }", "Parse(n int) int { return n }", 1), importer.Default())
	_, err = CompareForms(packages, []*Package{consumer, wrongFunction}, functions, nil)
	wantError(t, err, "referenced function type does not match")

	wrongVariable := checked(t, ownerPath, strings.Replace(ownerSource, `"label"`, "80", 1), importer.Default())
	variablePairs := []Pair{pair(consumerPath, "Text", consumerPath, "Text"), pair(ownerPath, "Text", ownerPath, "Text")}
	_, err = CompareForms(packages, []*Package{consumer, wrongVariable}, variablePairs, nil)
	wantError(t, err, "reference type does not match")
	zeroVariable := checked(t, ownerPath, strings.Replace(ownerSource, `Text = "label"`, "Text string", 1), importer.Default())
	_, err = CompareForms(packages, []*Package{consumer, zeroVariable}, variablePairs, nil)
	wantError(t, err, "no single-target initializer")

	for _, tc := range []struct {
		packages []*Package
		alias    Symbol
		want     string
	}{
		{[]*Package{consumer, consumer}, Symbol{consumerPath, "Text"}, "missing or ambiguous typed package"},
		{packages, Symbol{consumerPath, "Missing"}, "no single-target initializer"},
		{packages, Symbol{consumerPath, "Field"}, "unsupported Go type"},
		{[]*Package{consumer, wrongVariable}, Symbol{consumerPath, "Text"}, "reference type does not match"},
	} {
		_, err = VerifyAlias(tc.packages, tc.alias, Symbol{ownerPath, "Text"})
		wantError(t, err, tc.want)
	}
}

func TestTypedBindingRequiresEarlierPackageVariable(t *testing.T) {
	const path = "fixture"
	pkg := checked(t, path, "package fixture; var value = 1; type Entry struct { value int }; var unknown any = 1", importer.Default())
	init := pkg.initializers["value"]
	var field *types.Var
	for name, obj := range pkg.info.Defs {
		if variable, ok := obj.(*types.Var); ok && name.Name == "value" && variable.IsField() {
			field = variable
		}
	}
	if field == nil {
		t.Fatal("fixture must include a same-name field")
	}
	eval := evaluation{pkg: pkg, ordinal: init.ordinal}
	wantError(t, eval.checkVariable(field, pkg, init), "reference is not to a package variable")
	wantError(t, eval.checkVariable(init.value.Lhs[0], pkg, init), "not initialized before the current expression")
	unknown := pkg.initializers["unknown"]
	eval.ordinal = unknown.ordinal + 1
	wantError(t, eval.checkVariable(unknown.value.Lhs[0], pkg, unknown), "unsupported Go type")
}

func TestAliasRejectsTypeChange(t *testing.T) {
	const path = "fixture"
	pkg := checked(t, path, "package fixture; type Value interface{}; var target = 1; var other Value = target", importer.Default())
	_, err := VerifyAlias([]*Package{pkg}, Symbol{path, "other"}, Symbol{path, "target"})
	wantError(t, err, "alias and target do not have the same type")
}

func TestChangedInitializerProofRequiresBothSelectedSourceSpans(t *testing.T) {
	const path = "fixture"
	const source = "package fixture; var target = 1; var alias = target"
	valid := checked(t, path, source, importer.Default())
	missing := checked(t, path, source, importer.Default())
	delete(missing.sources, "source.go")
	pairs := []Pair{pair(path, "target", path, "target")}
	_, err := CompareForms([]*Package{missing}, []*Package{valid}, pairs, nil)
	wantError(t, err, "invalid compiler source span")
	_, err = CompareForms([]*Package{valid}, []*Package{missing}, pairs, nil)
	wantError(t, err, "invalid compiler source span")

	dep := "package dep; var Value = 1"
	dependency := checked(t, "fixture/dep", dep, importer.Default())
	consumer := checked(t, "fixture/facade", `package facade; import "fixture/dep"; var Value = dep.Value`,
		&fixtureImporter{fixtureDependency(t, "fixture/dep", dep)})
	from, to := Symbol{"fixture/facade", "Value"}, Symbol{"fixture/dep", "Value"}
	backup := maps.Clone(consumer.sources)
	delete(consumer.sources, "source.go")
	_, err = VerifyAlias([]*Package{consumer, dependency}, from, to)
	wantError(t, err, "invalid compiler source span")
	consumer.sources = backup
	delete(dependency.sources, "source.go")
	_, err = VerifyAlias([]*Package{consumer, dependency}, from, to)
	wantError(t, err, "invalid compiler source span")
}

func TestCompareFormsRejectsOverlappingMappedAndRetainedCallbacks(t *testing.T) {
	const path = "fixture"
	const functions = "func a() {}; func b() {}"
	before := checked(t, path, "package fixture; var value = []func(){a, a}; "+functions, importer.Default())
	after := checked(t, path, "package fixture; var value = []func(){b, a}; "+functions, importer.Default())
	_, err := CompareForms([]*Package{before}, []*Package{after}, []Pair{pair(path, "value", path, "value")},
		[]Pair{pair(path, "a", path, "b")})
	wantError(t, err, "ambiguous function binding")
}

func TestCertifiedConstructorRequiresSupportedArguments(t *testing.T) {
	// Alternative dependency export inputs can still type-check. Their symbols
	// do not justify accepting shapes outside the constructor contracts.
	for _, tc := range []struct{ path, declaration, initializer, want string }{
		{"errors", `package errors; func New(a ...string) error { return nil }`, `errors.New("a", "b")`, "invalid constructor arguments"},
		{"strings", `package strings; type Replacer struct{}; func NewReplacer(a int,b ...string) *Replacer { return nil }`,
			`strings.NewReplacer(1, []string{"a", "b"}...)`, "unsupported variadic replacer arguments"},
		{"text/template", `package template; func Must(a ...string) string { return "" }`, `template.Must("a", "b")`, "unsupported template.Must form"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			const path = "fixture"
			pkg := checked(t, path, "package fixture; import \""+tc.path+"\"; var result = "+tc.initializer,
				&fixtureImporter{fixtureDependency(t, tc.path, tc.declaration)})
			_, err := CompareForms([]*Package{pkg}, []*Package{pkg}, []Pair{pair(path, "result", path, "result")}, nil)
			wantError(t, err, tc.want)
		})
	}
}

func fixtureDependency(t *testing.T, path, src string) *types.Package {
	t.Helper()
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, "dependency.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	config := types.Config{Importer: importer.Default()}
	pkg, err := config.Check(path, positions, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func wantError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected %q rejection, got %v", want, err)
	}
}
