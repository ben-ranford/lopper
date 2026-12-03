package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ben-ranford/lopper/internal/benchinit"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestNativeInputAdmissionRequiresAuthenticatedSource(t *testing.T) {
	const modulePath = "example.org/fixture"
	const packagePath = modulePath + "/native"
	const version = "v1.0.0"
	const sum = "h1:fixture-archive"
	const platform = "darwin/arm64"
	const selectedFile = "selected.txt"
	const contents = "ordinary checked input\n"
	digest := sha256Digest([]byte(contents))
	tests := []struct {
		name, diagnostic string
		change           func(t *testing.T, side *compilerSide, pkg *compilerPackage, row *packageRecord, audits map[string]nativeInputAudit)
	}{
		{name: "audited input"},
		{"unreviewed package", "lacks an exact audit", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, _ *packageRecord, audits map[string]nativeInputAudit) {
			delete(audits, packagePath)
		}},
		{"missing archive proof", "differs from the audited archive", func(_ *testing.T, side *compilerSide, _ *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			side.modules.Downloads = nil
		}},
		{"different module version", "differs from the audited archive", func(_ *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			pkg.Module.Version = "v2.0.0"
		}},
		{"module replacement", "differs from the audited archive", func(_ *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			pkg.Module.Replace = &struct{}{}
		}},
		{"different source directory", "differs from the audited archive", func(t *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			pkg.Dir = t.TempDir()
		}},
		{"missing module package directory", "differs from the audited archive", func(t *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			pkg.Module.Dir = t.TempDir()
		}},
		{"toolchain package outside its source tree", "outside the verified toolchain package", func(t *testing.T, side *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			pkg.Standard = true
			side.inventory.Environment["GOTOOLDIR"] = filepath.Join(t.TempDir(), "pkg", "tool", "darwin_arm64")
		}},
		{"missing inventory input", "missing native assembly input", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			row.Inputs = nil
		}},
		{"extra inventory input", "extra native assembly input", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			row.Inputs = append(row.Inputs, inputRecord{Kind: "assembly", Path: "extra.txt", SHA256: digest})
		}},
		{"wrong recorded path", "native assembly input path or order differs", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			row.Inputs[0].Path = "another.txt"
		}},
		{"missing selected input", "is missing for " + platform, func(_ *testing.T, _ *compilerSide, pkg *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			pkg.SFiles, row.Inputs = nil, nil
		}},
		{"extra selected input", "lacks an exact audit", func(_ *testing.T, _ *compilerSide, pkg *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			pkg.SFiles = append(pkg.SFiles, "extra.txt")
			row.Inputs = append(row.Inputs, inputRecord{Kind: "assembly", Path: "extra.txt", SHA256: digest})
		}},
		{"changed inventory digest", "lacks an exact audit", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			row.Inputs[0].SHA256 = sha256Digest([]byte("new input"))
		}},
		{"changed source bytes", "differs from the compiler inventory", func(t *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			testutil.MustWriteFile(t, filepath.Join(pkg.Dir, selectedFile), "ordinary replacement\n")
		}},
		{"missing selected file", "escapes its package directory", func(t *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			removeNativeTestFile(t, filepath.Join(pkg.Dir, selectedFile))
		}},
		{"directory in place of selected file", "read native input", func(t *testing.T, _ *compilerSide, pkg *compilerPackage, _ *packageRecord, _ map[string]nativeInputAudit) {
			name := filepath.Join(pkg.Dir, selectedFile)
			removeNativeTestFile(t, name)
			if err := os.Mkdir(name, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			moduleDir := t.TempDir()
			directory := filepath.Join(moduleDir, "native")
			testutil.MustWriteFile(t, filepath.Join(directory, selectedFile), contents)
			side := &compilerSide{
				inventory: initInventory{Environment: map[string]string{"GOOS": "darwin", "GOARCH": "arm64"}},
				modules:   moduleProvenance{Downloads: []string{modulePath + " " + version + " " + sum}},
			}
			pkg := compilerPackage{ImportPath: packagePath, Dir: directory, SFiles: []string{selectedFile},
				Module: &compilerModule{Path: modulePath, Dir: moduleDir, Version: version, Sum: sum}}
			row := packageRecord{Variant: packagePath, Inputs: []inputRecord{{Kind: "assembly", Path: selectedFile, SHA256: digest}}}
			audits := map[string]nativeInputAudit{packagePath: {Module: modulePath, Version: version, Sum: sum,
				Assembly: map[string]map[string]string{platform: {selectedFile: digest}}}}
			if tc.change != nil {
				tc.change(t, side, &pkg, &row, audits)
			}
			side.graph = map[string]compilerPackage{packagePath: pkg}
			side.variants = map[string]packageRecord{packagePath: row}
			err := side.verifyNativeInputs(audits)
			if tc.diagnostic != "" {
				wantEvidenceError(t, err, tc.diagnostic)
			} else if err != nil {
				t.Fatalf("audited input rejected: %v", err)
			}
		})
	}
}

func removeNativeTestFile(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
}

func TestNativeDirectoryRequiresPackagePath(t *testing.T) {
	root := t.TempDir()
	if sameNativeDirectory(root, ".", root) {
		t.Fatal("module root matched a package source directory")
	}
}

func TestCallbackNativeInputErrorIdentifiesRevisionSide(t *testing.T) {
	const packagePath = "example.org/fixture/native"
	const inputPath = "selected.txt"
	forms := benchinit.Comparison{FunctionBodies: []benchinit.SourcePair{{}}}
	clean := &compilerSide{}
	unreviewed := &compilerSide{
		graph: map[string]compilerPackage{packagePath: {ImportPath: packagePath, SFiles: []string{inputPath}}},
		variants: map[string]packageRecord{packagePath: {Inputs: []inputRecord{
			{Kind: "assembly", Path: inputPath, SHA256: sha256Digest([]byte("inert input"))},
		}}},
	}
	_, err := verifyFunctionStorage(t.Context(), forms, "fixture.test", unreviewed, clean, nil)
	wantEvidenceError(t, err, "base native inputs")
	_, err = verifyFunctionStorage(t.Context(), forms, "fixture.test", clean, unreviewed, nil)
	wantEvidenceError(t, err, "head native inputs")
}
