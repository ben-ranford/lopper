package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/benchinit"
)

func TestHarnessSourcesRejectUnavailableCompilerEvidence(t *testing.T) {
	const target = "example.org/fixture"
	before := &compilerSide{inventory: initInventory{Package: target}}
	if _, err := verifyHarnessSources(t.Context(), harnessSourceDigests{}, before, before); err == nil ||
		!strings.Contains(err.Error(), "no compiler-selected harness sources") {
		t.Fatalf("wanted missing test source rejection, got %v", err)
	}
	before.variants = map[string]packageRecord{target: {
		Variant: target, ForTest: target, Opaque: []string{"native inputs"},
	}}
	if _, err := before.harnessSourcesDigest(t.Context()); err == nil || !strings.Contains(err.Error(), "no supported Go source inventory") {
		t.Fatalf("wanted opaque input rejection, got %v", err)
	}
}

func TestHarnessInputsUseTheCompilerSelectedGoRole(t *testing.T) {
	const variant = "example.org/fixture [example.org/fixture.test]"
	testDigest := sha256Digest([]byte("ordinary test"))
	embedDigest := sha256Digest([]byte("test fixture"))
	entry := packageRecord{Variant: variant, Inputs: []inputRecord{
		{Kind: "go", Path: "example_test.go", SHA256: testDigest},
		{Kind: "embed", Path: "fixture.txt", SHA256: embedDigest},
		{Kind: "go", Path: "example.go", SHA256: sha256Digest([]byte("production implementation"))},
	}}
	want := []benchinit.HarnessSource{
		{Variant: variant, Kind: "test", Path: "example_test.go", SHA256: testDigest},
		{Variant: variant, Kind: "embed", Path: "fixture.txt", SHA256: embedDigest},
	}
	if got := harnessInputs(entry, compilerPackage{}); !slices.Equal(got, want) {
		t.Fatalf("selected raw Go inputs are %v, want %v", got, want)
	}
	compiled := compilerPackage{CompiledGoFiles: []string{"example.go"}}
	if got := harnessInputs(entry, compiled); !slices.Equal(got, want[1:]) {
		t.Fatalf("unselected raw test files entered the compiled fingerprint: %v", got)
	}
}
