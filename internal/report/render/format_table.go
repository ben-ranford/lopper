package render

import (
	"bytes"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/ben-ranford/lopper/internal/report/model"
)

func formatTable(report model.Report) (string, error) {
	if len(report.Dependencies) == 0 {
		return formatEmpty(report)
	}

	var buffer bytes.Buffer
	if err := appendSummary(&buffer, report.Summary); err != nil {
		return "", err
	}
	appendUsageUncertainty(&buffer, report.UsageUncertainty)
	appendScopeMetadata(&buffer, report.Scope)
	appendCacheMetadata(&buffer, report.Cache)
	if err := appendEffectiveThresholds(&buffer, report); err != nil {
		return "", err
	}
	appendEffectivePolicy(&buffer, report)
	if err := appendLanguageBreakdown(&buffer, report.LanguageBreakdown); err != nil {
		return "", err
	}
	appendBaselineComparison(&buffer, report.BaselineComparison)
	appendCodemodApply(&buffer, report.Dependencies)

	writer := tabwriter.NewWriter(&buffer, 0, 0, 2, ' ', 0)
	showLanguage := hasLanguageColumn(report.Dependencies)
	showRuntime := hasRuntimeColumn(report.Dependencies)
	showReachability := hasReachabilityColumn(report.Dependencies)
	showVulnerabilities := hasVulnerabilityColumn(report.Dependencies)
	if err := writeTableHeader(writer, showLanguage, showRuntime, showReachability, showVulnerabilities); err != nil {
		return "", err
	}

	for _, dep := range report.Dependencies {
		if _, err := fmt.Fprintln(writer, formatTableRow(dep, showLanguage, showRuntime, showReachability, showVulnerabilities)); err != nil {
			return "", err
		}
	}

	if err := writer.Flush(); err != nil {
		return "", err
	}
	appendWarnings(&buffer, report)
	return buffer.String(), nil
}

func writef(buffer *bytes.Buffer, format string, args ...any) {
	formatted := fmt.Sprintf(format, sanitizeOutputArgs(args)...)
	buffer.WriteString(formatted)
}

func sanitizeOutputArgs(args []any) []any {
	sanitizedArgs := make([]any, len(args))
	for i, arg := range args {
		switch value := arg.(type) {
		case string:
			sanitizedArgs[i] = sanitizeTerminalString(value)
		default:
			sanitizedArgs[i] = arg
		}
	}
	return sanitizedArgs
}

func formatEmpty(report model.Report) (string, error) {
	var buffer bytes.Buffer
	buffer.WriteString("No dependencies to report.\n")
	appendUsageUncertainty(&buffer, report.UsageUncertainty)
	appendScopeMetadata(&buffer, report.Scope)
	if err := appendEffectiveThresholds(&buffer, report); err != nil {
		return "", err
	}
	appendEffectivePolicy(&buffer, report)
	appendCodemodApply(&buffer, report.Dependencies)
	appendWarnings(&buffer, report)
	return buffer.String(), nil
}

func writeTableHeader(writer *tabwriter.Writer, showLanguage, showRuntime, showReachability, showVulnerabilities bool) error {
	columns := make([]string, 0, 12)
	if showLanguage {
		columns = append(columns, "Language")
	}
	columns = append(columns, "Dependency", "Used/Total", "Used%")
	if showVulnerabilities {
		columns = append(columns, "Vulnerabilities")
	}
	if showRuntime {
		columns = append(columns, "Runtime")
	}
	columns = append(columns, "License", "Provenance", "Est. Unused Size", "Candidate Score", "Score Components")
	if showReachability {
		columns = append(columns, "Reachability")
	}
	columns = append(columns, "Top Symbols")
	_, err := fmt.Fprintln(writer, strings.Join(columns, "\t"))
	return err
}

func formatTableRow(dep model.DependencyReport, showLanguage, showRuntime, showReachability, showVulnerabilities bool) string {
	columns := make([]string, 0, 12)
	if showLanguage {
		columns = append(columns, sanitizeTerminalString(dep.Language))
	}
	columns = append(columns, sanitizeTerminalString(dep.Name), fmt.Sprintf("%d/%d", dep.UsedExportsCount, dep.TotalExportsCount), fmt.Sprintf("%.1f", dep.UsedPercent))
	if showVulnerabilities {
		columns = append(columns, formatVulnerabilities(dep.Vulnerabilities))
	}
	if showRuntime {
		columns = append(columns, formatRuntimeUsage(dep.RuntimeUsage))
	}
	columns = append(columns, formatDependencyLicense(dep.License), formatDependencyProvenance(dep.Provenance), formatBytes(dep.EstimatedUnusedBytes), formatCandidateScore(dep.RemovalCandidate), formatScoreComponents(dep.RemovalCandidate))
	if showReachability {
		columns = append(columns, formatReachabilityConfidence(dep.ReachabilityConfidence))
	}
	columns = append(columns, formatTopSymbols(dep.TopUsedSymbols))
	return strings.Join(columns, "\t")
}

func hasLanguageColumn(dependencies []model.DependencyReport) bool {
	for _, dep := range dependencies {
		if strings.TrimSpace(dep.Language) != "" {
			return true
		}
	}
	return false
}

func hasRuntimeColumn(dependencies []model.DependencyReport) bool {
	for _, dep := range dependencies {
		if dep.RuntimeUsage != nil {
			return true
		}
	}
	return false
}

func hasReachabilityColumn(dependencies []model.DependencyReport) bool {
	for _, dep := range dependencies {
		if dep.ReachabilityConfidence != nil {
			return true
		}
	}
	return false
}

func hasVulnerabilityColumn(dependencies []model.DependencyReport) bool {
	for _, dep := range dependencies {
		if len(dep.Vulnerabilities) > 0 {
			return true
		}
	}
	return false
}
