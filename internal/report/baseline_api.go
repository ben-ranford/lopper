package report

import (
	"time"

	reportbaseline "github.com/ben-ranford/lopper/internal/report/baseline"
)

type (
	BaselineSnapshotMetadata = reportbaseline.SnapshotMetadata
	BaselineStoreDiagnostic  = reportbaseline.StoreDiagnostic
	BaselineCatalog          = reportbaseline.Catalog
)

func ListBaselineSnapshots(dir string, limit int) (BaselineCatalog, error) {
	return reportbaseline.List(dir, limit)
}

func InspectBaselineSnapshot(dir, key string) (BaselineSnapshotMetadata, error) {
	return reportbaseline.Inspect(dir, key)
}

var (
	ErrBaselineMissing                 = reportbaseline.ErrMissing
	ErrBaselineAmbiguousIdentityBridge = reportbaseline.ErrAmbiguousIdentityBridge
)

func ApplyBaseline(current, baseline Report) (Report, error) {
	return reportbaseline.Apply(current, baseline)
}

func ApplyBaselineWithKeys(current, baseline Report, baselineKey, currentKey string) (Report, error) {
	return reportbaseline.ApplyWithKeys(current, baseline, baselineKey, currentKey)
}

func ComputeBaselineComparisonChecked(current, baseline Report) (BaselineComparison, error) {
	return reportbaseline.CompareChecked(current, baseline)
}

func ComputeBaselineComparison(current, baseline Report) BaselineComparison {
	return reportbaseline.Compare(current, baseline)
}

type DependencyInstancePair = reportbaseline.DependencyInstancePair

func PairDependencyInstances(current, baseline []DependencyReport) []DependencyInstancePair {
	return reportbaseline.PairDependencyInstances(current, baseline)
}

func PairDependencyInstancesChecked(current, baseline []DependencyReport) ([]DependencyInstancePair, error) {
	return reportbaseline.PairDependencyInstancesChecked(current, baseline)
}

func DependencyVersionlessKey(dep DependencyReport) string {
	return reportbaseline.DependencyVersionlessKey(dep)
}

func DependencyPairingOrderKey(dep DependencyReport) string {
	return reportbaseline.DependencyPairingOrderKey(dep)
}

func BaselineRuntimeDeltasForDependencies(dependencies []DependencyReport, comparison *BaselineComparison) []*RuntimeDelta {
	return reportbaseline.RuntimeDeltasForDependencies(dependencies, comparison)
}

func WastePercent(summary *Summary) (float64, bool) {
	return reportbaseline.WastePercent(summary)
}

const BaselineSnapshotSchemaVersion = reportbaseline.SnapshotSchemaVersion

var (
	ErrBaselineAlreadyExists   = reportbaseline.ErrAlreadyExists
	ErrBaselineKeyMismatch     = reportbaseline.ErrKeyMismatch
	ErrIncompleteUsageCoverage = reportbaseline.ErrIncompleteUsageCoverage
)

type BaselineSnapshot = reportbaseline.Snapshot

func Load(path string) (Report, error) {
	return reportbaseline.Load(path)
}

func LoadWithKey(path string) (Report, string, error) {
	return reportbaseline.LoadWithKey(path)
}

func LoadSnapshot(dir, key string) (Report, string, string, error) {
	return reportbaseline.LoadSnapshot(dir, key)
}

func ValidateBaselineSnapshotKey(requestedKey, storedKey string) error {
	return reportbaseline.ValidateSnapshotKey(requestedKey, storedKey)
}

func SaveSnapshot(dir, key string, rep Report, now time.Time) (string, error) {
	return reportbaseline.SaveSnapshot(dir, key, rep, now)
}

func BaselineSnapshotPath(dir, key string) string {
	return reportbaseline.SnapshotPath(dir, key)
}

func ResolveBaselineSnapshotPath(dir, key string) string {
	return reportbaseline.ResolveSnapshotPath(dir, key)
}
