package render

import (
	"bytes"
	"encoding/csv"
	"github.com/ben-ranford/lopper/internal/csvsanitize"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ben-ranford/lopper/internal/report/internal/domain"

	reportbaseline "github.com/ben-ranford/lopper/internal/report/baseline"
	"github.com/ben-ranford/lopper/internal/report/model"
)

var analyseCSVHeader = []string{
	"generated_at",
	"schema_version",
	"repo_path",
	"scope_mode",
	"scope_packages",
	"language",
	"dependency_name",
	"used_exports_count",
	"total_exports_count",
	"used_percent",
	"waste_percent",
	"estimated_unused_bytes",
	"top_used_symbols",
	"used_imports",
	"unused_imports",
	"unused_exports",
	"risk_cues",
	"recommendations",
	"runtime_load_count",
	"runtime_correlation",
	"runtime_only",
	"runtime_modules",
	"runtime_top_symbols",
	"reachability_model",
	"reachability_score",
	"reachability_summary",
	"reachability_rationale_codes",
	"vulnerability_findings",
	"vulnerability_highest_priority",
	"vulnerability_reachable_count",
	"removal_candidate_score",
	"removal_candidate_usage",
	"removal_candidate_impact",
	"removal_candidate_confidence",
	"removal_candidate_rationale",
	"license_spdx",
	"license_raw",
	"license_source",
	"license_confidence",
	"license_unknown",
	"license_denied",
	"license_evidence",
	"provenance_source",
	"provenance_confidence",
	"provenance_signals",
}

var analyseCSVIdentityHeader = []string{
	"identity_ecosystem",
	"identity_name",
	"identity_namespace",
	"identity_version",
	"identity_version_status",
	"identity_purl",
	"identity_purl_status",
	"identity_source",
	"identity_confidence",
	"identity_evidence",
	"identity_conflicts",
}

func formatCSV(reportData model.Report) (string, error) {
	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)

	if err := writeCSVRows(writer.Write, reportData); err != nil {
		return "", err
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return "", err
	}
	return buffer.String(), nil
}

func writeCSVRows(writeRow func([]string) error, reportData model.Report) error {
	includeIdentity := hasCSVIdentity(reportData.Dependencies)
	header := append([]string{}, analyseCSVHeader...)
	if includeIdentity {
		header = append(header, analyseCSVIdentityHeader...)
	}
	if err := writeRow(header); err != nil {
		return err
	}
	for _, dep := range sortedDependenciesForCSV(reportData.Dependencies) {
		row := formatDependencyCSVRow(reportData, dep)
		if includeIdentity {
			row = append(row, formatDependencyIdentityCSVRow(dep.Identity)...)
		}
		if err := writeRow(csvsanitize.EscapeLeadingFormulaRow(row)); err != nil {
			return err
		}
	}
	return nil
}

func hasCSVIdentity(dependencies []model.DependencyReport) bool {
	for _, dep := range dependencies {
		if dep.Identity != nil {
			return true
		}
	}
	return false
}

// CSV and SPDX share this order so duplicate identities receive stable rows and IDs.
func sortedDependenciesForCSV(dependencies []model.DependencyReport) []model.DependencyReport {
	type orderedDependency struct {
		dependency model.DependencyReport
		key        [8]string
	}
	ordered := make([]orderedDependency, len(dependencies))
	for i, dep := range dependencies {
		ordered[i] = orderedDependency{dependency: dep, key: dependencyCSVOrderKey(dep)}
	}
	sort.Slice(ordered, func(i, j int) bool {
		return slices.Compare(ordered[i].key[:], ordered[j].key[:]) < 0
	})
	items := make([]model.DependencyReport, len(ordered))
	for i, item := range ordered {
		items[i] = item.dependency
	}
	return items
}

