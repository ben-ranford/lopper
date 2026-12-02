package report

import (
	"time"

	"github.com/ben-ranford/lopper/internal/report/internal/domain"
)

const (
	CoverageGapJSWorkspaceCatalogLimit  = domain.CoverageGapJSWorkspaceCatalogLimit
	CoverageGapRubyOversizedGemspec     = domain.CoverageGapRubyOversizedGemspec
	CoverageGapDotNetMalformedManifest  = domain.CoverageGapDotNetMalformedManifest
	CoverageGapRustMalformedManifest    = domain.CoverageGapRustMalformedManifest
	CoverageGapRustManifestDiscoveryCap = domain.CoverageGapRustManifestDiscoveryCap
	CoverageGapRustSourceRootCap        = domain.CoverageGapRustSourceRootCap
	CoverageGapRustUseStatementLimit    = domain.CoverageGapRustUseStatementLimit
	CoverageGapSwiftCocoaPodsLimit      = domain.CoverageGapSwiftCocoaPodsLimit
	CoverageGapSwiftPackageCatalogLimit = domain.CoverageGapSwiftPackageCatalogLimit
)

func StableCoverageGaps(gaps []CoverageGap) []CoverageGap {
	return domain.StableCoverageGaps(gaps)
}

func CanonicalPackageEcosystem(value string) string {
	return domain.CanonicalPackageEcosystem(value)
}

func CanonicalPackageNameForEcosystem(ecosystem, value string) string {
	return domain.CanonicalPackageNameForEcosystem(ecosystem, value)
}

// BuildCanonicalPURL creates a canonical package URL from dependency identity
// coordinates. It returns an empty value for invalid or incomplete coordinates.
func BuildCanonicalPURL(ecosystem, namespace, name, version string) string {
	return domain.BuildCanonicalPURL(ecosystem, namespace, name, version)
}

// ValidNPMPackageName checks the coordinate syntax for an unscoped or scoped npm package name.
func ValidNPMPackageName(name string) bool {
	return domain.ValidNPMPackageName(name)
}

func CanonicalPURL(value string) string {
	return domain.CanonicalPURL(value)
}

func VersionlessCanonicalPURL(value string) string {
	return domain.VersionlessCanonicalPURL(value)
}

func CompareSemanticVersions(left, right string) (int, bool) {
	return domain.CompareSemanticVersions(left, right)
}

func PURLVersion(value string) string {
	return domain.PURLVersion(value)
}

func NormalizeDependencyLicenses(dependencies []DependencyReport) {
	domain.NormalizeDependencyLicenses(dependencies)
}

func ApplyLicensePolicy(dependencies []DependencyReport, denyList []string) {
	domain.ApplyLicensePolicy(dependencies, denyList)
}

func CountDeniedLicenses(dependencies []DependencyReport) int {
	return domain.CountDeniedLicenses(dependencies)
}

// NormalizeSPDXID retains ASCII letters, digits, hyphens, dots, and plus signs,
// and uppercases ASCII letters. It normalizes an identifier, not an expression.
func NormalizeSPDXID(value string) string {
	return domain.NormalizeSPDXID(value)
}

func SortedDenyList(values []string) []string {
	return domain.SortedDenyList(values)
}

// SortByStringKeys sorts items in place by the supplied keys in priority order.
// Keys are compared literally, without normalization. Equal keys have no stable
// ordering guarantee. Nil and empty slices are unchanged.
func SortByStringKeys[T any](items []T, keys ...func(T) string) {
	domain.SortByStringKeys(items, keys...)
}

// TopRuntimeSymbols sorts items in place by descending count and retains the
// first five. lessTie defines the caller's name order for equal counts. The
// returned slice shares items' backing array and preserves nil versus empty.
func TopRuntimeSymbols(items []RuntimeSymbolUsage, lessTie func(left, right RuntimeSymbolUsage) bool) []RuntimeSymbolUsage {
	return domain.TopRuntimeSymbols(items, lessTie)
}

type VulnerabilityVersionRange = domain.VulnerabilityVersionRange

type VulnerabilityVersionEvent = domain.VulnerabilityVersionEvent

// RecommendationPriorityRank orders recommendations by high, medium, low, then
// blank or unknown priorities. Matching ignores surrounding whitespace and case.
// Equal ranks are ordered by recommendation code by the sorting caller.
func RecommendationPriorityRank(priority string) int {
	return domain.RecommendationPriorityRank(priority)
}

// SortedUniqueTrimmedStrings normalizes report text collections by trimming
// whitespace, discarding blank strings, removing duplicates, and sorting.
// It never mutates values. Empty input returns nil; nonempty all-blank input
// returns a non-nil empty slice.
func SortedUniqueTrimmedStrings(values []string) []string {
	return domain.SortedUniqueTrimmedStrings(values)
}

// FinalizeDerivedState refreshes report fields that are derived from dependency
// state. Call it once after a sequence of dependency mutations and before the
// report is serialized or compared.
func FinalizeDerivedState(rep *Report) {
	domain.FinalizeDerivedState(rep)
}

func ComputeSummary(dependencies []DependencyReport) *Summary {
	return domain.ComputeSummary(dependencies)
}

func ComputeLanguageBreakdown(dependencies []DependencyReport) []LanguageSummary {
	return domain.ComputeLanguageBreakdown(dependencies)
}

const (
	VulnerabilityPriorityCritical = domain.VulnerabilityPriorityCritical
	VulnerabilityPriorityHigh     = domain.VulnerabilityPriorityHigh
	VulnerabilityPriorityMedium   = domain.VulnerabilityPriorityMedium
	VulnerabilityPriorityLow      = domain.VulnerabilityPriorityLow
	VulnerabilityPriorityOff      = domain.VulnerabilityPriorityOff
)

type VulnerabilityAdvisory = domain.VulnerabilityAdvisory

func AnnotateVulnerabilities(reportData *Report, advisories []VulnerabilityAdvisory) {
	domain.AnnotateVulnerabilities(reportData, advisories)
}

func ApplyVulnerabilityExceptions(reportData *Report, exceptions []VulnerabilityException, now time.Time) []string {
	return domain.ApplyVulnerabilityExceptions(reportData, exceptions, now)
}

func FindingSuppressedByException(finding VulnerabilityFinding) bool {
	return domain.FindingSuppressedByException(finding)
}

func VulnerabilityPriorityMeetsThreshold(priority, threshold string) bool {
	return domain.VulnerabilityPriorityMeetsThreshold(priority, threshold)
}

func NormalizeVulnerabilityPriorityThreshold(value string) string {
	return domain.NormalizeVulnerabilityPriorityThreshold(value)
}

func ValidVulnerabilityPriorityThreshold(value string) bool {
	return domain.ValidVulnerabilityPriorityThreshold(value)
}
