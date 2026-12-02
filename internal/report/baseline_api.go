package report

import (
	"time"

	reportbaseline "github.com/ben-ranford/lopper/internal/report/baseline"
)

type (
	BaselineSnapshotMetadata = reportbaseline.BaselineSnapshotMetadata
	BaselineStoreDiagnostic  = reportbaseline.BaselineStoreDiagnostic
	BaselineCatalog          = reportbaseline.BaselineCatalog
)

func ListBaselineSnapshots(dir string, limit int) (BaselineCatalog, error) {
	return reportbaseline.ListBaselineSnapshots(dir, limit)
}

func InspectBaselineSnapshot(dir, key string) (BaselineSnapshotMetadata, error) {
	return reportbaseline.InspectBaselineSnapshot(dir, key)
}

var (
	ErrBaselineMissing                 = reportbaseline.ErrBaselineMissing
	ErrBaselineAmbiguousIdentityBridge = reportbaseline.ErrBaselineAmbiguousIdentityBridge
)

func ApplyBaseline(current, baseline Report) (Report, error) {
	return reportbaseline.ApplyBaseline(current, baseline)
}

func ApplyBaselineWithKeys(current, baseline Report, baselineKey, currentKey string) (Report, error) {
	return reportbaseline.ApplyBaselineWithKeys(current, baseline, baselineKey, currentKey)
}

func ComputeBaselineComparisonChecked(current, baseline Report) (BaselineComparison, error) {
	return reportbaseline.ComputeBaselineComparisonChecked(current, baseline)
}

func ComputeBaselineComparison(current, baseline Report) BaselineComparison {
	return reportbaseline.ComputeBaselineComparison(current, baseline)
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
	return reportbaseline.BaselineRuntimeDeltasForDependencies(dependencies, comparison)
}

func WastePercent(summary *Summary) (float64, bool) {
	return reportbaseline.WastePercent(summary)
}

const BaselineSnapshotSchemaVersion = reportbaseline.BaselineSnapshotSchemaVersion

var (
	ErrBaselineAlreadyExists   = reportbaseline.ErrBaselineAlreadyExists
	ErrBaselineKeyMismatch     = reportbaseline.ErrBaselineKeyMismatch
	ErrIncompleteUsageCoverage = reportbaseline.ErrIncompleteUsageCoverage
)

type BaselineSnapshot = reportbaseline.BaselineSnapshot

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
	return reportbaseline.ValidateBaselineSnapshotKey(requestedKey, storedKey)
}

func SaveSnapshot(dir, key string, rep Report, now time.Time) (string, error) {
	return reportbaseline.SaveSnapshot(dir, key, rep, now)
}

func BaselineSnapshotPath(dir, key string) string {
	return reportbaseline.BaselineSnapshotPath(dir, key)
}

func ResolveBaselineSnapshotPath(dir, key string) string {
	return reportbaseline.ResolveBaselineSnapshotPath(dir, key)
}
