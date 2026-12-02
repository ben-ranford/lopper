package jvm

import (
	"strings"
	"testing"
)

func TestJavaImportsOnLogicalLinesKeepPhysicalLocations(t *testing.T) {
	const first = `// translated break\uu000a  import com.acme.First;`
	const second = `/* ignored \u000a import com.acme.Hidden; */\u000d\u000a import com.acme.Second;`
	source := first + "\r\n" + second + "\r" + "  import com.acme.Third;"
	imports := parseImports([]byte(source), "Example.java", "", nil, map[string]string{"com.acme": "acme"})
	want := []struct {
		name         string
		line, column int
	}{
		{"First", 1, strings.Index(first, "import") + 1},
		{"Second", 2, strings.LastIndex(second, "import") + 1},
		{"Third", 3, 3},
	}
	if len(imports) != len(want) {
		t.Fatalf("imports = %#v, want three", imports)
	}
	for i, expected := range want {
		got := imports[i]
		if got.Name != expected.name || got.Location.Line != expected.line || got.Location.Column != expected.column {
			t.Errorf("import %d = %#v, want %#v", i, got, expected)
		}
	}
}
