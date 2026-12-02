package report

import (
	"reflect"
	"testing"
)

func TestTopVulnerabilityDeltasPreservesOrderingAndInput(t *testing.T) {
	items := []VulnerabilityDelta{
		{PriorityScore: 1, AdvisoryID: "score"},
		{PriorityScore: 2, Priority: VulnerabilityPriorityHigh, Language: "b", Name: "a", AdvisoryID: "language"},
		{PriorityScore: 2, Priority: VulnerabilityPriorityHigh, Language: "a", Name: "b", AdvisoryID: "name"},
		{PriorityScore: 2, Priority: VulnerabilityPriorityHigh, Language: "a", Name: "a", AdvisoryID: "z"},
		{PriorityScore: 2, Priority: VulnerabilityPriorityHigh, Language: "a", Name: "a", AdvisoryID: "a"},
		{PriorityScore: 2, Priority: VulnerabilityPriorityCritical, AdvisoryID: "priority"},
	}
	before := append([]VulnerabilityDelta(nil), items...)
	got := topVulnerabilityDeltas(items, 5)
	var ids []string
	for _, delta := range got {
		ids = append(ids, delta.AdvisoryID)
	}
	if want := []string{"priority", "a", "z", "name", "language"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("top advisory order = %v, want %v", ids, want)
	}
	if !reflect.DeepEqual(items, before) {
		t.Fatal("ranking mutated the input")
	}
	got[0].AdvisoryID = "changed"
	if !reflect.DeepEqual(items, before) {
		t.Fatal("ranking result aliases the input")
	}
}
