package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/benchinit"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func minimalEvidenceCheckout(t *testing.T) (string, string) {
	t.Helper()
	tree := t.TempDir()
	testutil.RunGit(t, tree, "init", "-q")
	testutil.MustWriteFile(t, filepath.Join(tree, "first.go"), "package fixture; var Value = 1\n")
	testutil.MustWriteFile(t, filepath.Join(tree, "second.go"), "package fixture; var Next = 2\n")
	testutil.MustWriteFile(t, filepath.Join(tree, "bad.go"), "package fixture; var Broken = unknown\n")
	testutil.MustWriteFile(t, filepath.Join(tree, "empty.go"), "")
	testutil.MustWriteFile(t, filepath.Join(tree, "another", "file"), "tracked data")
	testutil.RunGit(t, tree, "add", ".")
	testutil.RunGit(t, tree, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "fixture")
	return tree, strings.TrimSpace(testutil.GitOutput(t, tree, "rev-parse", "HEAD"))
}

func TestLoadSideRejectsUnboundEvidence(t *testing.T) {
	tree, revision := minimalEvidenceCheckout(t)
	const pkg, selector = "example.test/fixture", "^BenchmarkFixture$"
	const root = pkg + ".test"
	plan := movePlan{Package: pkg, Selection: selector}
	digest := sha256Digest([]byte("tool bytes"))
	valid := initInventory{Schema: "go-test-initialization-v1", Package: pkg, Revision: revision, Selection: selector,
		GoBinaryFingerprint: digest, CompilerSHA256: digest, LinkerSHA256: digest,
		Environment: map[string]string{"GOOS": "darwin", "GOARCH": "arm64", "GOVERSION": "go1.27", "CGO_ENABLED": "0"},
		Packages:    []packageRecord{{Variant: root, CompilerPath: root, Name: "main", ModuleGoVersion: "1.26.0"}},
	}
	graph := fixture(t, "graph.json", `{"ImportPath":"`+root+`","Name":"main","Module":{"GoVersion":"1.26.0"}}`)
	encode := func(t *testing.T, inventory initInventory) boundFile {
		t.Helper()
		data, err := json.Marshal(inventory)
		if err != nil {
			t.Fatal(err)
		}
		return fixture(t, "inventory.json", string(data))
	}
	clean := sideInput{tree: tree, revision: revision, inventory: encode(t, valid), graph: graph,
		goCommand: generatedGoCommand{digest: digest}}
	for _, tc := range []struct {
		name, want string
		mutate     func(*testing.T, *sideInput)
	}{
		{"wrong revision", "checkout does not match", func(_ *testing.T, i *sideInput) { i.revision = strings.Repeat("1", len(revision)) }},
		{"wrong inventory identity", "initialization inventory:", func(_ *testing.T, i *sideInput) { i.inventory.digest = digest }},
		{"invalid inventory JSON", "unexpected EOF", func(t *testing.T, i *sideInput) { i.inventory = fixture(t, "broken.json", "{") }},
		{"wrong selection", "does not match the actual revision and benchmark", func(t *testing.T, i *sideInput) {
			inventory := valid
			inventory.Selection = "^BenchmarkOther$"
			i.inventory = encode(t, inventory)
		}},
		{"wrong environment", "missing exact compiler and build environment", func(t *testing.T, i *sideInput) {
			inventory := valid
			inventory.Environment = map[string]string{"GOOS": "darwin", "GOARCH": "unknown", "GOVERSION": "go1.27", "CGO_ENABLED": "0"}
			i.inventory = encode(t, inventory)
		}},
		{"wrong graph identity", "compiler graph:", func(_ *testing.T, i *sideInput) { i.graph.digest = digest }},
		{"invalid graph JSON", "unexpected EOF", func(t *testing.T, i *sideInput) { i.graph = fixture(t, "broken.json", "{") }},
		{"duplicate graph variant", "empty or duplicate compiler graph package", func(t *testing.T, i *sideInput) {
			i.graph = fixture(t, "duplicates.json", `{"ImportPath":"`+root+`","Name":"main"} {"ImportPath":"`+root+`","Name":"main"}`)
		}},
		{"mismatched package", "compiler graph and inventory disagree", func(t *testing.T, i *sideInput) {
			i.graph = fixture(t, "wrong.json", `{"ImportPath":"`+root+`","Name":"measure"}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := clean
			tc.mutate(t, &candidate)
			_, err := loadSide(context.Background(), &candidate, plan)
			wantEvidenceError(t, err, tc.want)
		})
	}
	side, err := loadSide(context.Background(), &clean, plan)
	if err != nil {
		t.Fatalf("minimal consistent compiler evidence did not bind: %v", err)
	}
	if got := side.variants[root].ModuleGoVersion; got != "1.26.0" {
		t.Fatalf("recorded module Go version = %q, want 1.26.0", got)
	}
}

func TestPackageRecordsCompareModuleGoVersion(t *testing.T) {
	before := packageRecord{Variant: "fixture", ModuleGoVersion: "1.26.0"}
	after := before
	after.ModuleGoVersion = "1.27.0"
	if recordsEqual(before, after) {
		t.Fatal("package records with different module Go versions compare equal")
	}
}

func TestCompilerPackagesRejectIncompleteAndUnlinkedEvidence(t *testing.T) {
	const root = "example.test/fixture.test"
	rootPkg := packageRecord{Variant: root, CompilerPath: root, Name: "main"}
	dep := packageRecord{Variant: "dep", CompilerPath: "dep", Name: "dep"}
	digest := sha256Digest([]byte("source"))
	for _, tc := range []struct {
		name, want string
		inventory  []packageRecord
		graph      map[string]compilerPackage
	}{
		{"initialization dependency omitted", "linked graph is missing package dep",
			[]packageRecord{{Variant: root, CompilerPath: root, Name: "main", Imports: []string{"dep"}}},
			map[string]compilerPackage{root: {Name: "main", Imports: []string{"dep"}}}},
		{"unlinked package", "outside the linked test graph", []packageRecord{rootPkg, dep},
			map[string]compilerPackage{root: {Name: "main"}, "dep": {Name: "dep"}}},
		{"unmarked standard input", "unmarked toolchain or native inputs", []packageRecord{dep},
			map[string]compilerPackage{"dep": {Name: "dep", Standard: true}}},
		{"unmarked native input", "unmarked toolchain or native inputs", []packageRecord{dep},
			map[string]compilerPackage{"dep": {Name: "dep", SFiles: []string{"native.s"}}}},
		{"one compiler path represented by two variants", "ambiguous compiler package path",
			[]packageRecord{dep, {Variant: "dep [test]", CompilerPath: "dep", Name: "dep"}},
			map[string]compilerPackage{"dep": {Name: "dep"}, "dep [test]": {Name: "dep"}}},
		{"duplicate source record", "invalid compiler input record",
			[]packageRecord{{Variant: "dep", CompilerPath: "dep", Name: "dep", Inputs: []inputRecord{
				{"go", "dep.go", digest}, {"go", "dep.go", digest},
			}}}, map[string]compilerPackage{"dep": {Name: "dep"}}},
		{"invalid export identity", "invalid compiler export identity",
			[]packageRecord{{Variant: "dep", CompilerPath: "dep", Name: "dep", ExportSHA256: "unchecked"}},
			map[string]compilerPackage{"dep": {Name: "dep"}}},
		{"duplicate inventory import", "compiler graph and inventory disagree",
			[]packageRecord{{Variant: root, CompilerPath: root, Name: "main", Imports: []string{"dep", "dep"}}},
			map[string]compilerPackage{root: {Name: "main", Imports: []string{"dep", "other"}}}},
		{"empty compiler import", "compiler graph and inventory disagree",
			[]packageRecord{{Variant: root, CompilerPath: root, Name: "main", Imports: []string{"dep"}}},
			map[string]compilerPackage{root: {Name: "main", Imports: []string{""}}}},
		{"source mapping outside direct dependencies", "invalid source import mapping",
			[]packageRecord{{Variant: root, CompilerPath: root, Name: "main",
				Imports: []string{"dep"}, ImportMap: map[string]string{"source/dep": "unlinked"}}},
			map[string]compilerPackage{root: {Name: "main", Imports: []string{"dep"},
				ImportMap: map[string]string{"source/dep": "unlinked"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			side := compilerSide{inventory: initInventory{Package: strings.TrimSuffix(root, ".test"), Packages: tc.inventory}, graph: tc.graph,
				variants: make(map[string]packageRecord), byCompiler: make(map[string]string)}
			wantEvidenceError(t, side.bindLinkedPackages(), tc.want)
		})
	}
}

func TestCompilerImportMapBindsResolvedDependency(t *testing.T) {
	const root = "example.test/fixture.test"
	const source = "example.test/fixture"
	const variant = source + " [" + root + "]"
	linked := map[string]compilerPackage{
		root:    {Name: "main", Imports: []string{variant}, ImportMap: map[string]string{source: variant}},
		variant: {Name: "fixture", ForTest: source},
	}
	for _, tc := range []struct {
		name, want string
		entry      packageRecord
	}{
		{"same source mapping", "", packageRecord{Variant: root, CompilerPath: root, Name: "main",
			Imports: []string{variant}, ImportMap: map[string]string{source: variant}}},
		{"missing source mapping", "compiler graph and inventory disagree", packageRecord{Variant: root, CompilerPath: root,
			Name: "main", Imports: []string{variant}}},
		{"different source mapping with the same edge", "compiler graph and inventory disagree", packageRecord{Variant: root,
			CompilerPath: root, Name: "main", Imports: []string{variant}, ImportMap: map[string]string{"other/source": variant}}},
		{"source paths used as dependency edges", "compiler graph and inventory disagree", packageRecord{Variant: root,
			CompilerPath: root, Name: "main", Imports: []string{source}, ImportMap: map[string]string{source: variant}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			side := compilerSide{
				graph: linked, variants: make(map[string]packageRecord), byCompiler: make(map[string]string),
				inventory: initInventory{Package: source, Packages: []packageRecord{
					tc.entry, {Variant: variant, CompilerPath: source, Name: "fixture", ForTest: source},
				}},
			}
			err := side.bindLinkedPackages()
			if tc.want != "" {
				wantEvidenceError(t, err, tc.want)
			} else if err != nil || side.variants[root].ImportMap[source] != variant {
				t.Fatalf("resolved import did not bind: %v", err)
			}
		})
	}
}

func TestLoadPackageHonorsSelectedSourceOrderAndIdentity(t *testing.T) {
	ctx := context.Background()
	tree, revision := minimalEvidenceCheckout(t)
	const variant = "example.test/fixture"
	base := compilerSide{input: sideInput{tree: tree, revision: revision},
		inventory: initInventory{Environment: map[string]string{"GOARCH": "amd64", "GOVERSION": "go1.27"}},
		graph:     map[string]compilerPackage{variant: {Dir: tree, ImportPath: variant, CompiledGoFiles: []string{filepath.Join(tree, "first.go"), "second.go"}}},
		checked:   make(map[string]*benchinit.Package)}
	first := inputRecord{"compiled-go", "first.go", sha256Digest([]byte("package fixture; var Value = 1\n"))}
	second := inputRecord{"compiled-go", "second.go", sha256Digest([]byte("package fixture; var Next = 2\n"))}
	bad := inputRecord{"compiled-go", "bad.go", sha256Digest([]byte("package fixture; var Broken = unknown\n"))}
	for _, tc := range []struct {
		name, want    string
		records       []inputRecord
		files, opaque []string
	}{
		{"unpaired file", "selected sources differ", []inputRecord{first}, nil, nil},
		{"different order", "compiler source path or order differs", []inputRecord{second, first}, nil, nil},
		{"unsupported native input", "no supported Go source inventory", []inputRecord{first, second}, nil, []string{"native"}},
		{"ill typed compiler source", "type-check", []inputRecord{bad}, []string{"bad.go"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			side := base
			packageGraph := base.graph[variant]
			if len(tc.files) != 0 {
				packageGraph.CompiledGoFiles = tc.files
			}
			side.graph = map[string]compilerPackage{variant: packageGraph}
			side.variants = map[string]packageRecord{variant: {Variant: variant, CompilerPath: variant, Inputs: tc.records, Opaque: tc.opaque}}
			_, err := side.loadPackage(ctx, variant)
			wantEvidenceError(t, err, tc.want)
		})
	}
	base.variants = map[string]packageRecord{variant: {Variant: variant, CompilerPath: variant, Inputs: []inputRecord{first, second}}}
	loaded, err := base.loadPackage(ctx, variant)
	if err != nil {
		t.Fatal(err)
	}
	cached, err := base.loadPackage(ctx, variant)
	if err != nil || cached != loaded {
		t.Fatalf("bound selected source did not preserve its package identity: %v %v", cached, err)
	}
}

func TestCompilerSourcesRejectNonCheckoutAndNonFileInputs(t *testing.T) {
	ctx := context.Background()
	tree, revision := minimalEvidenceCheckout(t)
	outside := t.TempDir()
	side := compilerSide{input: sideInput{tree: tree, revision: revision}}
	for _, tc := range []struct{ dir, file, want string }{
		{outside, "file.go", "outside the requested Git checkout"},
		{filepath.Join(tree, "missing"), "file.go", "no such file"},
		{tree, "missing.go", "missing Git source object"},
		{tree, "empty.go", "invalid Git source size"},
		{tree, "another", "could not read an exact Git source blob"},
	} {
		t.Run(tc.file+tc.want, func(t *testing.T) {
			_, err := side.readGitInput(ctx, tc.dir, tc.file, 1)
			if tc.want == "no such file" {
				if !os.IsNotExist(err) {
					t.Fatalf("expected a nonexistent compiler directory, got %v", err)
				}
				return
			}
			wantEvidenceError(t, err, tc.want)
		})
	}
	side.input.tree = filepath.Join(outside, "absent")
	if _, err := side.readGitInput(ctx, tree, "first.go", 1); !os.IsNotExist(err) {
		t.Fatalf("expected a nonexistent checkout, got %v", err)
	}
}

func TestGeneratedSourcesAndExportsAreBoundToCompilerRoles(t *testing.T) {
	ctx := context.Background()
	const pkg = "example.test/fixture"
	const content = "package main\n"
	generated := fixture(t, "generated.go", content)
	side := compilerSide{inventory: initInventory{Package: pkg}}
	root := compilerPackage{ImportPath: pkg + ".test", Name: "main", Dir: t.TempDir()}
	record := inputRecord{"compiled-go", "@generated/compiled-go/0000", generated.digest}
	_, err := side.readSource(ctx, root, generated.path, record, record.Kind, 0)
	wantEvidenceError(t, err, "validated Go executable and toolchain are required")
	_, err = side.readSource(ctx, root, "tracked.go", inputRecord{record.Kind, "tracked.go", record.SHA256}, record.Kind, 0)
	wantEvidenceError(t, err, "test main source is not a generated compiler input")
	side.generated = map[string][]byte{record.Path: []byte(content)}
	if file, err := side.readSource(ctx, root, generated.path, record, record.Kind, 0); err != nil ||
		file.Name != record.Path+".go" || string(file.Bytes) != content {
		t.Fatalf("expected exact generated test-main bytes: %+v %v", file, err)
	}
	nonGenerated := root
	nonGenerated.ImportPath, nonGenerated.Name = pkg, "fixture"
	_, err = side.readSource(ctx, nonGenerated, generated.path, record, record.Kind, 0)
	wantEvidenceError(t, err, "unsupported generated source outside the test main")
	if err := os.Remove(generated.path); err != nil {
		t.Fatal(err)
	}
	_, err = side.readSource(ctx, root, generated.path, record, record.Kind, 0)
	if err != nil {
		t.Fatalf("exact synthesized source still relied on the original cache: %v", err)
	}

	archive := fixture(t, "dep.a", "compiler export bytes")
	side.graph = map[string]compilerPackage{"dep": {Export: archive.path}}
	side.variants = map[string]packageRecord{"dep": {ExportSHA256: archive.digest}}
	_, err = side.readExport(compilerPackage{}, "dep")
	wantEvidenceError(t, err, "no bound export data")
	if err := os.Remove(archive.path); err != nil {
		t.Fatal(err)
	}
	if _, err := side.readExport(compilerPackage{Imports: []string{"dep"}}, "dep"); err == nil {
		t.Fatal("accepted a missing bound export archive")
	}
}

func wantEvidenceError(t *testing.T, err error, expected string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), expected) {
		t.Fatalf("expected %q rejection, got %v", expected, err)
	}
}
