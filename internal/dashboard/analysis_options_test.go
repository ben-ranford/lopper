package dashboard

import "testing"

func TestAnalysisOptionOverridesKeepExplicitFalseAndEmpty(t *testing.T) {
	profile := "node-require"
	include := []string{"src/**"}
	enabled := true
	disabled := false
	var empty []string
	base := AnalysisOptions{RuntimeProfile: &profile, Include: &include, Cache: &enabled}
	override := AnalysisOptions{Include: &empty, Cache: &disabled}
	resolved := base.WithOverrides(override)
	if resolved.RuntimeProfile != &profile || resolved.Cache != &disabled ||
		resolved.Include == nil || len(*resolved.Include) != 0 {
		t.Fatalf("unexpected resolved options %#v", resolved)
	}
	if base.Cache != &enabled || len(*base.Include) != 1 {
		t.Fatal("setting overrides changed the lower-priority options")
	}
}
