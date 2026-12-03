package main

import (
	"context"
	"crypto/sha256"
	"github.com/ben-ranford/lopper/internal/benchinit"
	"go/types"
	"testing"
)

func TestCompilerEmbedInputsMatchGitAndGraph(t *testing.T) {
	tree, revision := minimalEvidenceCheckout(t)
	side := compilerSide{input: sideInput{tree: tree, revision: revision}}
	const filename = "another/file"
	record := inputRecord{"embed", filename, sha256Digest([]byte("tracked data"))}
	empty := inputRecord{"embed", "empty.go", sha256Digest(nil)}
	for _, tc := range []struct {
		name       string
		names      []string
		inputs     []inputRecord
		diagnostic string
	}{
		{"tracked and empty", []string{filename, "empty.go"}, []inputRecord{empty, record}, ""},
		{"missing inventory", []string{filename}, nil, "selected embed files differ"},
		{"extra inventory", nil, []inputRecord{record}, "selected embed files differ"},
		{"wrong bytes", []string{filename}, []inputRecord{{"embed", filename, empty.SHA256}}, "embed bytes differ"},
		{"missing blob", []string{"absent"}, []inputRecord{{"embed", "absent", empty.SHA256}}, "missing Git source object"},
		{"invalid name", []string{"../file"}, []inputRecord{{"embed", "../file", empty.SHA256}}, "invalid embed path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := side.verifyEmbeds(context.Background(), compilerPackage{Dir: tree, EmbedFiles: tc.names}, packageRecord{Variant: "test", Inputs: tc.inputs})
			if tc.diagnostic != "" {
				wantEvidenceError(t, err, tc.diagnostic)
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRetainedStorageRequiresTwoCheckedImporters(t *testing.T) {
	const variant = "example.test/dep"
	side := func(source string) *compilerSide {
		result := &compilerSide{variants: map[string]packageRecord{variant: {Variant: variant, CompilerPath: variant}}, checked: make(map[string]*benchinit.Package)}
		if source != "" {
			data := []byte("package dep; " + source)
			pkg, err := benchinit.CheckPackage(variant, []benchinit.Source{{Name: "dep.go", Bytes: data, SHA256: sha256.Sum256(data)}}, types.Config{Sizes: types.SizesFor("gc", "amd64"), GoVersion: "go1.27"})
			if err != nil {
				t.Fatal(err)
			}
			result.checked[variant] = pkg
		}
		return result
	}
	for _, tc := range []struct{ name, left, right, diagnostic string }{
		{"both confirmed", "var Count int", "var Count int", ""},
		{"invalid base", "", "var Count int", "base importer"},
		{"invalid head", "var Count int", "", "head importer"},
		{"different source", "var Count int", "var Count string", "identical selected sources"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values, records, err := retainedBasicStorage(t.Context(), side(tc.left), side(tc.right), []string{variant})
			if tc.diagnostic != "" {
				wantEvidenceError(t, err, tc.diagnostic)
				return
			}
			sym := benchinit.Symbol{Package: variant, Name: "Count"}
			if err != nil || values[sym] != "int" || len(records) != 1 || records[0].Symbol != sym {
				t.Fatalf("storage %v, records %v, error %v", values, records, err)
			}
		})
	}
}
