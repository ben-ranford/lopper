package shared

import (
	"slices"
	"strings"
	"testing"
)

func TestJVMSourceLinesJavaPhysicalLocations(t *testing.T) {
	const first = `// lead \u03b2\u000a\u0020\u000cimport com.acme.First;`
	const second = `\u000a/* before */ \u0069mport com.acme.Second;`
	const third = `\u000d\u000a\u0020import com.acme.Third;`
	const fourth = "\fimport com.acme.Fourth;"
	const ignored = `// ineligible \\u000a import com.acme.Ignored;`
	input := []byte(first + "\r" + second + third + "\r\n" + ignored + "\r" + fourth)
	source := NewJVMSourceLines(input, "Example.JAVA")
	got := source.ParseImports(parseJVMTestImport)
	want := []ImportRecord{
		{Local: "First", Location: Location("Example.JAVA", 1, strings.Index(first, "import")+1)},
		{Local: "Second", Location: Location("Example.JAVA", 2, strings.Index(second, `\u0069`)+1)},
		{Local: "Third", Location: Location("Example.JAVA", 2, len(second)+strings.Index(third, "import")+1)},
		{Local: "Fourth", Location: Location("Example.JAVA", 4, 2)},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("imports = %#v, want %#v", got, want)
	}
	if string(input) != first+"\r"+second+third+"\r\n"+ignored+"\r"+fourth {
		t.Fatal("source bytes changed")
	}
}

func TestJVMSourceLinesJavaPackage(t *testing.T) {
	for name, test := range map[string]struct{ input, want string }{
		"declaration": {
			input: `/* note\u000apackage com.hidden;\u000a*/\u000a\u0020package com.actual; \u002f\u002f trailing`,
			want:  "com.actual",
		},
		"literal": {input: `class Demo { String text = """\u000apackage com.hidden;\u000a"""; }`},
		"empty":   {},
	} {
		t.Run(name, func(t *testing.T) {
			source := NewJVMSourceLines([]byte(test.input), "Example.java")
			if got := source.Package(parseJVMTestPackage); got != test.want {
				t.Errorf("package = %q, want %q", got, test.want)
			}
		})
	}
}

func TestJVMSourceLinesJavaUsage(t *testing.T) {
	const input = `// lead\u000a\u0020import com.acme.Widget;
// lead\u000a import com.acme.Unused;
import another.Helper; class Demo {
	Widg\u0065t actual;
	\u002f\u002f Widget Unused\u000a	Widget next;
	int \u03b2Widget;
	int Widget\u03b2;
	int \ud801\udc00Widget;
	/* Widget Unused */
	String text = """\u000a Widget Unused \u000a""";
}`
	source := NewJVMSourceLines([]byte(input), "Example.java")
	got := source.CountUsage(source.ParseImports(parseJVMTestImport), nil)
	if got["Widget"] != 2 || got["Unused"] != 0 {
		t.Fatalf("usage = %#v, want two uses of Widget and zero uses of Unused", got)
	}
}

func TestJVMSourceLinesJavaUsageKeepsCodeAfterDirectives(t *testing.T) {
	const input = `import com.acme.Widget;
import another.Helper; import other.Widget; class Demo { Widget widget; }`
	source := NewJVMSourceLines([]byte(input), "Example.java")
	usage := source.CountUsage(source.ParseImports(parseJVMTestImport), nil)
	if usage["Widget"] != 1 {
		t.Fatalf("usage = %#v, want one use of Widget beside the declarations", usage)
	}
}

func TestJVMSourceLinesKeepsKotlinParsing(t *testing.T) {
	const input = "package com.`when`\r\n" +
		`// lead\u000a import com.acme.Ignored;` + "\r\n\timport com.acme.Widget\r\n"
	source := NewJVMSourceLines([]byte(input), "Example.kt")
	if got := source.Package(parseJVMTestPackage); got != "com.`when`" {
		t.Errorf("package = %q, want escaped Kotlin package", got)
	}
	imports := source.ParseImports(parseJVMTestImport)
	want := []ImportRecord{{Local: "Widget", Location: Location("Example.kt", 3, 2)}}
	if !slices.Equal(imports, want) {
		t.Fatalf("imports = %#v, want %#v", imports, want)
	}
	usage := source.CountUsage(imports, func(content []byte, records []ImportRecord) map[string]int {
		if string(content) != input || !slices.Equal(records, want) {
			t.Errorf("unexpected Kotlin usage input = %q, %#v", content, records)
		}
		return map[string]int{"Widget": 7}
	})
	if usage["Widget"] != 7 {
		t.Errorf("unexpected Kotlin usage = %#v", usage)
	}
}

func parseJVMTestImport(line string) (ImportRecord, bool) {
	module, ok := strings.CutPrefix(strings.TrimSpace(line), "import com.acme.")
	return ImportRecord{Local: strings.TrimSuffix(module, ";")}, ok
}

func parseJVMTestPackage(content []byte) string {
	for line := range strings.SplitSeq(string(content), "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "package "); ok {
			return strings.TrimSuffix(name, ";")
		}
	}
	return ""
}