func dependencyCSVOrderKey(dep model.DependencyReport) [8]string {
	key := [8]string{dep.Language, dep.Name}
	if identity := dep.Identity; identity != nil {
		key[2] = domain.CanonicalPackageEcosystem(identity.Ecosystem)
		key[3] = strings.TrimSpace(identity.Namespace)
		key[4] = domain.CanonicalPackageNameForEcosystem(key[2], identity.Name)
		key[5] = strings.TrimSpace(identity.Version)
		key[6] = domain.CanonicalPURL(identity.PURL)
	}
	// Quote rendered fields independently to avoid delimiter collisions. These
	// fields include the visible SPDX package data as well as all CSV columns;
	// report-wide context is constant and does not need to participate.
	fields := formatDependencyCSVRow(model.Report{}, dep)
	fields = append(fields, formatDependencyIdentityCSVRow(dep.Identity)...)
	var fallback strings.Builder
	for _, field := range fields {
		fallback.WriteString(strconv.Quote(field))
		fallback.WriteByte('\n')
	}
	// SPDX namespace seeding observes identity presence even when all identity
	// fields are empty, so retain that distinction after the visible fields.
	fallback.WriteString(strconv.FormatBool(dep.Identity != nil))
	// Structural evidence can change the SPDX identity key without changing its
	// rendered CSV fields, so preserve that final distinction too.
	fallback.WriteByte('\n')
	fallback.WriteString(strconv.Quote(reportbaseline.DependencyVersionlessKey(dep)))
	key[7] = fallback.String()
	return key
}

func formatDependencyCSVRow(reportData model.Report, dep model.DependencyReport) []string {
	scopeMode := ""
	scopePackages := ""
	if reportData.Scope != nil {
		scopeMode = reportData.Scope.Mode
		scopePackages = joinSortedStrings(reportData.Scope.Packages)
	}

	wastePercent := 0.0
	if dep.TotalExportsCount > 0 {
		wastePercent = 100 - dep.UsedPercent
	}
	license := normalizedDependencyLicenseCSV(dep.License)

	return []string{
		formatCSVTime(reportData.GeneratedAt),
		reportData.SchemaVersion,
		reportData.RepoPath,
		scopeMode,
		scopePackages,
		dep.Language,
		dep.Name,
		strconv.Itoa(dep.UsedExportsCount),
		strconv.Itoa(dep.TotalExportsCount),
		formatCSVFloat(dep.UsedPercent),
		formatCSVFloat(wastePercent),
		strconv.FormatInt(dep.EstimatedUnusedBytes, 10),
		formatCSVTopUsedSymbols(dep.TopUsedSymbols),
		formatCSVImportUses(dep.UsedImports),
		formatCSVImportUses(dep.UnusedImports),
		formatCSVSymbolRefs(dep.UnusedExports),
		formatCSVRiskCues(dep.RiskCues),
		formatCSVRecommendations(dep.Recommendations),
		formatCSVRuntimeLoadCount(dep.RuntimeUsage),
		formatCSVRuntimeCorrelation(dep.RuntimeUsage),
		formatCSVRuntimeOnly(dep.RuntimeUsage),
		formatCSVRuntimeModules(dep.RuntimeUsage),
		formatCSVRuntimeTopSymbols(dep.RuntimeUsage),
		formatCSVReachabilityModel(dep.ReachabilityConfidence),
		formatCSVReachabilityScore(dep.ReachabilityConfidence),
		formatCSVReachabilitySummary(dep.ReachabilityConfidence),
		formatCSVReachabilityRationale(dep.ReachabilityConfidence),
		formatCSVVulnerabilities(dep.Vulnerabilities),
		formatCSVHighestVulnerabilityPriority(dep.Vulnerabilities),
		strconv.Itoa(countReachableCSVVulnerabilities(dep.Vulnerabilities)),
		formatCSVRemovalCandidateScore(dep.RemovalCandidate),
		formatCSVRemovalCandidateMetric(dep.RemovalCandidate, "usage"),
		formatCSVRemovalCandidateMetric(dep.RemovalCandidate, "impact"),
		formatCSVRemovalCandidateMetric(dep.RemovalCandidate, "confidence"),
		formatCSVRemovalCandidateRationale(dep.RemovalCandidate),
		license.SPDX,
		license.Raw,
		license.Source,
		license.Confidence,
		strconv.FormatBool(license.Unknown),
		strconv.FormatBool(license.Denied),
		joinSortedStrings(license.Evidence),
		formatCSVProvenanceSource(dep.Provenance),
		formatCSVProvenanceConfidence(dep.Provenance),
		formatCSVProvenanceSignals(dep.Provenance),
	}
}

