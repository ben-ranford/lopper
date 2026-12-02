package baseline

import (
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/report/internal/domain"
	"github.com/ben-ranford/lopper/internal/report/model"
)

func TestDependencyProjectionAlignsLegacyDeltaWithTheCurrentDependency(t *testing.T) {
	dependencies := []model.DependencyReport{{Name: "other", Language: "go"}, {Name: "sample", Language: "go"}}
	if got := DependencyDeltasForDependencies(dependencies, nil); len(got) != 2 || got[0] != nil || got[1] != nil {
		t.Fatalf("an absent comparison should give aligned empty rows, got %v", got)
	}
	comparison := &model.BaselineComparison{Dependencies: []model.DependencyDelta{{
		Name: "sample", Language: "go", CurrentOrdinal: -1, RuntimeDelta: &model.RuntimeDelta{LoadCountDelta: new(2)},
	}}}
	got := BaselineRuntimeDeltasForDependencies(dependencies, comparison)
	if len(got) != 2 || got[0] != nil || RuntimeDeltaLoadCount(got[0]) != 0 || got[1] == nil || RuntimeDeltaLoadCount(got[1]) != 2 {
		t.Fatalf("expected the legacy runtime change only at the matching row, got %v", got)
	}
}

func TestReachableVulnerabilityOrderUsesAllTieBreakers(t *testing.T) {
	items := []model.VulnerabilityDelta{
		{PriorityScore: 2, Priority: domain.VulnerabilityPriorityHigh, Language: "go", Name: "alpha", AdvisoryID: "two"},
		{PriorityScore: 2, Priority: domain.VulnerabilityPriorityHigh, Language: "go", Name: "alpha", AdvisoryID: "one"},
		{PriorityScore: 2, Priority: domain.VulnerabilityPriorityHigh, Language: "go", Name: "beta", AdvisoryID: "other-name"},
		{PriorityScore: 2, Priority: domain.VulnerabilityPriorityHigh, Language: "js-ts", Name: "alpha", AdvisoryID: "other-language"},
		{PriorityScore: 2, Priority: domain.VulnerabilityPriorityCritical, Language: "go", Name: "alpha", AdvisoryID: "priority"},
	}
	SortReachableVulnerabilityDeltas(items)
	var ids []string
	for _, item := range items {
		ids = append(ids, item.AdvisoryID)
	}
	if !slices.Equal(ids, []string{"priority", "one", "two", "other-name", "other-language"}) {
		t.Fatalf("unexpected order of advisory deltas: %v", ids)
	}
}

func TestNewDeniedLicensesUseStableLanguageAndNameOrder(t *testing.T) {
	denied := &model.DependencyLicense{SPDX: "MIT", Denied: true}
	current := model.Report{Dependencies: []model.DependencyReport{
		{Name: "beta", Language: "go", License: denied},
		{Name: "gamma", Language: "js-ts", License: denied},
		{Name: "alpha", Language: "go", License: denied},
	}}
	comparison := ComputeBaselineComparison(current, model.Report{})
	var names []string
	for _, delta := range comparison.NewDeniedLicenses {
		names = append(names, delta.Name)
	}
	if !slices.Equal(names, []string{"alpha", "beta", "gamma"}) {
		t.Fatalf("unexpected order of new denied licenses: %v", names)
	}
}

func TestDependencyIdentityFallbackUsesDisplayKeyWhenCoordinatesAreMissing(t *testing.T) {
	dep := model.DependencyReport{
		Language: "go", Name: "sample",
		Identity: &model.DependencyIdentity{Version: "1.0.0"},
	}
	if got := DependencyVersionlessKey(dep); got != "go\x00sample" {
		t.Fatalf("expected the original display identity, got %q", got)
	}
	dep.Identity = &model.DependencyIdentity{Ecosystem: "nuget", Name: "Sample", Namespace: "company", Version: "1.0.0"}
	if got := DependencyVersionlessKey(dep); got != "identity\x00nuget\x00company\x00sample" {
		t.Fatalf("expected the namespace to remain part of the identity, got %q", got)
	}
}
