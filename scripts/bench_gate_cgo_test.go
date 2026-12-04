package scripts

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBenchSelectorRetainsToolchainCgoInputs(t *testing.T) {
	root := t.TempDir()
	selector := buildCgoInventorySelector(t, root)
	toolDir := filepath.Join(root, "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH)
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	writeFile(t, filepath.Join(toolDir, "compile"+suffix), "compiler identity fixture")
	writeFile(t, filepath.Join(toolDir, "link"+suffix), "linker identity fixture")
	cgoDir := filepath.Join(root, "src", "runtime", "cgo")
	writeFile(t, filepath.Join(cgoDir, "cgo.go"), "package cgo\nimport \"C\"\n")
	writeFile(t, filepath.Join(cgoDir, "helper.c"), "/* native input fixture */\n")
	writeFile(t, filepath.Join(root, "main.go"), "package main\n")

	for _, tc := range []struct {
		name, cgo, directory, diagnostic string
		adjust                           func(map[string]any)
	}{
		{name: "verified standard cgo", cgo: "1", directory: cgoDir},
		{name: "cgo disabled", cgo: "0", directory: cgoDir, diagnostic: "unverified cgo pseudo-import C"},
		{name: "outside toolchain", cgo: "1", directory: root, diagnostic: "unverified cgo pseudo-import C"},
		{name: "non-standard importer", cgo: "1", directory: cgoDir, diagnostic: "unverified cgo pseudo-import C",
			adjust: func(pkg map[string]any) { pkg["Standard"] = false }},
		{name: "missing selected cgo source", cgo: "1", directory: cgoDir, diagnostic: "unverified cgo pseudo-import C",
			adjust: func(pkg map[string]any) { delete(pkg, "CgoFiles") }},
		{name: "pseudo-import alias", cgo: "1", directory: cgoDir, diagnostic: "invalid source import mapping",
			adjust: func(pkg map[string]any) { pkg["ImportMap"] = map[string]string{"C": "unsafe"} }},
		{name: "pseudo-package graph record", cgo: "1", directory: cgoDir, diagnostic: "unexpected compiler package for cgo pseudo-import C",
			adjust: func(pkg map[string]any) { pkg["ImportPath"] = "C" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			environment := filepath.Join(t.TempDir(), "go-env.json")
			var data bytes.Buffer
			writeCgoInventoryJSON(t, &data, map[string]string{
				"GOOS": runtime.GOOS, "GOHOSTOS": runtime.GOOS, "GOARCH": runtime.GOARCH,
				"GOVERSION": runtime.Version(), "GOTOOLDIR": toolDir, "CGO_ENABLED": tc.cgo,
			})
			writeFile(t, environment, data.String())
			pkg := map[string]any{"ImportPath": "runtime/cgo", "Name": "cgo", "Standard": true, "Dir": tc.directory,
				"Imports": []string{"C", "unsafe"}, "CgoFiles": []string{"cgo.go"}, "CFiles": []string{"helper.c"}}
			if tc.adjust != nil {
				tc.adjust(pkg)
			}
			output, err := cgoInventory(t, selector, environment, root, pkg)
			if tc.diagnostic != "" {
				if err == nil || !strings.Contains(string(output), tc.diagnostic) {
					t.Fatalf("inventory did not report %q: %v\n%s", tc.diagnostic, err, output)
				}
				return
			}
			if err != nil {
				t.Fatalf("inventory rejected standard cgo: %v\n%s", err, output)
			}
			assertCgoInventoryInputs(t, output)
		})
	}
}

func buildCgoInventorySelector(t *testing.T, root string) string {
	t.Helper()
	source := filepath.Join(root, "benchharness.go")
	writeFile(t, source, benchmarkSelectorSource(t, readConfig(t, "scripts/bench-gate.sh")))
	binary := filepath.Join(root, "benchharness")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", binary, source)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=-buildvcs=false")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build benchmark selector: %v\n%s", err, output)
	}
	return binary
}

func writeCgoInventoryJSON(t *testing.T, output *bytes.Buffer, value any) {
	t.Helper()
	if err := json.NewEncoder(output).Encode(value); err != nil {
		t.Fatal(err)
	}
}

func cgoInventory(t *testing.T, selector, environment, root string, pkg map[string]any) ([]byte, error) {
	t.Helper()
	var graph bytes.Buffer
	writeCgoInventoryJSON(t, &graph, map[string]any{"ImportPath": "unsafe", "Name": "unsafe", "Standard": true})
	writeCgoInventoryJSON(t, &graph, pkg)
	writeCgoInventoryJSON(t, &graph, map[string]any{"ImportPath": "fixture.test", "Name": "main", "Dir": root,
		"Imports": []string{"runtime/cgo"}, "GoFiles": []string{"main.go"}})
	cmd := exec.CommandContext(t.Context(), selector, "init-inventory", environment, "fixture", "revision", "^BenchmarkFixture$", "", "digest")
	cmd.Stdin = &graph
	return cmd.CombinedOutput()
}

func assertCgoInventoryInputs(t *testing.T, output []byte) {
	t.Helper()
	var inventory struct {
		Packages []struct {
			Variant string
			Imports []string
			Inputs  []struct{ Kind, Path, SHA256 string }
		}
	}
	if err := json.Unmarshal(output, &inventory); err != nil {
		t.Fatal(err)
	}
	if len(inventory.Packages) != 3 || inventory.Packages[0].Variant != "unsafe" || inventory.Packages[1].Variant != "runtime/cgo" {
		t.Fatalf("unexpected linked initialization order: %+v", inventory.Packages)
	}
	pkg := inventory.Packages[1]
	if !slices.Equal(pkg.Imports, []string{"unsafe"}) || len(pkg.Inputs) != 2 {
		t.Fatalf("unexpected cgo imports or inputs: %+v", pkg)
	}
	for i, want := range []struct{ kind, file string }{{"cgo", "cgo.go"}, {"c", "helper.c"}} {
		input := pkg.Inputs[i]
		if input.Kind != want.kind || input.Path != want.file || !strings.HasPrefix(input.SHA256, "sha256:") {
			t.Fatalf("native input %d did not bind to %s: %+v", i, want.file, input)
		}
	}
}
