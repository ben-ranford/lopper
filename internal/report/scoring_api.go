package report

import "github.com/ben-ranford/lopper/internal/report/scoring"

const reachabilityConfidenceModelV2 = scoring.ReachabilityConfidenceModelV2

func AnnotateRemovalCandidateScores(dependencies []DependencyReport) {
	scoring.AnnotateRemovalCandidateScores(dependencies)
}

func AnnotateRemovalCandidateScoresWithWeights(dependencies []DependencyReport, weights RemovalCandidateWeights) {
	scoring.AnnotateRemovalCandidateScoresWithWeights(dependencies, weights)
}

func DefaultRemovalCandidateWeights() RemovalCandidateWeights {
	return scoring.DefaultRemovalCandidateWeights()
}

func NormalizeRemovalCandidateWeights(weights RemovalCandidateWeights) RemovalCandidateWeights {
	return scoring.NormalizeRemovalCandidateWeights(weights)
}

func ValidateRemovalCandidateWeightSet(weights RemovalCandidateWeights) error {
	return scoring.ValidateRemovalCandidateWeightSet(weights)
}

func RemovalCandidateScore(dep DependencyReport) (float64, bool) {
	return scoring.RemovalCandidateScore(dep)
}

func AnnotateFindingConfidence(dependencies []DependencyReport) {
	scoring.AnnotateFindingConfidence(dependencies)
}

func FilterFindingsByConfidence(dependencies []DependencyReport, minConfidence float64) {
	scoring.FilterFindingsByConfidence(dependencies, minConfidence)
}

func AnnotateReachabilityConfidence(reportData *Report) {
	scoring.AnnotateReachabilityConfidence(reportData)
}

func roundTo(value float64, places int) float64 {
	return scoring.RoundTo(value, places)
}

func runtimeUsageCorrelation(usage *RuntimeUsage) RuntimeCorrelation {
	return scoring.RuntimeUsageCorrelation(usage)
}
