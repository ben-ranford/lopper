package thresholds

import "github.com/ben-ranford/lopper/internal/report"

// PrependPolicySource gives source the highest precedence and retains the first
// occurrence of every other source in order. Source names are exact identifiers:
// whitespace and empty names are preserved. The result never aliases sources.
func PrependPolicySource(source string, sources []string) []string {
	out := []string{source}
	seen := map[string]struct{}{source: {}}
	for _, item := range sources {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

// PolicyTrace returns provenance in the order used by the analysis reports.
func (o *Overrides) PolicyTrace(source string) []report.PolicyMergeTrace {
	fields := [...]struct {
		name     string
		supplied bool
	}{
		{"thresholds.fail_on_increase_percent", o.FailOnIncreasePercent != nil},
		{"thresholds.low_confidence_warning_percent", o.LowConfidenceWarningPercent != nil},
		{"thresholds.min_usage_percent_for_recommendations", o.MinUsagePercentForRecommendations != nil},
		{"thresholds.max_uncertain_import_count", o.MaxUncertainImportCount != nil},
		{"thresholds.reachable_vulnerability_priority", o.ReachableVulnerabilityPriority != nil},
		{"thresholds.lockfile_drift_policy", o.LockfileDriftPolicy != nil},
		{"removal_candidate_weights.usage", o.RemovalCandidateWeightUsage != nil},
		{"removal_candidate_weights.impact", o.RemovalCandidateWeightImpact != nil},
		{"removal_candidate_weights.confidence", o.RemovalCandidateWeightConfidence != nil},
		{"license.deny", o.suppliesLicenseDenyList()},
		{"license.fail_on_deny", o.LicenseFailOnDeny != nil},
		{"license.include_registry_provenance", o.LicenseIncludeRegistryProvenance != nil},
	}
	var changes []report.PolicyMergeTrace
	for _, field := range fields {
		if field.supplied {
			changes = append(changes, report.PolicyMergeTrace{Field: field.name, Source: source})
		}
	}
	return changes
}

// PolicyProvenance applies the supplied field sources to a copy of the loaded policy.
func (r *LoadResult) PolicyProvenance(source string, changes []report.PolicyMergeTrace) ([]string, []report.PolicyMergeTrace) {
	trace := append([]report.PolicyMergeTrace{}, r.PolicyTrace...)
	if len(changes) == 0 {
		return append([]string{}, r.PolicySources...), trace
	}
	index := make(map[string]int, len(trace))
	for i, entry := range trace {
		index[entry.Field] = i
	}
	for _, entry := range changes {
		if i, found := index[entry.Field]; found {
			trace[i].Source = entry.Source
			continue
		}
		index[entry.Field] = len(trace)
		trace = append(trace, entry)
	}
	return PrependPolicySource(source, r.PolicySources), trace
}
