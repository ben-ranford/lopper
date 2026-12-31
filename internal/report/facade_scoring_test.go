package report

import (
	"encoding/json"
	"testing"
)

func TestReportScoringFacade(t *testing.T) {
	weights := DefaultRemovalCandidateWeights()
	if err := ValidateRemovalCandidateWeightSet(weights); err != nil {
		t.Fatalf("default weights must validate: %v", err)
	}
	if got := NormalizeRemovalCandidateWeights(weights); got != weights {
		t.Fatalf("default weights must already be normalized, got %#v", got)
	}
	report := Report{Dependencies: []DependencyReport{{Name: "sample-dep", TotalExportsCount: 3}}}
	AnnotateReachabilityConfidence(&report)
	AnnotateRemovalCandidateScoresWithWeights(report.Dependencies, weights)
	dep := report.Dependencies[0]
	if got, ok := RemovalCandidateScore(dep); !ok || dep.ReachabilityConfidence == nil || got <= 0 {
		t.Fatalf("expected annotated reachability and removal scores, got %#v", dep)
	}
}

func TestFilterFindingsByConfidencePreservesSecurityRiskCues(t *testing.T) {
	deps := []DependencyReport{{
		Name:                   "security-fixture",
		ReachabilityConfidence: &ReachabilityConfidence{Score: 40, RationaleCodes: []string{"dependency-dynamic-loader"}},
		UnusedExports:          []SymbolRef{{Name: "drop", ConfidenceScore: 40}},
		RiskCues: []RiskCue{
			{Code: "critical-loader", Severity: " CRITICAL ", ConfidenceScore: 40},
			{Code: "dynamic-loader", Severity: "high", ConfidenceScore: 40},
			{Code: "runtime-eval", Severity: " MeDiUm ", ConfidenceScore: 40},
			{Code: "low-risk", Severity: "low", ConfidenceScore: 40},
			{Code: "unknown-risk", Severity: "unknown", ConfidenceScore: 40},
		},
		Recommendations: []Recommendation{{Code: "remove-unused-dependency", ConfidenceScore: 40}},
	}}

	AnnotateFindingConfidence(deps)
	FilterFindingsByConfidence(deps, 95)
	AnnotateRemovalCandidateScores(deps)

	if len(deps[0].RiskCues) != 3 || deps[0].RiskCues[0].Code != "critical-loader" || deps[0].RiskCues[1].Code != "dynamic-loader" || deps[0].RiskCues[2].Code != "runtime-eval" {
		t.Fatalf("expected critical, high and medium risk cues to survive low confidence filtering, got %#v", deps[0].RiskCues)
	}
	if deps[0].RiskCues[0].Severity != "critical" || deps[0].RiskCues[1].Severity != "high" || deps[0].RiskCues[2].Severity != "medium" {
		t.Fatalf("expected retained security risk severities to be canonical, got %#v", deps[0].RiskCues)
	}
	if len(deps[0].UnusedExports) != 0 || len(deps[0].Recommendations) != 0 {
		t.Fatalf("expected low-confidence unused/removal findings to remain filtered, got %#v", deps[0])
	}

	payload, err := NewFormatter().Format(Report{Dependencies: deps}, FormatSARIF)
	if err != nil {
		t.Fatal(err)
	}
	var sarif struct {
		Runs []struct {
			Results []json.RawMessage `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(payload), &sarif); err != nil {
		t.Fatal(err)
	}
	if len(sarif.Runs) != 1 || len(sarif.Runs[0].Results) != 3 {
		t.Fatalf("expected critical, high and medium security risks in SARIF, got %s", payload)
	}
	for _, cue := range deps[0].RiskCues {
		if cue.ConfidenceScore != 40 || len(cue.ConfidenceReasonCodes) != 1 {
			t.Fatalf("confidence evidence was lost: %#v", cue)
		}
	}
	if deps[0].RemovalCandidate == nil || deps[0].RemovalCandidate.Confidence != 40 {
		t.Fatalf("expected removal candidate confidence to retain low-confidence evidence, got %#v", deps[0].RemovalCandidate)
	}
}
