package report

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	baselineutil "github.com/ben-ranford/lopper/internal/baseline"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestReportBaselineSnapshotFacade(t *testing.T) {
	const key = "label:weekly"
	dir := t.TempDir()
	now := time.Date(2026, 4, 5, 10, 0, 0, 0, time.UTC)
	fixture := Report{RepoPath: ".", SchemaVersion: SchemaVersion, GeneratedAt: now, Dependencies: []DependencyReport{{Name: "sample", TotalExportsCount: 2}}}
	path, err := SaveSnapshot(dir, key, fixture, now)
	if err != nil || path != BaselineSnapshotPath(dir, key) || path != ResolveBaselineSnapshotPath(dir, key) {
		t.Fatalf("unexpected snapshot destination %q: %v", path, err)
	}
	loaded, err := Load(path)
	if err != nil || loaded.Summary == nil || loaded.Summary.TotalExportsCount != 2 {
		t.Fatalf("unexpected loaded snapshot %#v: %v", loaded, err)
	}
	if _, got, err := LoadWithKey(path); err != nil || got != key {
		t.Fatalf("unexpected explicit snapshot key %q: %v", got, err)
	}
	if _, got, resolved, err := LoadSnapshot(dir, key); err != nil || got != key || resolved != path {
		t.Fatalf("unexpected stored snapshot key %q and file %q: %v", got, resolved, err)
	}
	metadata, err := InspectBaselineSnapshot(dir, key)
	if err != nil || metadata.Key != key || metadata.ReportSchemaVersion != SchemaVersion {
		t.Fatalf("unexpected snapshot metadata %#v: %v", metadata, err)
	}
	catalog, err := ListBaselineSnapshots(dir, 1)
	if err != nil || len(catalog.Snapshots) != 1 || catalog.Snapshots[0].Key != key {
		t.Fatalf("unexpected snapshot catalog %#v: %v", catalog, err)
	}
	if err := ValidateBaselineSnapshotKey(key, "label:other"); !errors.Is(err, ErrBaselineKeyMismatch) {
		t.Fatalf("expected the established snapshot key error, got %v", err)
	}
	if _, err := SaveSnapshot(dir, key, fixture, now); !errors.Is(err, ErrBaselineAlreadyExists) {
		t.Fatalf("expected the established duplicate snapshot error, got %v", err)
	}
}

func TestLoadWithKeyPreservesOversizedExplicitBaselineCompatibility(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversized-explicit.json")
	content := `{"schemaVersion":"0.1.0","generatedAt":"2026-01-01T00:00:00Z","repoPath":".","dependencies":[]}`
	testutil.MustWritePaddedFile(t, path, content, baselineutil.MaxSnapshotBytes+1)

	rep, key, err := LoadWithKey(path)
	if err != nil {
		t.Fatalf("load oversized explicit baseline: %v", err)
	}
	if key != "" || rep.RepoPath != "." {
		t.Fatalf("unexpected oversized explicit baseline: key=%q report=%#v", key, rep)
	}
}

func TestReportBaselineComparisonFacade(t *testing.T) {
	before := Report{Dependencies: []DependencyReport{{Name: "sample", Language: "go", UsedExportsCount: 1, TotalExportsCount: 2, UsedPercent: 50}}}
	after := Report{Dependencies: []DependencyReport{{Name: "sample", Language: "go", TotalExportsCount: 2}}}
	result, err := ApplyBaseline(after, before)
	if err != nil || result.WasteIncreasePercent == nil || *result.WasteIncreasePercent != 50 {
		t.Fatalf("expected one loss of use, got %#v: %v", result.WasteIncreasePercent, err)
	}
	unchecked := ComputeBaselineComparison(after, before)
	checked, err := ComputeBaselineComparisonChecked(after, before)
	if err != nil || len(checked.Dependencies) != 1 || checked.SummaryDelta != unchecked.SummaryDelta {
		t.Fatalf("unexpected checked and unchecked comparison: %#v and %#v (%v)", checked, unchecked, err)
	}
	if got, ok := WastePercent(result.Summary); !ok || got != 100 {
		t.Fatalf("expected total waste after losing the only export use, got %v and %t", got, ok)
	}
	if paired := PairDependencyInstances(after.Dependencies, before.Dependencies); len(paired) != 1 || !paired[0].HasCurrent || !paired[0].HasBaseline {
		t.Fatalf("expected one matched dependency, got %#v", paired)
	}
	if pairs, err := PairDependencyInstancesChecked(after.Dependencies, before.Dependencies); err != nil || len(pairs) != 1 {
		t.Fatalf("expected the checked pairing to match, got %#v (%v)", pairs, err)
	}
	dep := after.Dependencies[0]
	if DependencyVersionlessKey(dep) != "go\x00sample" || DependencyPairingOrderKey(dep) == "" {
		t.Fatalf("unexpected dependency matching keys for %#v", dep)
	}
	if aligned := BaselineRuntimeDeltasForDependencies(after.Dependencies, &checked); len(aligned) != 1 || aligned[0] != nil {
		t.Fatalf("expected one aligned empty runtime delta, got %v", aligned)
	}
}
