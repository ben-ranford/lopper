package scripts

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	reviewedMovePackage    = "github.com/ben-ranford/lopper/benchpkg"
	reviewedMoveTarget     = reviewedMovePackage + "/values"
	reviewedMoveSelection  = "^(BenchmarkValue)$"
	reviewedMoveMismatch   = "does not match the resolved head harness fingerprint"
	reviewedMoveProofError = "protected benchmark move for package '" + reviewedMovePackage + "' could not be verified"
	reviewedMoveReadError  = "protected benchmark move policy for package '" + reviewedMovePackage + "' could not be read"
)

func TestBenchGateRequiresProtectedBenchmarkMoveEvidence(t *testing.T) {
	fixture := newBenchGateFixture(t, "benchpkg")
	copyReviewedMoveVerifier(t, &fixture)
	fixture.writeFile(".gitignore", "/.artifacts/\n")

	const benchmark = `package benchpkg_test

import (
	_ "embed"
	"testing"

	"github.com/ben-ranford/lopper/benchpkg"
)

//go:embed fixture.txt
var fixture string
var sink int

func BenchmarkValue(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink += benchpkg.Values[0] + len(fixture)
	}
}
`
	const moved = "package values\nvar Values = []int{3, 5}\n"
	const fixtureText = "fixed benchmark input\n"
	fixture.writeBenchmarkPackage("benchpkg", map[string]string{
		"values.go":     "package benchpkg\nvar Values = []int{3, 5}\n",
		"bench_test.go": benchmark,
		"fixture.txt":   fixtureText,
	})
	fixture.commit("base without reviewed move policy")
	unprotectedBase := strings.TrimSpace(fixture.git("rev-parse", "HEAD"))

	writeMove := func(fixture benchGateFixture) {
		fixture.writeFile("benchpkg/values/values.go", moved)
		fixture.writeFile("benchpkg/values.go", "package benchpkg\nimport \""+reviewedMoveTarget+"\"\nvar Values = values.Values\n")
	}
	// Pin the digest of the fixture independently of the gate's output. This
	// lets the same positive case exercise the full harness check on the base.
	const workload = "git-hash-object:f203c4288571ac5af8a5a033a1e3ee89935af72f"
	policy := ".github/benchmark-moves/" + strings.TrimPrefix(workload, "git-hash-object:") + ".json"
	mapping := reviewedMovePair{
		Before: reviewedMoveSymbol{Package: reviewedMovePackage, Name: "Values"},
		After:  reviewedMoveSymbol{Package: reviewedMoveTarget, Name: "Values"},
	}
	plan := reviewedMovePlan(t, mapping)

	fixture.git("switch", "--detach", unprotectedBase)
	fixture.writeFile(policy, plan)
	fixture.commit("record protected workload policy")
	protectedBase := strings.TrimSpace(fixture.git("rev-parse", "HEAD"))

	t.Run("protected policy retains actual metrics", func(t *testing.T) {
		fixture := fixture
		fixture.t = t
		writeMove(fixture)
		fixture.git("rm", "--", policy)
		fixture.commit("apply the approved move without a head policy")
		head := strings.TrimSpace(fixture.git("rev-parse", "HEAD"))
		output, code := runReviewedBenchmarkMove(t, fixture)
		if code != 0 {
			t.Fatalf("protected move failed (exit %d):\n%s", code, output)
		}
		if got := reviewedMoveWorkload(t, output, true); got != workload {
			t.Fatalf("approved workload = %s, want %s", got, workload)
		}
		assertReviewedBenchmarkMove(t, fixture, output, reviewedMoveReceipt{
			base: protectedBase, head: head, workload: workload, policy: policy, plan: plan, mapping: mapping,
		})
	})

	t.Run("head-only policy", func(t *testing.T) {
		fixture := fixture
		fixture.t = t
		fixture.git("switch", "--detach", unprotectedBase)
		writeMove(fixture)
		fixture.writeFile(policy, plan)
		fixture.commit("add move and policy on head")
		output := rejectedReviewedBenchmarkMove(t, fixture, reviewedMoveMismatch)
		if got := reviewedMoveWorkload(t, output, true); got != workload {
			t.Fatalf("head-only policy changed the workload identity: %s", got)
		}
		assertReportOnlyMove(t, fixture, 0, "1", reviewedMoveMismatch)
	})

	t.Run("unexpected protected policy entry", func(t *testing.T) {
		fixture := fixture
		fixture.t = t
		fixture.git("switch", "--detach", unprotectedBase)
		fixture.writeFile(policy+"/README", "The policy must be a file.\n")
		fixture.commit("record a directory at the protected policy path")
		writeMove(fixture)
		fixture.commit("apply move against the unexpected policy entry")
		assertReportOnlyMove(t, fixture, 2, "2", reviewedMoveReadError)
	})

	t.Run("invalid protected policy in report-only mode", func(t *testing.T) {
		fixture := fixture
		fixture.t = t
		fixture.git("switch", "--detach", protectedBase)
		fixture.writeFile(policy, "{")
		fixture.commit("record incomplete protected policy")
		writeMove(fixture)
		fixture.commit("apply move against incomplete policy")
		assertReportOnlyMove(t, fixture, 2, "2", reviewedMoveProofError)
	})

	for _, tc := range []struct {
		name, file, content, diagnostic string
		sameWorkload                    bool
		reportStatus                    string
	}{
		{"changed fixture", "benchpkg/fixture.txt", "changed benchmark input\n", reviewedMoveMismatch, false, ""},
		{"changed workload", "benchpkg/bench_test.go", strings.Replace(benchmark, "sink +=", "sink -=", 1), reviewedMoveMismatch, false, ""},
		{"changed initializer value", "benchpkg/values/values.go", strings.Replace(moved, "{3, 5}", "{3, 7}", 1), "typed initializer forms differ", true, "1"},
		{"unmapped explicit initializer", "benchpkg/values/values.go", moved + "func init() { _ = Values }\n", "has explicit init functions", true, "2"},
		{"incomplete initializer mapping", "benchpkg/values/values.go", moved + "var Extra = 7\n", "uncovered symbols", true, "2"},
		{"unverified implicit storage", "benchpkg/values/values.go", moved + "var Extra int\n", "unsupported implicit zero initialization", true, "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := fixture
			fixture.t = t
			fixture.git("switch", "--detach", protectedBase)
			writeMove(fixture)
			fixture.writeFile(tc.file, tc.content)
			fixture.commit(tc.name)
			output := rejectedReviewedBenchmarkMove(t, fixture, tc.diagnostic)
			if tc.reportStatus != "" {
				assertInitializerRejection(t, fixture, output, tc.diagnostic, tc.reportStatus)
			}
			if got := reviewedMoveWorkload(t, output, tc.sameWorkload); got != workload {
				t.Fatalf("base workload = %s, want %s", got, workload)
			}
		})
	}
}

