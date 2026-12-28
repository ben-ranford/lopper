package jvm

import (
	"path/filepath"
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

func TestJavaSourceScanUsesLogicalPackageAndImports(t *testing.T) {
	const first = `/* note\u000a package com.acme; */\u000a\u0020package local.app;`
	const imports = `// lead\u000a\u0020import com.acme.Widget;\u000a import local.app.Internal;`
	source := first + "\r\n" + imports + "\r\nclass Example { Widget widget; }\r\n"
	repo := t.TempDir()
	path := filepath.Join(repo, "Example.java")
	writeJVMRootedCandidate(t, path, source)
	var got scanResult
	if err := scanJVMSourceFile(repo, path, nil, nil, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 1 || got.Files[0].Package != "local.app" {
		t.Fatalf("source files = %#v, want package local.app", got.Files)
	}
	file := got.Files[0]
	if len(file.Imports) != 1 || file.Imports[0].Module != "com.acme.Widget" ||
		file.Imports[0].Location.Line != 2 || file.Imports[0].Location.Column != strings.Index(imports, "import")+1 {
		t.Fatalf("imports = %#v, want external Widget import on physical line 2", file.Imports)
	}
	if file.Usage["Widget"] != 1 {
		t.Errorf("usage = %#v, want one use of Widget", file.Usage)
	}
}
