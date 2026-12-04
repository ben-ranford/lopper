package render

import (
	"bytes"
	"text/template"
)

func LopperQualificationRender() (map[string]any, error) {
	const replacements = "&<>\\|\x60[]\r\nline\rcarriage\nnewline\ttab"
	observations := map[string]any{
		"analyseCSVHeader":                analyseCSVHeader,
		"analyseCSVIdentityHeader":        analyseCSVIdentityHeader,
		"prCommentTablePairs":             prCommentTablePairs,
		"prCommentCodePairs":              prCommentCodePairs,
		"prCommentTableReplacer":          prCommentTableReplacer.Replace(replacements),
		"prCommentCodeReplacer":           prCommentCodeReplacer.Replace(replacements),
		"tableWarningReplacer":            tableWarningReplacer.Replace(replacements),
		"cycloneDXVEXJustificationValues": cycloneDXVEXJustificationValues,
		"ErrUnknownFormat":                ErrUnknownFormat.Error(),
	}
	summary := summarySectionData{
		DependencyCount: 3, UsedExportsCount: 9, TotalExportsCount: 18, UsedPercent: 50,
		KnownLicenseCount: 2, UnknownLicenseCount: 1, DeniedLicenseCount: 1,
		Reachability:    &reachabilitySectionData{AverageScore: 75, LowestScore: 50, HighestScore: 100, Model: "fixture"},
		Vulnerabilities: &vulnerabilitySectionData{TotalFindings: 2, ReachableFindings: 1, HighestSeverity: "high", HighestPriority: "critical"},
	}
	thresholds := map[string]string{
		"FailOnIncreasePercent": "1", "LowConfidenceWarningPercent": "2",
		"MinUsagePercentForRecommendations": "3", "MaxUncertainImportCount": "4",
		"ReachableVulnerabilityPriority": "high",
	}
	languages := languageBreakdownSectionData{Items: []languageBreakdownSectionItem{
		{Language: "go", DependencyCount: 2, UsedExportsCount: 1, TotalExportsCount: 4, UsedPercent: 25},
		{Language: "ruby", DependencyCount: 1, UsedExportsCount: 1, TotalExportsCount: 2, UsedPercent: 50},
	}}
	for _, probe := range []struct {
		key  string
		tmpl *template.Template
		data any
	}{
		{"summarySectionTemplate", summarySectionTemplate, summary},
		{"effectiveThresholdsSectionTemplate", effectiveThresholdsSectionTemplate, thresholds},
		{"languageBreakdownSectionTemplate", languageBreakdownSectionTemplate, languages},
	} {
		var output bytes.Buffer
		if err := probe.tmpl.Execute(&output, probe.data); err != nil {
			return nil, err
		}
		observations[probe.key] = []string{probe.tmpl.Name(), probe.tmpl.Tree.Root.String(), output.String()}
	}
	return observations, nil
}
