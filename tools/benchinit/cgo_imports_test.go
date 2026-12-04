package main

import (
	"path/filepath"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestCompilerCgoPseudoImportBindsOnlyToolchainInputs(t *testing.T) {
	const cgoPath = "runtime/cgo"
	const root = "fixture.test"
	const source = "package cgo\nimport \"C\"\n"
	const native = "/* native input fixture */\n"
	for _, tc := range []struct {
		name, diagnostic string
		adjust           func(*testing.T, *compilerSide, *compilerPackage, *packageRecord)
	}{
		{name: "verified standard cgo"},
		{"cgo disabled", "unverified cgo pseudo-import", func(_ *testing.T, side *compilerSide, _ *compilerPackage, _ *packageRecord) {
			side.inventory.Environment["CGO_ENABLED"] = "0"
		}},
		{"third party cgo", "unverified cgo pseudo-import", func(_ *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord) {
			pkg.Standard = false
		}},
		{"unselected cgo source", "unverified cgo pseudo-import", func(_ *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord) {
			pkg.CgoFiles = nil
		}},
		{"different source directory", "outside the verified toolchain package", func(t *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord) {
			pkg.Dir = t.TempDir()
		}},
		{"omitted native input", "missing native c input", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord) {
			row.Inputs = row.Inputs[:1]
		}},
		{"unbound native bytes", "differs from the compiler inventory", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord) {
			row.Inputs[0].SHA256 = sha256Digest([]byte("different input"))
		}},
		{"omitted real dependency", "compiler graph and inventory disagree", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord) {
			row.Imports = nil
		}},
		{"pseudo-package in inventory", "compiler graph and inventory disagree", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord) {
			row.Imports = append(row.Imports, "C")
		}},
		{"aliased pseudo-import", "invalid source import mapping", func(_ *testing.T, _ *compilerSide, pkg *compilerPackage, row *packageRecord) {
			pkg.ImportMap = map[string]string{"C": "unsafe"}
			row.ImportMap = pkg.ImportMap
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toolchain := t.TempDir()
			toolDir := filepath.Join(toolchain, "pkg", "tool", "linux_amd64")
			cgoDir := filepath.Join(toolchain, "src", "runtime", "cgo")
			testutil.MustWriteFile(t, filepath.Join(cgoDir, "cgo.go"), source)
			testutil.MustWriteFile(t, filepath.Join(cgoDir, "helper.c"), native)
			pkg := compilerPackage{ImportPath: cgoPath, Name: "cgo", Dir: cgoDir, Standard: true,
				Imports: []string{"C", "unsafe"}, CgoFiles: []string{"cgo.go"}, CFiles: []string{"helper.c"}}
			row := packageRecord{Variant: cgoPath, CompilerPath: cgoPath, Name: "cgo", Imports: []string{"unsafe"},
				Opaque: []string{"toolchain package"}, Inputs: []inputRecord{
					{Kind: "cgo", Path: "cgo.go", SHA256: sha256Digest([]byte(source))},
					{Kind: "c", Path: "helper.c", SHA256: sha256Digest([]byte(native))},
				}}
			side := compilerSide{
				inventory: initInventory{Package: "fixture", Environment: map[string]string{"CGO_ENABLED": "1", "GOTOOLDIR": toolDir}},
				graph: map[string]compilerPackage{root: {Name: "main", Imports: []string{cgoPath}},
					"unsafe": {Name: "unsafe", Standard: true}},
				variants: make(map[string]packageRecord), byCompiler: make(map[string]string),
			}
			if tc.adjust != nil {
				tc.adjust(t, &side, &pkg, &row)
			}
			side.graph[cgoPath] = pkg
			side.inventory.Packages = []packageRecord{
				{Variant: "unsafe", CompilerPath: "unsafe", Name: "unsafe", Opaque: []string{"toolchain package"}},
				row,
				{Variant: root, CompilerPath: root, Name: "main", Imports: []string{cgoPath}},
			}
			err := side.bindLinkedPackages()
			if tc.diagnostic != "" {
				wantEvidenceError(t, err, tc.diagnostic)
			} else if err != nil {
				t.Fatalf("compiler cgo imports did not bind: %v", err)
			}
		})
	}
}

func TestCompilerRejectsPackagesForCgoPseudoImports(t *testing.T) {
	for _, graph := range []string{`{"ImportPath":"C"}`, `{"ImportPath":"C [fixture.test]"}`} {
		_, err := parseCompilerGraph([]byte(graph))
		wantEvidenceError(t, err, "unexpected compiler package for cgo pseudo-import C")
	}
}