func assertInitializerRejection(t *testing.T, fixture benchGateFixture, output, diagnostic, status string) {
	t.Helper()
	if !strings.Contains(output, reviewedMoveProofError) {
		t.Fatalf("did not reach the protected initializer verifier:\n%s", output)
	}
	exitCode := 2
	if status == "1" {
		exitCode = 0
	}
	assertReportOnlyMove(t, fixture, exitCode, status, diagnostic)
}

func assertReportOnlyMove(t *testing.T, fixture benchGateFixture, wantExit int, wantStatus, diagnostic string) {
	t.Helper()
	output, code := fixture.runBenchGateWithEnforcement("0")
	summary := readReviewedMoveArtifact(t, fixture, "memory-bench-summary.md")
	status := strings.TrimSpace(readReviewedMoveArtifact(t, fixture, "memory-bench-status.txt"))
	if code != wantExit || status != wantStatus || !strings.Contains(output, diagnostic) ||
		!strings.Contains(summary, "Comparison status: invalid") || strings.Contains(output, "Applied base benchmark definition") {
		t.Fatalf("report-only move returned exit %d, status %s:\n%s\n%s", code, status, summary, output)
	}
}

func copyReviewedMoveVerifier(t *testing.T, fixture *benchGateFixture) {
	t.Helper()
	for _, dir := range []string{"tools/benchinit", "internal/benchinit"} {
		files, err := filepath.Glob(repoPath(t, dir+"/*.go"))
		if err != nil {
			t.Fatalf("locate verifier sources in %s: %v", dir, err)
		}
		for _, file := range files {
			if !strings.HasSuffix(file, "_test.go") {
				fixture.copyFile(filepath.Join(dir, filepath.Base(file)))
			}
		}
	}
}