func formatDependencyIdentityCSVRow(identity *model.DependencyIdentity) []string {
	if identity == nil {
		return make([]string, len(analyseCSVIdentityHeader))
	}
	return []string{
		identity.Ecosystem,
		identity.Name,
		identity.Namespace,
		identity.Version,
		identity.VersionStatus,
		identity.PURL,
		identity.PURLStatus,
		identity.Source,
		identity.Confidence,
		joinSortedStrings(identity.Evidence),
		joinSortedStrings(identity.Conflicts),
	}
}

func normalizedDependencyLicenseCSV(license *model.DependencyLicense) model.DependencyLicense {
	if license == nil {
		return model.DependencyLicense{
			Source:     domain.LicenseSourceUnknown,
			Confidence: "low",
			Unknown:    true,
		}
	}

	copyLicense := *license
	if strings.TrimSpace(copyLicense.Source) == "" {
		copyLicense.Source = domain.LicenseSourceUnknown
	}
	if strings.TrimSpace(copyLicense.Confidence) == "" {
		copyLicense.Confidence = "low"
	}
	if copyLicense.Unknown || strings.TrimSpace(copyLicense.SPDX) == "" {
		copyLicense.Unknown = true
	}
	return copyLicense
}

func formatCSVTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339)
}

func formatCSVFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', 1, 64)
}

func joinSortedStrings(values []string) string {
	if len(values) == 0 {
		return ""
	}
	items := append([]string{}, values...)
	sort.Strings(items)
	return strings.Join(items, "|")
}

func formatCSVSorted[T any](items []T, less func(T, T) bool, render func(T) string) string {
	if len(items) == 0 {
		return ""
	}
	sorted := append([]T{}, items...)
	sort.Slice(sorted, func(i, j int) bool {
		return less(sorted[i], sorted[j])
	})
	formatted := make([]string, 0, len(sorted))
	for _, value := range sorted {
		formatted = append(formatted, render(value))
	}
	return strings.Join(formatted, "|")
}

func lessCSVQualifiedName(moduleA, nameA, moduleB, nameB string) bool {
	if moduleA == moduleB {
		return nameA < nameB
	}
	return moduleA < moduleB
}

func lessCSVQualifiedCount(moduleA, nameA string, countA int, moduleB, nameB string, countB int) bool {
	if countA == countB {
		return lessCSVQualifiedName(moduleA, nameA, moduleB, nameB)
	}
	return countA > countB
}

func formatCSVQualifiedValues[T any](items []T, module, name func(T) string) string {
	less := func(a, b T) bool {
		return lessCSVQualifiedName(module(a), name(a), module(b), name(b))
	}
	render := func(item T) string {
		return formatCSVQualifiedName(module(item), name(item))
	}
	return formatCSVSorted(items, less, render)
}

func formatCSVCodeValues[T any](items []T, code, value func(T) string) string {
	less := func(a, b T) bool {
		if code(a) == code(b) {
			return value(a) < value(b)
		}
		return code(a) < code(b)
	}
	render := func(item T) string {
		return code(item) + ":" + value(item)
	}
	return formatCSVSorted(items, less, render)
}

func compareCSVSymbolUsage(a, b model.SymbolUsage) bool {
	return lessCSVQualifiedCount(a.Module, a.Name, a.Count, b.Module, b.Name, b.Count)
}

