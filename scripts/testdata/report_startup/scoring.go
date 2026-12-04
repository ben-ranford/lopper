package scoring

func LopperQualificationScoring() map[string]any {
	weights := defaultRemovalCandidateWeights
	return map[string]any{
		"defaultRemovalCandidateWeights":    []float64{weights.Usage, weights.Impact, weights.Confidence},
		"orderedConfidenceReasonCodeValues": orderedConfidenceReasonCodeValues,
	}
}
