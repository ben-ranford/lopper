package kotlinandroid

import "testing"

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