func importUseModule(item model.ImportUse) string {
	return item.Module
}

func importUseName(item model.ImportUse) string {
	return item.Name
}

func symbolRefModule(item model.SymbolRef) string {
	return item.Module
}

func symbolRefName(item model.SymbolRef) string {
	return item.Name
}

func riskCueCode(item model.RiskCue) string {
	return item.Code
}

func riskCueSeverity(item model.RiskCue) string {
	return item.Severity
}

func recommendationCode(item model.Recommendation) string {
	return item.Code
}

func recommendationPriority(item model.Recommendation) string {
	return item.Priority
}

func compareCSVRuntimeModuleUsage(a, b model.RuntimeModuleUsage) bool {
	if a.Count == b.Count {
		return a.Module < b.Module
	}
	return a.Count > b.Count
}

func formatCSVRuntimeModuleUsage(item model.RuntimeModuleUsage) string {
	return item.Module + "=" + strconv.Itoa(item.Count)
}

func compareCSVRuntimeSymbolUsage(a, b model.RuntimeSymbolUsage) bool {
	return lessCSVQualifiedCount(a.Module, a.Symbol, a.Count, b.Module, b.Symbol, b.Count)
}

func formatCSVRuntimeSymbolUsage(item model.RuntimeSymbolUsage) string {
	name := item.Symbol
	if strings.TrimSpace(item.Module) != "" {
		name = item.Module + ":" + item.Symbol
	}
	return name + "=" + strconv.Itoa(item.Count)
}

func formatCSVTopUsedSymbols(symbols []model.SymbolUsage) string {
	return formatCSVSorted(symbols, compareCSVSymbolUsage, formatCSVSymbolUsage)
}

func formatCSVSymbolUsage(item model.SymbolUsage) string {
	name := item.Name
	if strings.TrimSpace(item.Module) != "" {
		name = item.Module + ":" + item.Name
	}
	return name + "=" + strconv.Itoa(item.Count)
}

func formatCSVImportUses(imports []model.ImportUse) string {
	return formatCSVQualifiedValues(imports, importUseModule, importUseName)
}

func formatCSVSymbolRefs(refs []model.SymbolRef) string {
	return formatCSVQualifiedValues(refs, symbolRefModule, symbolRefName)
}

func formatCSVQualifiedName(module, name string) string {
	if strings.TrimSpace(module) == "" {
		return name
	}
	return module + ":" + name
}

func formatCSVRiskCues(cues []model.RiskCue) string {
	return formatCSVCodeValues(cues, riskCueCode, riskCueSeverity)
}

func formatCSVRecommendations(recommendations []model.Recommendation) string {
	return formatCSVCodeValues(recommendations, recommendationCode, recommendationPriority)
}

func formatCSVVulnerabilities(findings []model.VulnerabilityFinding) string {
	if len(findings) == 0 {
		return ""
	}
	sorted := make([]model.VulnerabilityFinding, 0, len(findings))
	for _, finding := range findings {
		if !domain.FindingSuppressedByException(finding) {
			sorted = append(sorted, finding)
		}
	}
	domain.SortVulnerabilityFindings(sorted)
	items := make([]string, 0, len(sorted))
	for _, finding := range sorted {
		parts := []string{
			finding.AdvisoryID,
			finding.Package,
			finding.Severity,
			finding.Priority,
			formatCSVFloat(finding.PriorityScore),
		}
		if finding.Reachable {
			parts = append(parts, "reachable")
		}
		if strings.TrimSpace(finding.VersionStatus) != "" {
			parts = append(parts, "version_status="+finding.VersionStatus)
		}
		if strings.TrimSpace(finding.FixedVersion) != "" {
			parts = append(parts, "fixed="+finding.FixedVersion)
		}
		if strings.TrimSpace(finding.Source) != "" {
			parts = append(parts, "source="+finding.Source)
		}
		items = append(items, strings.Join(parts, ":"))
	}
	return strings.Join(items, "|")
}