func reviewedMovePlan(t *testing.T, mapping reviewedMovePair) string {
	t.Helper()
	const externalBenchmarkVariant = reviewedMovePackage + "_test [" + reviewedMovePackage + ".test]"
	// Pin the digest of bench_test.go and fixture.txt so the regression test
	// compiles on revisions before the reviewed-move verifier exists.
	const harness = "sha256:1c7b8118755d8978c4ea1531b4b010be280122f45248bd4a3c3d11ae7c869b1b"
	plan := struct {
		Schema, Package, Selection string
		BaseChanged, HeadChanged   []string
		Initializers               []reviewedMovePair
		HeadAliases                []struct{ Alias, Target reviewedMoveSymbol }
		HarnessSources             struct{ Base, Head string }
	}{
		Schema:         "benchmark-initializer-move-v1",
		Package:        reviewedMovePackage,
		Selection:      reviewedMoveSelection,
		BaseChanged:    []string{reviewedMovePackage, externalBenchmarkVariant},
		HeadChanged:    []string{reviewedMovePackage, reviewedMoveTarget, externalBenchmarkVariant},
		Initializers:   []reviewedMovePair{mapping},
		HeadAliases:    []struct{ Alias, Target reviewedMoveSymbol }{{Alias: mapping.Before, Target: mapping.After}},
		HarnessSources: struct{ Base, Head string }{Base: harness, Head: harness},
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\n"
}

func runReviewedBenchmarkMove(t *testing.T, fixture benchGateFixture) (string, int) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(fixture.root, ".artifacts")); err != nil {
		t.Fatal(err)
	}
	return fixture.runBenchGate()
}

