package dart

import (
	"path/filepath"
	"testing"
)

func TestDirectiveStringForms(t *testing.T) {
	for _, tc := range []struct{ source, module string }{
		{`import '''package:http/http.dart''' as client;`, "package:http/http.dart"},
		{`export 'package:' r'http/' "http.dart" if (dart.library.io == 'it\'s') '''other.dart''';`, "package:http/http.dart"},
		{"import '''\\ \\\t\r\npackage:http/http.dart''' as client;", "package:http/http.dart"},
		{"import r'''\\ \npackage:http/http.dart''' as client;", "\\ \npackage:http/http.dart"},
		{"import \"\"\"\npackage:http/http.dart\"\"\" as client;", "package:http/http.dart"},
		{`import 'package:http/it\'s.dart' if (env == r"$literal") 'dir/;/*file*/.dart' as client;`, "package:http/it's.dart"},
		{`import 'package:\x68\u0074\u{74}p/http.dart' as client;`, "package:http/http.dart"},
		{`import 'package:http/' '\$name.dart' as client;`, "package:http/$name.dart"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			_, module, _, ok := parseImportDirective(tc.source)
			if !ok || module != tc.module {
				t.Fatalf("module = %q, valid = %v, want %q", module, ok, tc.module)
			}
		})
	}
	for _, source := range []string{
		`import 'package:${name}/api.dart';`,
		`export 'package:http/api.dart' if (env) "$fallback";`,
		`import 'package:http/api.dart' if (env == '$key') 'other.dart';`,
		`import '''package:http/api.dart'' as client;`,
		`import 'package:http/' 'unterminated;`,
	} {
		if _, _, _, ok := parseImportDirective(source); ok {
			t.Errorf("accepted malformed directive %q", source)
		}
	}
}

func TestDartLiteralDirectiveUsage(t *testing.T) {
	repo := t.TempDir()
	source := filepath.Join(repo, mainDartFileName)
	writeFile(t, source, "import '''\npackage:http/''' 'http.dart'\n    if (env.client == r'client') \"a;/*client*/\"\n    as client;\nvoid main() { client.Client(); }")
	var result scanResult
	if err := scanDartSourceFile(repo, source, map[string]dependencyInfo{"http": {}}, &result); err != nil {
		t.Fatal(err)
	}
	file := result.Files[0]
	if len(file.Imports) != 1 || file.Usage["client"] != 1 {
		t.Fatalf("imports = %#v, usage = %#v", file.Imports, file.Usage)
	}
	location := file.Imports[0].Location
	if location.Line != 4 || location.Column != 8 {
		t.Fatalf("alias location = %#v, want 4:8", location)
	}
}

func TestDirectiveEscapesAndBoundaries(t *testing.T) {
	for _, source := range []string{
		"import 'straddles\na line';", "import \"\\xA\";", "export 'bad\\u123';",
		`import 'bad\u{}';`, `import 'bad\u{1234567}';`, `import 'bad\u{110000}';`,
		`import 'bad\xGG';`, `import 'bad\u{-12}';`, `import 'unterminated\';`,
	} {
		if _, _, _, ok := parseImportDirective(source); ok {
			t.Errorf("accepted invalid string in %q", source)
		}
	}
	_, module, _, ok := parseImportDirective(`import '\r\n\f\b\t\v';`)
	if !ok || module != "\r\n\f\b\t\v" {
		t.Fatalf("escape values = %q", module)
	}
}

func TestDartAdjacentDirectiveComments(t *testing.T) {
	source := `import 'package:' // /* and ';' in comment
'http/' /* comment containing "as nope" */ "http.dart"
    if (env.flag == '' 'okay') r"file$tag.dart"
    show Client;
void main() { Client(); }
`
	decls, _ := parseDartImportsWithOptions([]byte(source), "lib/main.dart", map[string]dependencyInfo{"http": {}}, nil, false)
	if len(decls) != 1 || decls[0].Name != "Client" || decls[0].Module != "package:http/http.dart" || decls[0].Location.Line != 4 || decls[0].Location.Column != 10 {
		t.Fatalf("unexpected bindings %#v", decls)
	}
}

func TestDirectiveAtSourceBoundaries(t *testing.T) {
	cases := []struct {
		name, source string
		count        int
	}{
		{"column-one semicolon", "import 'package:http/'\n'api.dart'\n;", 1},
		{"column-one alias", "import '''\npackage:http/api.dart'''\nas client;", 1},
		{"text resembling a directive", "const doc = \"\"\"\nimport '''package:http/api.dart''';\n\"\"\";", 0},
		{"following valid directive", "import 'unfinished'\nimport 'package:http/api.dart' as client;", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseDartImports([]byte(tc.source), "main.dart", map[string]dependencyInfo{"http": {}}, nil)
			if len(got) != tc.count {
				t.Fatalf("bindings = %#v", got)
			}
		})
	}
}

func TestDirectiveSurrogatePairs(t *testing.T) {
	for _, source := range []string{`'\uD83D\uDE00'`, `'\uD83D' r'' "\uDE00"`, `"\u{1F600}"`} {
		_, value, _, ok := parseImportDirective("import " + source + ";")
		if !ok || value != "😀" {
			t.Fatalf("read %s = %q", source, value)
		}
	}
}