func formatCSVHighestVulnerabilityPriority(findings []model.VulnerabilityFinding) string {
	highest := ""
	for _, finding := range findings {
		if domain.FindingSuppressedByException(finding) {
			continue
		}
		if domain.PriorityRank(finding.Priority) > domain.PriorityRank(highest) {
			highest = finding.Priority
		}
	}
	return highest
}

func countReachableCSVVulnerabilities(findings []model.VulnerabilityFinding) int {
	count := 0
	for _, finding := range findings {
		if finding.Reachable && !domain.FindingSuppressedByException(finding) {
			count++
		}
	}
	return count
}

func formatCSVRuntimeLoadCount(usage *model.RuntimeUsage) string {
	if usage == nil {
		return ""
	}
	return strconv.Itoa(usage.LoadCount)
}

func formatCSVRuntimeCorrelation(usage *model.RuntimeUsage) string {
	if usage == nil {
		return ""
	}
	return string(usage.Correlation)
}

func formatCSVRuntimeOnly(usage *model.RuntimeUsage) string {
	if usage == nil {
		return ""
	}
	return strconv.FormatBool(usage.RuntimeOnly)
}

func formatCSVRuntimeModules(usage *model.RuntimeUsage) string {
	if usage == nil || len(usage.Modules) == 0 {
		return ""
	}
	return formatCSVSorted(usage.Modules, compareCSVRuntimeModuleUsage, formatCSVRuntimeModuleUsage)
}

func formatCSVRuntimeTopSymbols(usage *model.RuntimeUsage) string {
	if usage == nil || len(usage.TopSymbols) == 0 {
		return ""
	}
	return formatCSVSorted(usage.TopSymbols, compareCSVRuntimeSymbolUsage, formatCSVRuntimeSymbolUsage)
}

func formatCSVReachabilityModel(confidence *model.ReachabilityConfidence) string {
	if confidence == nil {
		return ""
	}
	return confidence.Model
}

func formatCSVReachabilityScore(confidence *model.ReachabilityConfidence) string {
	if confidence == nil {
		return ""
	}
	return formatCSVFloat(confidence.Score)
}

func formatCSVReachabilitySummary(confidence *model.ReachabilityConfidence) string {
	if confidence == nil {
		return ""
	}
	return confidence.Summary
}

func formatCSVReachabilityRationale(confidence *model.ReachabilityConfidence) string {
	if confidence == nil {
		return ""
	}
	return joinSortedStrings(confidence.RationaleCodes)
}

func formatCSVRemovalCandidateScore(candidate *model.RemovalCandidate) string {
	if candidate == nil {
		return ""
	}
	return formatCSVFloat(candidate.Score)
}

func formatCSVRemovalCandidateMetric(candidate *model.RemovalCandidate, field string) string {
	if candidate == nil {
		return ""
	}
	switch field {
	case "usage":
		return formatCSVFloat(candidate.Usage)
	case "impact":
		return formatCSVFloat(candidate.Impact)
	case "confidence":
		return formatCSVFloat(candidate.Confidence)
	default:
		return ""
	}
}

func formatCSVRemovalCandidateRationale(candidate *model.RemovalCandidate) string {
	if candidate == nil {
		return ""
	}
	return joinSortedStrings(candidate.Rationale)
}

func formatCSVProvenanceSource(provenance *model.DependencyProvenance) string {
	if provenance == nil {
		return ""
	}
	return provenance.Source
}

func formatCSVProvenanceConfidence(provenance *model.DependencyProvenance) string {
	if provenance == nil {
		return ""
	}
	return provenance.Confidence
}

func formatCSVProvenanceSignals(provenance *model.DependencyProvenance) string {
	if provenance == nil {
		return ""
	}
	return joinSortedStrings(provenance.Signals)
}
