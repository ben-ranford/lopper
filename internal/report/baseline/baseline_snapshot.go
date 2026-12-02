package baseline

import (
	"errors"
	"fmt"
	"strings"
	"time"

	baselineutil "github.com/ben-ranford/lopper/internal/baseline"

	"github.com/ben-ranford/lopper/internal/report/internal/domain"
	"github.com/ben-ranford/lopper/internal/report/model"
)

const BaselineSnapshotSchemaVersion = baselineutil.SnapshotSchemaVersion

var ErrBaselineAlreadyExists = errors.New("baseline snapshot already exists")

var ErrBaselineKeyMismatch = errors.New("baseline snapshot key does not match requested key")

var ErrIncompleteUsageCoverage = errors.New("baseline snapshot cannot be saved from incomplete usage coverage")

type BaselineSnapshot = baselineutil.Snapshot[model.Report]

var baselineSnapshots = baselineutil.SnapshotStore[model.Report]{
	Repair:            repairSnapshotReport,
	Normalize:         normalizeSnapshotReport,
	UnsupportedSchema: unsupportedBaselineSnapshotSchemaError,
	ValidateKey:       ValidateBaselineSnapshotKey,
	ExistsErr:         ErrBaselineAlreadyExists,
}

func Load(path string) (model.Report, error) {
	rep, _, err := LoadWithKey(path)
	if err != nil {
		return model.Report{}, err
	}
	return rep, nil
}

func LoadWithKey(path string) (model.Report, string, error) {
	return baselineutil.LoadConfiguredSnapshot(path, baselineSnapshots)
}

func LoadSnapshot(dir, key string) (model.Report, string, string, error) {
	return baselineutil.LoadConfiguredStoreSnapshot(dir, key, baselineutil.MaxSnapshotBytes, baselineSnapshots)
}

func ValidateBaselineSnapshotKey(requestedKey, storedKey string) error {
	return baselineutil.ValidateSnapshotKey(requestedKey, storedKey, ErrBaselineKeyMismatch)
}

func SaveSnapshot(dir, key string, rep model.Report, now time.Time) (string, error) {
	if hasIncompleteUsageCoverage(rep) {
		return "", ErrIncompleteUsageCoverage
	}
	return baselineutil.SaveConfiguredSnapshot(dir, key, now, rep, baselineSnapshots)
}

func BaselineSnapshotPath(dir, key string) string {
	return baselineutil.SnapshotPath(dir, key)
}

func ResolveBaselineSnapshotPath(dir, key string) string {
	return baselineutil.ResolveSnapshotPath(dir, key)
}

func newBaselineSnapshot(key string, rep model.Report, now time.Time) BaselineSnapshot {
	return baselineutil.NewConfiguredSnapshot(key, rep, now, baselineSnapshots)
}

func normalizeSnapshotReport(rep model.Report) model.Report {
	normalized := rep
	normalized.Dependencies = baselineutil.SortedCopyByStrings(rep.Dependencies, func(dependency model.DependencyReport) string { return dependency.Language }, func(dependency model.DependencyReport) string { return dependency.Name })
	normalized = repairSnapshotReport(normalized)
	if strings.TrimSpace(normalized.SchemaVersion) == "" {
		normalized.SchemaVersion = model.SchemaVersion
	}
	return normalized
}

func repairSnapshotReport(rep model.Report) model.Report {
	repaired := rep
	domain.FinalizeDerivedState(&repaired)
	return repaired
}

func unsupportedBaselineSnapshotSchemaError(version string) error {
	return fmt.Errorf("unsupported baseline schema version: %s", version)
}

func hasIncompleteUsageCoverage(rep model.Report) bool {
	if rep.UsageIncomplete {
		return true
	}
	for _, dependency := range rep.Dependencies {
		if dependency.UsageIncomplete {
			return true
		}
	}
	return false
}
