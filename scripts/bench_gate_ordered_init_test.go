package scripts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBenchGateReportsOrderedTestBinaryInitialization(t *testing.T) {
	evidenceDir := t.TempDir()
	t.Setenv("MEMORY_BENCH_INIT_EVIDENCE_DIR", evidenceDir)
	fixture := newBenchGateFixture(t, "benchpkg")
	const root = "github.com/ben-ranford/lopper/benchpkg"
	// A depends on Z. B and Z start ready, so B runs first even though a
	// depth-first walk from the benchmark package would visit Z and A first.
	for _, leaf := range []string{"b", "z"} {
		fixture.writeFile("benchpkg/"+leaf+"/init.go", "package "+leaf+"\nfunc init() { println(\""+leaf+"\") }\n")
	}
	fixture.writeFile("benchpkg/a/init.go", "package a\nimport _ \""+root+"/z\"\nfunc init() { println(\"a\") }\n")
	const bench = `package benchpkg

import (
	"testing"
	_ "github.com/ben-ranford/lopper/benchpkg/a"
	_ "github.com/ben-ranford/lopper/benchpkg/b"
)

var TestHarness = First
var sink int

func init() { _ = TestHarness }

func BenchmarkValue(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink += TestHarness
	}
}
`
	fixture.writeBenchmarkPackage("benchpkg", map[string]string{
		"a.go": `package benchpkg

var First = Later + 1
var Independent = 7

func init() { _ = Independent }
`,
		"z.go": `package benchpkg

var Later = 3

func init() { _ = Later }
`,
		"bench_test.go": bench,
		"external_test.go": `package benchpkg_test

import (
	"testing"

	"github.com/ben-ranford/lopper/benchpkg"
)

var External = benchpkg.First

func init() { _ = External }
func TestExternal(t *testing.T) {}
`,
	})
	fixture.commit("base")
	fixture.writeBenchmarkPackage("benchpkg", map[string]string{
		"bench_test.go": strings.Replace(bench, "TestHarness = First", "TestHarness = First + 1", 1),
	})
	fixture.commit("head")

	output, code := fixture.runBenchGate()
	if code != 2 || !strings.Contains(output, "does not match the resolved head harness fingerprint") {
		t.Fatalf("ordered evidence must leave the legacy admission decision intact, exit=%d\n%s", code, output)
	}
	native := benchFixtureRuntimeOrder(t, fixture, root)
	base := readBenchInitEvidence(t, evidenceDir, "base")
	head := readBenchInitEvidence(t, evidenceDir, "head")
	if base.Revision == head.Revision {
		t.Fatalf("expected distinct revision identities, got %q", base.Revision)
	}
	delta := readBenchFixtureDelta(t, evidenceDir, base.Revision, head.Revision)
	if !delta.OpaqueRecordsAndOrderEqual || !delta.SourceStableOrderEqual || delta.SourceStablePackages < 3 ||
		!slices.Contains(delta.Changed, root+" ["+root+".test]") || len(delta.Added)+len(delta.Removed) != 0 {
		t.Fatalf("unexpected initialization delta: %+v", delta)
	}
	assertRetainedNativeOrder(t, root, native, base, head)

	// Switch one dependency to a package with assembly. The source-level
	// schedule cannot establish equivalence for the added native package.
	fixture.writeFile("benchpkg/c/leaf.go", "package c\n")
	fixture.writeFile("benchpkg/c/leaf.s", "// No assembly functions.\n")
	fixture.writeFile("benchpkg/bench_test.go", strings.Replace(bench, root+"/b", root+"/c", 1))
	fixture.commit("change opaque dependency")
	output, code = fixture.runBenchGate()
	if code != 2 || !strings.Contains(output, "does not match the resolved head harness fingerprint") {
		t.Fatalf("changed opaque dependency must require comparison, exit=%d\n%s", code, output)
	}
	changed := readBenchFixtureDelta(t, evidenceDir, head.Revision, strings.TrimSpace(fixture.git("rev-parse", "HEAD")))
	if changed.OpaqueRecordsAndOrderEqual || !slices.Equal(changed.Added, []string{root + "/c"}) ||
		!slices.Equal(changed.Removed, []string{root + "/b"}) {
		t.Fatalf("opaque dependency change missing from initialization evidence: %+v", changed)
	}
}

func assertRetainedNativeOrder(t *testing.T, root string, native []string, base, head benchInitEvidenceFixture) {
	t.Helper()
	for _, report := range []benchInitEvidenceFixture{base, head} {
		assertBenchInitVariantSchedule(t, report, root)
		var scheduled []string
		for _, pkg := range report.Packages {
			if strings.HasPrefix(pkg.Variant, root+"/") {
				scheduled = append(scheduled, pkg.Variant)
			}
		}
		if !slices.Equal(scheduled, native) {
			t.Fatalf("inventory scheduled %v, linked test binary ran %v", scheduled, native)
		}
	}
}

