package main

import (
	"path/filepath"
	"testing"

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
		{"missing inventory input", "missing native assembly input", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			row.Inputs = nil
		}},
		{"extra inventory input", "extra native assembly input", func(_ *testing.T, _ *compilerSide, _ *compilerPackage, row *packageRecord, _ map[string]nativeInputAudit) {
			row.Inputs = append(row.Inputs, inputRecord{Kind: "assembly", Path: "extra.txt", SHA256: digest})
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
