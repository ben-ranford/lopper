package dashboard

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	baselineutil "github.com/ben-ranford/lopper/internal/baseline"
)

const BaselineSnapshotSchemaVersion = baselineutil.SnapshotSchemaVersion

var ErrBaselineAlreadyExists = errors.New("dashboard baseline snapshot already exists")

var ErrBaselineKeyMismatch = errors.New("dashboard baseline snapshot key does not match requested key")

type BaselineSnapshot = baselineutil.Snapshot[Report]

var baselineSnapshots = baselineutil.SnapshotStore[Report]{
	Repair:            repairSnapshotReport,
	Normalize:         normalizeSnapshotReport,
	UnsupportedSchema: unsupportedBaselineSnapshotSchemaError,
	ValidateKey:       validateBaselineSnapshotKey,
	ExistsErr:         ErrBaselineAlreadyExists,
}

func Load(path string) (Report, error) {
	rep, _, err := LoadWithKey(path)
	if err != nil {
		return Report{}, err
	}
	return rep, nil
}

func LoadWithKey(path string) (Report, string, error) {
	return baselineutil.LoadConfiguredSnapshot(path, baselineSnapshots)
}

func LoadSnapshot(dir, key string) (Report, string, string, error) {
	return baselineutil.LoadConfiguredStoreSnapshot(dir, key, baselineutil.MaxSnapshotBytes, baselineSnapshots)
}

func SaveSnapshot(dir, key string, rep Report, now time.Time) (string, error) {
	return baselineutil.SaveConfiguredSnapshot(dir, key, now, rep, baselineSnapshots)
}

func BaselineSnapshotPath(dir, key string) string {
	return baselineutil.SnapshotPath(dir, key)
}

func ResolveBaselineSnapshotPath(dir, key string) string {
	return baselineutil.ResolveSnapshotPath(dir, key)
}

func ApplyBaselineWithKeys(current, baseline Report, baselineKey, currentKey string) (Report, error) {
	comparison := ComputeBaselineComparison(current, baseline)
	comparison.BaselineKey = strings.TrimSpace(baselineKey)
	comparison.CurrentKey = strings.TrimSpace(currentKey)
	current.RemediationItems = annotateRemediationItems(current.RemediationItems, comparison)
	current.BaselineComparison = &comparison
	return current, nil
}

// ComparableWasteIncrease returns the percentage-point change in waste candidates
// across repositories with successful results in both reports.
func (comparison *BaselineComparison) ComparableWasteIncrease() *float64 {
	if comparison == nil {
		return nil
	}
	return comparison.comparableWasteIncrease
}

