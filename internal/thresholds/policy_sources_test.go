package thresholds

import (
	"reflect"
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/report"
)

func TestPrependPolicySource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		source  string
		sources []string
		want    []string
	}{
		{name: "nil input", source: "cli", want: []string{"cli"}},
		{name: "precedence and duplicates", source: "mcp", sources: []string{"defaults", "mcp", "repo", "defaults"}, want: []string{"mcp", "defaults", "repo"}},
		{name: "exact identifiers", source: "", sources: []string{"cli", " cli ", "", "cli"}, want: []string{"", "cli", " cli "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := append([]string(nil), tc.sources...)
			got := PrependPolicySource(tc.source, tc.sources)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
			got[0] = "changed"
			if !reflect.DeepEqual(tc.sources, before) {
				t.Fatal("result mutated source identifiers")
			}
		})
	}
}

func TestPolicyProvenancePreservesOrderAndCopiesInputs(t *testing.T) {
	loaded := LoadResult{
		PolicySources: []string{"file", "defaults"},
		PolicyTrace: []report.PolicyMergeTrace{
			{Field: "weight", Source: "first"},
			{Field: "other", Source: "file"},
			{Field: "weight", Source: "last"},
		},
	}
	beforeSources, beforeTrace := slices.Clone(loaded.PolicySources), slices.Clone(loaded.PolicyTrace)
	changes := []report.PolicyMergeTrace{
		{Field: "new", Source: "earlier"}, {Field: "weight", Source: "cli"}, {Field: "new", Source: "later"},
	}
	sources, trace := loaded.PolicyProvenance("cli", changes)
	wantTrace := []report.PolicyMergeTrace{
		{Field: "weight", Source: "first"}, {Field: "other", Source: "file"},
		{Field: "weight", Source: "cli"}, {Field: "new", Source: "later"},
	}
	if !slices.Equal(sources, []string{"cli", "file", "defaults"}) || !slices.Equal(trace, wantTrace) {
		t.Fatalf("updated policy sources = %v, trace = %v", sources, trace)
	}
	sources[1], trace[0].Source = "changed", "changed"
	sources, trace = loaded.PolicyProvenance("mcp", nil)
	if !slices.Equal(sources, beforeSources) || !slices.Equal(trace, beforeTrace) {
		t.Fatalf("unmodified sources = %v, trace = %v", sources, trace)
	}
	sources[0], trace[0].Field = "changed", "changed"
	if !slices.Equal(loaded.PolicySources, beforeSources) || !slices.Equal(loaded.PolicyTrace, beforeTrace) {
		t.Fatal("returned provenance aliases the loaded policy")
	}
}

func TestPolicyTraceRecordsExplicitZeroValues(t *testing.T) {
	zero, weight, flag := 0, 0.0, false
	overrides := Overrides{
		LowConfidenceWarningPercent: &zero, RemovalCandidateWeightUsage: &weight, LicenseFailOnDeny: &flag,
	}
	overrides.SetLicenseDenyList(nil)
	want := []report.PolicyMergeTrace{
		{Field: "thresholds.low_confidence_warning_percent", Source: "test"},
		{Field: "removal_candidate_weights.usage", Source: "test"},
		{Field: "license.deny", Source: "test"},
		{Field: "license.fail_on_deny", Source: "test"},
	}
	if got := overrides.PolicyTrace("test"); !slices.Equal(got, want) {
		t.Fatalf("explicit override trace = %v, want %v", got, want)
	}
}