type benchFixtureDelta struct {
	BaseRevision, HeadRevision                         string
	SourceStablePackages                               int
	SourceStableOrderEqual, OpaqueRecordsAndOrderEqual bool
	Changed, Added, Removed                            []string
}

func readBenchFixtureDelta(t *testing.T, dir, base, head string) benchFixtureDelta {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "delta-"+base+"-"+head+"-*.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("read schedule comparison: %v (%v)", matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var delta benchFixtureDelta
	if err := json.Unmarshal(data, &delta); err != nil {
		t.Fatal(err)
	}
	if delta.BaseRevision != base || delta.HeadRevision != head {
		t.Fatalf("delta bound to %s/%s, want %s/%s", delta.BaseRevision, delta.HeadRevision, base, head)
	}
	return delta
}

func benchFixtureRuntimeOrder(t *testing.T, fixture benchGateFixture, root string) []string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "fixture.test.exe")
	build := exec.Command(fixture.goBin, "test", "-c", "-o", exe, fixture.pkgPath)
	build.Dir = fixture.root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build test binary: %v\n%s", err, output)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Dir = fixture.root
	cmd.Env = append(os.Environ(), "GODEBUG=inittrace=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("trace test initialization: %v\n%s", err, output)
	}
	var packages []string
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "init "+root+"/") {
			pkg, _, _ := strings.Cut(strings.TrimPrefix(line, "init "), " @")
			packages = append(packages, pkg)
		}
	}
	if want := []string{root + "/b", root + "/z", root + "/a"}; !slices.Equal(packages, want) {
		t.Fatalf("linked test binary initialized %v, want %v", packages, want)
	}
	return packages
}

type benchInitEvidenceFixture struct {
	Schema, Revision, Selection, GoBinaryFingerprint, CompilerSHA256, LinkerSHA256 string
	Packages                                                                       []struct {
		Variant      string
		Imports      []string
		Initializers []struct {
			Kind, File, Source string
			Targets            []string
		}
	}
}

func readBenchInitEvidence(t *testing.T, directory, role string) benchInitEvidenceFixture {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(directory, role+"-*.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("read %s initializer evidence: %v (%v)", role, matches, err)
	}
	input, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var report benchInitEvidenceFixture
	if err := json.Unmarshal(input, &report); err != nil {
		t.Fatal(err)
	}
	if report.Schema != "go-test-initialization-v1" || report.Selection != "^(BenchmarkValue)$" ||
		report.Revision == "" || report.GoBinaryFingerprint == "" || !strings.HasPrefix(report.CompilerSHA256, "sha256:") ||
		!strings.HasPrefix(report.LinkerSHA256, "sha256:") {
		t.Fatalf("unbound initialization evidence: %#v", report)
	}
	return report
}

func assertBenchInitVariantSchedule(t *testing.T, report benchInitEvidenceFixture, root string) {
	t.Helper()
	main := root + ".test"
	internal := root + " [" + main + "]"
	external := root + "_test [" + main + "]"
	order := make(map[string]int)
	for i, pkg := range report.Packages {
		for _, dependency := range pkg.Imports {
			if _, ok := order[dependency]; !ok {
				t.Fatalf("%s scheduled before dependency %s", pkg.Variant, dependency)
			}
		}
		order[pkg.Variant] = i
	}
	if _, present := order[root]; present {
		t.Fatalf("unaugmented subject package is unexpectedly linked")
	}
	if _, ok := order[internal]; !ok || order[external] <= order[internal] || order[main] <= order[external] {
		t.Fatalf("test variants have unexpected order")
	}
	externalPackage := report.Packages[order[external]]
	if !slices.Contains(externalPackage.Imports, internal) || len(externalPackage.Initializers) != 2 ||
		!slices.Equal(externalPackage.Initializers[0].Targets, []string{"External"}) ||
		externalPackage.Initializers[1].Kind != "init-function" {
		t.Fatalf("external test initializer did not bind to the augmented package: %#v", externalPackage)
	}
	var got []string
	for _, step := range report.Packages[order[internal]].Initializers {
		got = append(got, step.Kind+":"+strings.Join(step.Targets, ",")+":"+step.File)
	}
	want := []string{
		"variable:Independent:a.go", "variable:Later:z.go", "variable:First:a.go",
		"variable:TestHarness:bench_test.go",
		"init-function:init:a.go", "init-function:init:z.go", "init-function:init:bench_test.go",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("initializer sequence = %v, want %v", got, want)
	}
}
