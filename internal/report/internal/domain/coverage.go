package domain

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/ben-ranford/lopper/internal/report/model"
)

const (
	CoverageGapRubyOversizedGemspec     = "ruby-oversized-gemspec-declaration"
	CoverageGapDotNetMalformedManifest  = "dotnet-malformed-manifest-declaration"
	CoverageGapJSWorkspaceCatalogLimit  = "js-workspace-catalog-truncated"
	CoverageGapRustMalformedManifest    = "rust-malformed-manifest-declaration"
	CoverageGapRustManifestDiscoveryCap = "rust-manifest-discovery-truncated"
	CoverageGapRustSourceRootCap        = "rust-source-root-scan-truncated"
	CoverageGapRustUseStatementLimit    = "rust-use-statement-scan-truncated"
	CoverageGapSwiftCocoaPodsLimit      = "swift-cocoapods-catalog-truncated"
	CoverageGapSwiftPackageCatalogLimit = "swift-package-catalog-truncated"
)

func StableCoverageGaps(gaps []model.CoverageGap) []model.CoverageGap {
	if len(gaps) == 0 {
		return nil
	}

	mergedByIdentity := make(map[string]model.CoverageGap, len(gaps))
	for _, gap := range gaps {
		normalized := normalizeCoverageGap(gap)
		identity := coverageGapIdentity(normalized)
		if existing, ok := mergedByIdentity[identity]; ok {
			existing.Evidence = SortedUniqueTrimmedStrings(append(existing.Evidence, normalized.Evidence...))
			mergedByIdentity[identity] = existing
			continue
		}
		mergedByIdentity[identity] = normalized
	}

	stable := make([]model.CoverageGap, 0, len(mergedByIdentity))
	for _, gap := range mergedByIdentity {
		stable = append(stable, gap)
	}
	sort.Slice(stable, func(i, j int) bool {
		return coverageGapSortKey(stable[i]) < coverageGapSortKey(stable[j])
	})
	return stable
}

func NewCoverageGaps(current, baseline []model.CoverageGap) []model.CoverageGap {
	stableCurrent := StableCoverageGaps(current)
	if len(stableCurrent) == 0 {
		return nil
	}

	stableBaseline := StableCoverageGaps(baseline)
	baselineIdentities := make(map[string]struct{}, len(stableBaseline))
	for _, gap := range stableBaseline {
		baselineIdentities[coverageGapIdentity(gap)] = struct{}{}
	}

	differential := make([]model.CoverageGap, 0, len(stableCurrent))
	for _, gap := range stableCurrent {
		if _, ok := baselineIdentities[coverageGapIdentity(gap)]; ok {
			continue
		}
		differential = append(differential, gap)
	}
	if len(differential) == 0 {
		return nil
	}
	return differential
}

func normalizeCoverageGap(gap model.CoverageGap) model.CoverageGap {
	return model.CoverageGap{
		Code:     strings.TrimSpace(gap.Code),
		Language: strings.TrimSpace(gap.Language),
		Path:     normalizeCoverageGapPath(gap.Path),
		Evidence: SortedUniqueTrimmedStrings(gap.Evidence),
	}
}

func normalizeCoverageGapPath(path string) string {
	return filepath.ToSlash(path)
}

func coverageGapIdentity(gap model.CoverageGap) string {
	return gap.Code + "\x00" + gap.Language + "\x00" + gap.Path
}

func coverageGapSortKey(gap model.CoverageGap) string {
	return coverageGapIdentity(gap) + "\x00" + strings.Join(gap.Evidence, "\x00")
}