func ComputeBaselineComparison(current, baseline Report) BaselineComparison {
	if current.Summary == (Summary{}) {
		current.Summary = computeSummary(current)
	}
	if baseline.Summary == (Summary{}) {
		baseline.Summary = computeSummary(baseline)
	}

	currentByKey := make(map[string]RepoResult, len(current.Repos))
	for _, repo := range current.Repos {
		currentByKey[repoKey(repo)] = repo
	}
	baselineByKey := make(map[string]RepoResult, len(baseline.Repos))
	for _, repo := range baseline.Repos {
		baselineByKey[repoKey(repo)] = repo
	}

	keys := make([]string, 0, len(currentByKey)+len(baselineByKey))
	seen := make(map[string]struct{}, len(currentByKey)+len(baselineByKey))
	for key := range currentByKey {
		keys = append(keys, key)
		seen[key] = struct{}{}
	}
	for key := range baselineByKey {
		if _, ok := seen[key]; ok {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	comparison := BaselineComparison{
		comparableWasteIncrease: comparableWasteIncrease(current.Repos, baseline.Repos),
		SummaryDelta: SummaryDelta{
			TotalReposDelta:                  current.Summary.TotalRepos - baseline.Summary.TotalRepos,
			TotalDepsDelta:                   current.Summary.TotalDeps - baseline.Summary.TotalDeps,
			TotalWasteCandidatesDelta:        current.Summary.TotalWasteCandidates - baseline.Summary.TotalWasteCandidates,
			CrossRepoDuplicatesDelta:         current.Summary.CrossRepoDuplicates - baseline.Summary.CrossRepoDuplicates,
			CriticalCVEsDelta:                current.Summary.CriticalCVEs - baseline.Summary.CriticalCVEs,
			VulnerabilityFindingsDelta:       current.Summary.VulnerabilityFindings - baseline.Summary.VulnerabilityFindings,
			ReachableVulnerabilitiesDelta:    current.Summary.ReachableVulnerabilities - baseline.Summary.ReachableVulnerabilities,
			ReposWithRuntimeTraceDataDelta:   current.Summary.ReposWithRuntimeTraceData - baseline.Summary.ReposWithRuntimeTraceData,
			ReposWithRuntimeRegressionsDelta: current.Summary.ReposWithRuntimeRegressions - baseline.Summary.ReposWithRuntimeRegressions,
		},
	}

	for _, key := range keys {
		curr, hasCurrent := currentByKey[key]
		base, hasBaseline := baselineByKey[key]
		delta, ok := computeRepoDelta(curr, hasCurrent, base, hasBaseline)
		if !ok {
			continue
		}
		comparison.RepoDeltas = append(comparison.RepoDeltas, delta)
		switch delta.Kind {
		case RepoDeltaAdded:
			comparison.Added = append(comparison.Added, delta)
		case RepoDeltaRemoved:
			comparison.Removed = append(comparison.Removed, delta)
		case RepoDeltaChanged:
			comparison.Changed = append(comparison.Changed, delta)
		}
	}
	comparison.RemediationItemDeltas,
		comparison.NewRemediationItems,
		comparison.RegressedRemediationItems,
		comparison.ExistingRemediationItems,
		comparison.RemovedRemediationItems = compareRemediationItems(current.RemediationItems, baseline.RemediationItems)

	return comparison
}

type comparableRepoKey struct {
	localName     string
	localPath     string
	remoteURL     string
	revisionKind  string
	revisionValue string
}

func comparableWasteIncrease(current, baseline []RepoResult) *float64 {
	currentByKey := comparableReposByKey(current)
	baselineByKey := comparableReposByKey(baseline)
	var currentDependencies, baselineDependencies, currentCandidates, baselineCandidates int
	for key, curr := range currentByKey {
		base := baselineByKey[key]
		if curr == nil || base == nil || curr.Error != "" || base.Error != "" {
			continue
		}
		currentDependencies += curr.DependencyCount
		baselineDependencies += base.DependencyCount
		currentCandidates += curr.WasteCandidateCount
		baselineCandidates += base.WasteCandidateCount
	}
	if currentDependencies <= 0 || baselineDependencies <= 0 {
		return nil
	}
	increase := 100 * (float64(currentCandidates)/float64(currentDependencies) - float64(baselineCandidates)/float64(baselineDependencies))
	return &increase
}

func comparableReposByKey(repos []RepoResult) map[comparableRepoKey]*RepoResult {
	index := make(map[comparableRepoKey]*RepoResult, len(repos))
	for i := range repos {
		repo := &repos[i]
		key := comparableRepoKey{
			remoteURL:     repo.RepoURL,
			revisionKind:  repo.Revision.Kind(),
			revisionValue: repo.Revision.Value(),
		}
		if key.remoteURL == "" {
			if repo.Path == "" {
				continue
			}
			key.localName = repo.Name
			key.localPath = repo.Path
			// Preserve relative paths and avoid folding away a possible symlink traversal.
			if !strings.Contains("/"+filepath.ToSlash(repo.Path)+"/", "/../") {
				key.localPath = filepath.Clean(repo.Path)
			}
		}
		if _, duplicate := index[key]; duplicate {
			index[key] = nil
			continue
		}
		index[key] = repo
	}
	return index
}

func computeRepoDelta(curr RepoResult, hasCurrent bool, base RepoResult, hasBaseline bool) (RepoDelta, bool) {
	name := curr.Name
	path := curr.Path
	if !hasCurrent {
		name = base.Name
		path = base.Path
	}

	delta := RepoDelta{
		Name: name,
		Path: path,
	}

	switch {
	case hasCurrent && !hasBaseline:
		delta.Kind = RepoDeltaAdded
		delta.DependencyCountDelta = curr.DependencyCount
		delta.WasteCandidateCountDelta = curr.WasteCandidateCount
		delta.WasteCandidatePercentDelta = curr.WasteCandidatePercent
		delta.CriticalCVEsDelta = curr.CriticalCVEs
		delta.VulnerabilityFindingsDelta = curr.VulnerabilityFindings
		delta.ReachableVulnerabilitiesDelta = curr.ReachableVulnerabilities
		delta.DeniedLicenseCountDelta = curr.DeniedLicenseCount
		delta.RuntimeRegressionCountDelta = curr.RuntimeRegressionCount
		delta.RuntimeImprovementCountDelta = curr.RuntimeImprovementCount
		delta.CurrentError = curr.Error
		return delta, true
	case !hasCurrent && hasBaseline:
		delta.Kind = RepoDeltaRemoved
		delta.DependencyCountDelta = -base.DependencyCount
		delta.WasteCandidateCountDelta = -base.WasteCandidateCount
		delta.WasteCandidatePercentDelta = -base.WasteCandidatePercent
		delta.CriticalCVEsDelta = -base.CriticalCVEs
		delta.VulnerabilityFindingsDelta = -base.VulnerabilityFindings
		delta.ReachableVulnerabilitiesDelta = -base.ReachableVulnerabilities
		delta.DeniedLicenseCountDelta = -base.DeniedLicenseCount
		delta.RuntimeRegressionCountDelta = -base.RuntimeRegressionCount
		delta.RuntimeImprovementCountDelta = -base.RuntimeImprovementCount
		delta.BaselineError = base.Error
		return delta, true
	default:
		delta.Kind = RepoDeltaChanged
		delta.DependencyCountDelta = curr.DependencyCount - base.DependencyCount
		delta.WasteCandidateCountDelta = curr.WasteCandidateCount - base.WasteCandidateCount
		delta.WasteCandidatePercentDelta = curr.WasteCandidatePercent - base.WasteCandidatePercent
		delta.CriticalCVEsDelta = curr.CriticalCVEs - base.CriticalCVEs
		delta.VulnerabilityFindingsDelta = curr.VulnerabilityFindings - base.VulnerabilityFindings
		delta.ReachableVulnerabilitiesDelta = curr.ReachableVulnerabilities - base.ReachableVulnerabilities
		delta.DeniedLicenseCountDelta = curr.DeniedLicenseCount - base.DeniedLicenseCount
		delta.RuntimeRegressionCountDelta = curr.RuntimeRegressionCount - base.RuntimeRegressionCount
		delta.RuntimeImprovementCountDelta = curr.RuntimeImprovementCount - base.RuntimeImprovementCount
		delta.CurrentError = curr.Error
		delta.BaselineError = base.Error
		if delta.DependencyCountDelta == 0 &&
			delta.WasteCandidateCountDelta == 0 &&
			delta.WasteCandidatePercentDelta == 0 &&
			delta.CriticalCVEsDelta == 0 &&
			delta.VulnerabilityFindingsDelta == 0 &&
			delta.ReachableVulnerabilitiesDelta == 0 &&
			delta.DeniedLicenseCountDelta == 0 &&
			delta.RuntimeRegressionCountDelta == 0 &&
			delta.RuntimeImprovementCountDelta == 0 &&
			strings.TrimSpace(curr.Error) == strings.TrimSpace(base.Error) {
			return RepoDelta{}, false
		}
		return delta, true
	}
}

func repoKey(repo RepoResult) string {
	return repo.Name + "\x00" + repo.Path
}

func computeSummary(rep Report) Summary {
	return Summary{
		TotalRepos:                len(rep.Repos),
		TotalDeps:                 sumRepoField(rep.Repos, func(repo RepoResult) int { return repo.DependencyCount }),
		TotalWasteCandidates:      sumRepoField(rep.Repos, func(repo RepoResult) int { return repo.WasteCandidateCount }),
		CrossRepoDuplicates:       len(rep.CrossRepoDeps),
		CriticalCVEs:              sumRepoField(rep.Repos, func(repo RepoResult) int { return repo.CriticalCVEs }),
		VulnerabilityFindings:     sumRepoField(rep.Repos, func(repo RepoResult) int { return repo.VulnerabilityFindings }),
		ReachableVulnerabilities:  sumRepoField(rep.Repos, func(repo RepoResult) int { return repo.ReachableVulnerabilities }),
		ReposWithRuntimeTraceData: countRepoField(rep.Repos, func(repo RepoResult) bool { return repo.RuntimeTraceData }),
		ReposWithRuntimeRegressions: countRepoField(rep.Repos, func(repo RepoResult) bool {
			return repo.RuntimeTraceData && repo.RuntimeRegressionCount > 0
		}),
	}
}

func sumRepoField(repos []RepoResult, selector func(RepoResult) int) int {
	total := 0
	for _, repo := range repos {
		total += selector(repo)
	}
	return total
}

func countRepoField(repos []RepoResult, selector func(RepoResult) bool) int {
	total := 0
	for _, repo := range repos {
		if selector(repo) {
			total++
		}
	}
	return total
}

func validateBaselineSnapshotKey(requestedKey, storedKey string) error {
	return baselineutil.ValidateSnapshotKey(requestedKey, storedKey, ErrBaselineKeyMismatch)
}

func unsupportedBaselineSnapshotSchemaError(version string) error {
	return fmt.Errorf("unsupported dashboard baseline schema version: %s", version)
}

func normalizeSnapshotReport(rep Report) Report {
	normalized := rep
	normalized.Repos = baselineutil.SortedCopyByStrings(rep.Repos, func(repo RepoResult) string { return repo.Name }, func(repo RepoResult) string { return repo.Path })
	normalized.RemediationItems = dedupeAndSortRemediationItems(rep.RemediationItems)
	return repairSnapshotReport(normalized)
}

func repairSnapshotReport(rep Report) Report {
	repaired := rep
	if repaired.Summary == (Summary{}) {
		repaired.Summary = computeSummary(repaired)
	}
	return repaired
}
