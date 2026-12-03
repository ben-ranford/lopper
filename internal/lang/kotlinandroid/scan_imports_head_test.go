package kotlinandroid

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseJavaImportsWithTextBlock(t *testing.T) {
	source := []byte(`package example;
import com.acme.Widget;

class Example {
    Widget widget;
    String label = """
        Display \""" in the label.
        """;
}
`)
	lookups := dependencyLookups{Aliases: map[string]string{"com.acme": "acme-lib"}}
	result := &scanResult{}

	imports := parseImports(source, "Example.java", "example", lookups, result)
	if len(imports) != 1 || imports[0].Dependency != "acme-lib" || imports[0].Location.Line != 2 {
		t.Fatalf("expected the Java import on line 2, got %#v", imports)
	}
}

func TestAndroidJavaAndKotlinLogicalLineBoundaries(t *testing.T) {
	const source = "// Kotlin keeps this in the comment" + `\u000a  import com.acme.Widget;` + "\r\n"
	lookups := dependencyLookups{Aliases: map[string]string{"com.acme": "acme-lib"}}
	for _, name := range []string{"App.kt", "App.java"} {
		imports := parseImports([]byte(source), name, "", lookups, &scanResult{})
		if name == "App.kt" {
			if len(imports) != 0 {
				t.Fatalf("unexpected Kotlin imports: %#v", imports)
			}
			continue
		}
		if len(imports) != 1 || imports[0].Location.Line != 1 || imports[0].Location.Column != 44 {
			t.Fatalf("wrong Java import position: %#v", imports)
		}
	}
}

func TestAndroidJavaScanIgnoresPackageInsideTextBlock(t *testing.T) {
	const header = `// lead\u000a\u0020import com.acme.Widget;`
	const body = `class Example { String text = """\u000apackage com.acme;\u000a Widget\u000a"""; }`
	const name = "Example.java"
	repo := t.TempDir()
	writeRepoFiles(t, repo, map[string]string{name: header + "\r\n" + body})
	got := newScanResult()
	if err := scanKotlinAndroidSourceFile(repo, filepath.Join(repo, name), dependencyLookups{}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 1 || got.Files[0].Package != "" {
		t.Fatalf("source files = %#v, want default package", got.Files)
	}
	file := got.Files[0]
	if len(file.Imports) != 1 || file.Imports[0].Module != "com.acme.Widget" ||
		file.Imports[0].Location.Line != 1 || file.Imports[0].Location.Column != strings.Index(header, "import")+1 {
		t.Fatalf("imports = %#v, want external Widget import on physical line 1", file.Imports)
	}
	if file.Usage["Widget"] != 0 {
		t.Errorf("usage = %#v, want unused Widget", file.Usage)
	}
}
