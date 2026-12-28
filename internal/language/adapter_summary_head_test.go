package language

import (
	"testing"

	"github.com/ben-ranford/lopper/internal/report"
)

func TestAdapterSummaryComputesOnlyForStandaloneRequests(t *testing.T) {
	dependencies := []report.DependencyReport{{UsedExportsCount: 1, TotalExportsCount: 2}}

	standalone := AnalysisOptions{}
	summary := standalone.AdapterSummary(dependencies)
	if summary == nil || summary.DependencyCount != 1 || summary.UsedPercent != 50 {
		t.Fatalf("expected standalone usage summary, got %#v", summary)
	}
	if summary := standalone.AdapterSummary(nil); summary != nil {
		t.Fatalf("expected no summary for an empty dependency list, got %#v", summary)
	}

	assembled := AnalysisOptions{DeferSummary: true}
	if summary := assembled.AdapterSummary(dependencies); summary != nil {
		t.Fatalf("expected the assembly stage to produce the summary, got %#v", summary)
	}
}