func rejectedReviewedBenchmarkMove(t *testing.T, fixture benchGateFixture, diagnostic string) string {
	t.Helper()
	output, code := runReviewedBenchmarkMove(t, fixture)
	if code != 2 || !strings.Contains(output, diagnostic) || strings.Contains(output, "Applied base benchmark definition") {
		t.Fatalf("expected rejection before measurement with %q (exit %d):\n%s", diagnostic, code, output)
	}
	if status := readReviewedMoveArtifact(t, fixture, "memory-bench-status.txt"); strings.TrimSpace(status) != "2" {
		t.Fatalf("invalid comparison recorded status %q", status)
	}
	summary := readReviewedMoveArtifact(t, fixture, "memory-bench-summary.md")
	if !strings.Contains(summary, "Comparison status: invalid") || strings.Contains(summary, "Reviewed benchmark move") {
		t.Fatalf("unexpected rejection summary:\n%s", summary)
	}
	for _, name := range []string{"bench-base.out", "bench-head.out"} {
		if _, err := os.Stat(filepath.Join(fixture.root, ".artifacts", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("rejected comparison unexpectedly produced %s: %v", name, err)
		}
	}
	return output
}

func reviewedMoveWorkload(t *testing.T, output string, equal bool) string {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)^Benchmark workload evidence: package=` + regexp.QuoteMeta(reviewedMovePackage) +
		` selection=` + regexp.QuoteMeta(reviewedMoveSelection) + ` base=(git-hash-object:[a-f0-9]+) head=(git-hash-object:[a-f0-9]+)$`)
	match := pattern.FindStringSubmatch(output)
	if len(match) != 3 || (match[1] == match[2]) != equal {
		t.Fatalf("expected workload equality %v:\n%s", equal, output)
	}
	return match[1]
}

// Decode the public policy and proof formats without importing the candidate
// verifier. The regression runner compiles this test against the base tree too.
type reviewedMoveSymbol struct{ Package, Name string }
type reviewedMovePair struct{ Before, After reviewedMoveSymbol }
type reviewedMoveSourcePair struct{ Symbols reviewedMovePair }
type reviewedMoveStorage struct {
	Symbol reviewedMoveSymbol
	Type   string
}

type reviewedMoveReceipt struct {
	base, head, workload, policy, plan string
	mapping                            reviewedMovePair
}

func assertReviewedBenchmarkMove(t *testing.T, fixture benchGateFixture, output string, receipt reviewedMoveReceipt) {
	t.Helper()
	if status := readReviewedMoveArtifact(t, fixture, "memory-bench-status.txt"); strings.TrimSpace(status) != "0" {
		t.Fatalf("approved comparison recorded status %q", status)
	}
	harnessPattern := regexp.MustCompile(`harness-fingerprint=(git-hash-object:[a-f0-9]+) `)
	metricPattern := regexp.MustCompile(`(?m)^BenchmarkValue(?:-[0-9]+)?\s+\d+\s+.*\sB/op\s+.*\sallocs/op$`)
	harness := make(map[string]string)
	for _, role := range []string{"base", "head"} {
		artifact := readReviewedMoveArtifact(t, fixture, "bench-"+role+".out")
		match := harnessPattern.FindStringSubmatch(artifact)
		if len(match) != 2 || !metricPattern.MatchString(artifact) ||
			!strings.Contains(artifact, "Applied "+role+" benchmark definition: package="+reviewedMovePackage+" selection="+reviewedMoveSelection) {
			t.Fatalf("missing %s metrics or invocation identity:\n%s", role, artifact)
		}
		harness[role] = match[1]
	}
	if harness["base"] == harness["head"] {
		t.Fatal("approved move lost the two original harness identities")
	}

	planDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(receipt.plan)))
	proofDigest := reviewedMoveProofDigest(t, output, planDigest, receipt)
	policyBlob := strings.TrimSpace(fixture.git("rev-parse", receipt.base+":"+receipt.policy))
	summary := readReviewedMoveArtifact(t, fixture, "memory-bench-summary.md")
	for _, want := range []string{
		"Result: memory benchmark gate passed.", "| Base B/op | Head B/op |", "BenchmarkValue",
		"Reviewed benchmark move for " + reviewedMovePackage + " (" + reviewedMoveSelection + ")",
		"- Base " + receipt.base + ", harness " + harness["base"],
		"- Head " + receipt.head + ", harness " + harness["head"],
		"- Workload " + receipt.workload,
		"- Base policy " + receipt.policy + ", blob " + policyBlob + ", " + planDigest,
		"- Verified compiler proof " + proofDigest,
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("missing %q from approved comparison summary:\n%s", want, summary)
		}
	}
}

func reviewedMoveProofDigest(t *testing.T, output, planDigest string, receipt reviewedMoveReceipt) string {
	t.Helper()
	const schema = "benchmark-typed-initializer-proof-v1"
	start := strings.Index(output, "{\n  \"Schema\": \""+schema+"\",")
	if start < 0 {
		t.Fatalf("missing compiler proof:\n%s", output)
	}
	proofAndLog := output[start:]
	decoder := json.NewDecoder(strings.NewReader(proofAndLog))
	var proof struct {
		Schema, Package, Selection, PlanSHA256, BaseRevision, HeadRevision string
		TypedInitializers                                                  struct{ Initializers []reviewedMoveSourcePair }
		HeadAliases                                                        []reviewedMoveSourcePair
		RetainedBasicStorage                                               []reviewedMoveStorage
	}
	if err := decoder.Decode(&proof); err != nil {
		t.Fatal(err)
	}
	if proof.Schema != schema || proof.Package != reviewedMovePackage || proof.Selection != reviewedMoveSelection ||
		proof.BaseRevision != receipt.base || proof.HeadRevision != receipt.head || proof.PlanSHA256 != planDigest ||
		len(proof.TypedInitializers.Initializers) != 1 || proof.TypedInitializers.Initializers[0].Symbols != receipt.mapping ||
		len(proof.HeadAliases) != 1 || proof.HeadAliases[0].Symbols != receipt.mapping {
		t.Fatalf("unexpected protected compiler proof: %+v", proof)
	}
	const external = reviewedMovePackage + "_test"
	wantStorage := []reviewedMoveStorage{{reviewedMoveSymbol{external, "fixture"}, "string"}, {reviewedMoveSymbol{external, "sink"}, "int"}}
	if !slices.Equal(proof.RetainedBasicStorage, wantStorage) {
		t.Fatalf("retained storage = %+v, want %+v", proof.RetainedBasicStorage, wantStorage)
	}
	end := int(decoder.InputOffset())
	if end >= len(proofAndLog) || proofAndLog[end] != '\n' {
		t.Fatal("compiler proof is missing its terminating newline")
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(proofAndLog[:end+1])))
}

func readReviewedMoveArtifact(t *testing.T, fixture benchGateFixture, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixture.root, ".artifacts", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
