package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestReconstructionRechecksToolsAfterListing(t *testing.T) {
	dir := t.TempDir()
	inventory := initInventory{
		Environment:    map[string]string{"GOTOOLDIR": dir, "GOHOSTOS": "windows"},
		CompilerSHA256: sha256Digest([]byte("compiler")),
		LinkerSHA256:   sha256Digest([]byte("linker")),
	}
	encoded, err := json.Marshal(inventory.Environment)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ file, role string }{{"compile.exe", "compiler"}, {"link.exe", "linker"}} {
		t.Run(tc.role, func(t *testing.T) {
			testutil.MustWriteFile(t, filepath.Join(dir, "compile.exe"), "compiler")
			testutil.MustWriteFile(t, filepath.Join(dir, "link.exe"), "linker")
			listed := false
			run := func(args ...string) ([]byte, error) {
				if args[0] == "env" {
					return encoded, nil
				}
				if args[0] != "list" {
					t.Fatalf("unexpected command %q", args[0])
				}
				listed = true
				testutil.MustWriteFile(t, filepath.Join(dir, tc.file), "replacement build")
				return []byte("{}"), nil
			}
			_, err := verifiedTestMainGraph(run, inventory, dir, t.TempDir())
			wantEvidenceError(t, err, "verify recorded "+tc.role)
			if !listed {
				t.Fatal("did not reach the listing between the two identity checks")
			}
		})
	}
}

func TestToolchainComponentsRequireHostAndAbsoluteDirectory(t *testing.T) {
	inventory := initInventory{}
	for _, env := range []map[string]string{{"GOHOSTOS": "linux", "GOTOOLDIR": "relative"}, {"GOTOOLDIR": t.TempDir()}} {
		wantEvidenceError(t, inventory.verifyToolchainComponents(env), "missing toolchain directory or host")
	}
}
