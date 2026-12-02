package report

import "github.com/ben-ranford/lopper/internal/report/render"

type Format string

const (
	FormatTable     Format = Format(render.FormatTable)
	FormatCSV       Format = Format(render.FormatCSV)
	FormatJSON      Format = Format(render.FormatJSON)
	FormatSARIF     Format = Format(render.FormatSARIF)
	FormatPRComment Format = Format(render.FormatPRComment)
	FormatCycloneDX Format = Format(render.FormatCycloneDX)
	FormatSPDX      Format = Format(render.FormatSPDX)
	FormatVEX       Format = Format(render.FormatVEX)
)

const SBOMAttestationExportsPreviewFeature = "sbom-attestation-exports-preview"
const ReachabilityVulnerabilityPrioritizationPreviewFeature = "reachability-vulnerability-prioritization-preview"
const DependencyIdentityPreviewFeature = "dependency-identity-preview"
const AdvisoryOSVSyncPreviewFeature = "advisory-osv-sync-preview"
const VulnerabilityExceptionsVEXPreviewFeature = "vulnerability-exceptions-vex-preview"
const SPDXSBOMExportPreviewFeature = "spdx-sbom-export-preview"
const DependencySurfacePRReviewPreviewFeature = "dependency-surface-pr-review-preview"

var ErrUnknownFormat = render.ErrUnknownFormat

func ParseFormat(value string) (Format, error) {
	format, err := render.ParseFormat(value)
	return Format(format), err
}
