package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestLinknameDirectiveClassification(t *testing.T) {
	const filename = "measure.go"
	const plain = "package measure\n"
	const directive = "//go:linkname sample\n"
	for _, tc := range []struct {
		name, source                 string
		standard, retained, rejected bool
	}{
		{name: "regular source", source: plain},
		{name: "text in a raw string", source: plain + "const help = `" + directive + "`\n"},
		{name: "text in a block comment", source: plain + "/*\n" + directive + "*/\n"},
		{name: "text in a line comment", source: plain + "// example: " + directive},
		{name: "non-toolchain directive", source: plain + directive, rejected: true},
		{name: "standard-only directive outside toolchain", source: plain + "//go:linknamestd sample\n", rejected: true},
		{name: "retained wrapper", source: plain + "//go:linkname sample runtime.sample\n", retained: true},
		{name: "changed wrapper", source: plain + "//go:linkname sample runtime.sample\n", rejected: true},
		{name: "retained wrapper outside toolchain", source: plain + "//go:linkname sample example.test/other/ordinary.Value\n", retained: true, rejected: true},
		{name: "unqualified toolchain name", source: plain + directive, standard: true},
		{name: "runtime test entry", source: plain + "//go:linkname entry main.main\n", standard: true},
		{name: "standard target", source: plain + "//go:linknamestd sample runtime.sample\n", standard: true},
		{name: "outside toolchain target", source: plain + "//go:linknamestd sample example.test/other/ordinary.Value\n", standard: true, rejected: true},
		{name: "encoded outside toolchain target", source: plain + "//go:linknamestd sample example.test/other/ordinary%2ev2.Value\n", standard: true, rejected: true},
		{name: "invalid encoded target", source: plain + "//go:linknamestd sample invalid%\n", standard: true, rejected: true},
		{name: "malformed directive", source: plain + "//go:linkname\n", standard: true, rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := rejectUnsupportedLinknames(filename, []byte(tc.source), linknameScope{
				standard: tc.standard, retained: tc.retained, toolchain: []string{"runtime."},
				candidate: []string{"example.test/other/ordinary.", "example.test/other/ordinary.v2."},
			})
			if tc.rejected {
				if err == nil || !strings.Contains(err.Error(), "unsupported Go linkname directive at measure.go:2") {
					t.Fatalf("expected a source-located linkname diagnostic, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLinknameChecksRetainedAndGeneratedSources(t *testing.T) {
	const variant = "example.test/retained"
	const ordinary = "package retained\n"
	const unsupported = ordinary + "//go:linkname unused\n"
	dir := t.TempDir()
	ordinaryFile := filepath.Join(dir, "retained.go")
	generated := filepath.Join(t.TempDir(), "generated.go")
	testutil.MustWriteFile(t, ordinaryFile, ordinary)
	testutil.MustWriteFile(t, generated, unsupported)
	for _, tc := range []struct {
		name   string
		file   string
		record inputRecord
		want   string
	}{
		{name: "retained ordinary file", file: "retained.go", record: inputRecord{"compiled-go", "retained.go", sha256Digest([]byte(ordinary))}},
		{name: "retained generated file", file: generated, record: inputRecord{"compiled-go", "@generated/compiled-go/0000", sha256Digest([]byte(unsupported))}, want: "unsupported Go linkname directive"},
		{name: "missing inventory record", file: "retained.go", want: "missing linked compiled-go source record"},
		{name: "extra inventory record", record: inputRecord{"compiled-go", "retained.go", sha256Digest([]byte(ordinary))}, want: "extra linked compiled-go source record"},
		{name: "misnamed inventory record", file: "retained.go", record: inputRecord{"compiled-go", "other.go", sha256Digest([]byte(ordinary))}, want: "source path or order differs"},
		{name: "stale inventory record", file: "retained.go", record: inputRecord{"compiled-go", "retained.go", sha256Digest([]byte(unsupported))}, want: "differs from the compiler inventory"},
		{name: "missing selected file", file: "absent.go", record: inputRecord{"compiled-go", "absent.go", sha256Digest([]byte(ordinary))}, want: "read linked Go source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg := compilerPackage{Dir: dir, ImportPath: variant}
			entry := packageRecord{Variant: variant, CompilerPath: variant}
			if tc.file != "" {
				pkg.CompiledGoFiles = []string{tc.file}
			}
			if tc.record.Kind != "" {
				entry.Inputs = []inputRecord{tc.record}
			}
			side := compilerSide{
				graph:    map[string]compilerPackage{variant: pkg},
				variants: map[string]packageRecord{variant: entry},
			}
			err := verifyLinknameSources(&side, &side)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), variant+": ") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q for retained input, got %v", tc.want, err)
			}
		})
	}
}

func TestLinknameWrapperRequiresUnchangedCompilerEvidence(t *testing.T) {
	const wrapper = "example.test/platform"
	const code = "package platform\n//go:linkname sample runtime.sample\n"
	dir := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(dir, "wrapper.go"), code)
	pkg := compilerPackage{Dir: dir, ImportPath: wrapper, CgoFiles: []string{"wrapper.go"}}
	entry := packageRecord{
		Variant: wrapper, CompilerPath: wrapper,
		Inputs:       []inputRecord{{"cgo", "wrapper.go", sha256Digest([]byte(code))}},
		ExportSHA256: sha256Digest([]byte("retained compiler archive")),
	}
	current := compilerSide{
		graph:    map[string]compilerPackage{wrapper: pkg, "runtime": {Standard: true}},
		variants: map[string]packageRecord{wrapper: entry, "runtime": {Variant: "runtime", CompilerPath: "runtime"}},
	}
	if err := verifyLinknameSources(&current, &current); err != nil {
		t.Fatalf("retained runtime wrapper: %v", err)
	}
	previous := entry
	previous.ExportSHA256 = sha256Digest([]byte("different compiler archive"))
	other := compilerSide{variants: map[string]packageRecord{wrapper: previous}}
	if err := verifyLinknameSources(&current, &other); err == nil || !strings.Contains(err.Error(), "unsupported Go linkname directive") {
		t.Fatalf("expected a different compiler archive to invalidate the wrapper, got %v", err)
	}
}
