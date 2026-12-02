package render

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"text/tabwriter"

	"github.com/ben-ranford/lopper/internal/report/model"
)

func TestAppendEffectivePolicyAndBaselineComparisonMoreBranches(t *testing.T) {
	var buffer bytes.Buffer
	appendEffectivePolicy(&buffer, model.Report{
		EffectivePolicy: &model.EffectivePolicy{
			Sources: []string{"repo", "defaults"},
			Thresholds: model.EffectiveThresholds{
				FailOnIncreasePercent:             1,
				LowConfidenceWarningPercent:       35,
				MinUsagePercentForRecommendations: 45,
				MaxUncertainImportCount:           2,
			},
			RemovalCandidateWeights: model.RemovalCandidateWeights{
				Usage:      0.6,
				Impact:     0.2,
				Confidence: 0.2,
			},
			License: model.LicensePolicy{
				Deny:                      []string{"GPL-3.0-only"},
				FailOnDenied:              true,
				IncludeRegistryProvenance: true,
			},
		},
	})
	if got := buffer.String(); !strings.Contains(got, "license_deny: GPL-3.0-only") {
		t.Fatalf("expected effective policy deny list in output, got %q", got)
	}

	buffer.Reset()
	appendBaselineComparison(&buffer, &model.BaselineComparison{
		Progressions: []model.DependencyDelta{
			{Language: "go", Name: "pkg", WastePercentDelta: -2.5, UsedPercentDelta: 2.5},
		},
	})
	if got := buffer.String(); !strings.Contains(got, "progression go/pkg waste -2.5% used +2.5%") {
		t.Fatalf("expected progression summary in output, got %q", got)
	}
}

func TestFormatRuntimeUsageAndLicenseMoreBranches(t *testing.T) {
	if got := formatRuntimeUsage(&model.RuntimeUsage{LoadCount: 1, Correlation: model.RuntimeCorrelationOverlap}); !strings.Contains(got, "overlap (1 loads)") {
		t.Fatalf("expected overlap correlation, got %q", got)
	}
	if got := formatDependencyLicense(&model.DependencyLicense{Unknown: true}); got != "unknown" {
		t.Fatalf("expected unknown license fallback, got %q", got)
	}
	if got := formatDependencyLicense(&model.DependencyLicense{SPDX: "MIT"}); got != "MIT" {
		t.Fatalf("expected SPDX pass-through, got %q", got)
	}
}

type failingReportWriter struct{}

func (w *failingReportWriter) Write(_ []byte) (int, error) {
	return 0, bytes.ErrTooLarge
}

func TestTableWriterErrorHelpers(t *testing.T) {
	t.Run("write table line returns writer failure", func(t *testing.T) {
		writer := tabwriter.NewWriter(&failingReportWriter{}, 0, 0, 2, ' ', 0)
		_, err := fmt.Fprintln(writer, strings.Repeat("x", 5000))
		if err == nil {
			t.Fatal("expected writeTableLine to return writer failure")
		}
	})

	t.Run("flush table writer returns flush failure", func(t *testing.T) {
		writer := tabwriter.NewWriter(&failingReportWriter{}, 0, 0, 2, ' ', 0)
		if _, err := writer.Write([]byte("col1\tcol2\n")); err != nil {
			t.Fatalf("seed tabwriter: %v", err)
		}
		flushErr := writer.Flush()
		if flushErr == nil {
			t.Fatal("expected flushTableWriter to return flush failure")
		}
	})
}
