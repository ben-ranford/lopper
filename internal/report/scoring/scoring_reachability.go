package scoring

import (
	"math"
	"strings"

	"github.com/ben-ranford/lopper/internal/report/model"
)

const (
	// ReachabilityConfidenceModelV2 identifies the current report scoring model.
	ReachabilityConfidenceModelV2 = "reachability-v2"

	reachabilityWeightRuntimeCorrelation = 0.20
	reachabilityWeightExportInventory    = 0.30
	reachabilityWeightImportPrecision    = 0.20
	reachabilityWeightUsageUncertainty   = 0.15
	reachabilityWeightDynamicLoader      = 0.10
	reachabilityWeightRiskSeverity       = 0.05

	confidenceReasonRuntimeOverlap          = "runtime-overlap"
	confidenceReasonRuntimeStaticOnly       = "runtime-static-only"
	confidenceReasonRuntimeEvidenceAbsent   = "runtime-evidence-absent"
	confidenceReasonRuntimeOnlyUsage        = "runtime-only-usage"
	confidenceReasonExportInventoryKnown    = "export-inventory-known"
	confidenceReasonMissingExportInventory  = "missing-export-inventory"
	confidenceReasonPreciseStaticImports    = "precise-static-imports"
	confidenceReasonLimitedImportEvidence   = "limited-static-import-evidence"
	confidenceReasonWildcardImport          = "wildcard-import"
	confidenceReasonUsageUncertaintyClear   = "usage-uncertainty-clear"
	confidenceReasonRepoUsageUncertainty    = "repo-usage-uncertainty"
	confidenceReasonEntryPointsStatic       = "dependency-entrypoints-static"
	confidenceReasonDependencyDynamicLoader = "dependency-dynamic-loader"
	confidenceReasonNoRiskCues              = "no-risk-cues"
	confidenceReasonRiskLow                 = "risk-low"
	confidenceReasonRiskMedium              = "risk-medium"
	confidenceReasonRiskHigh                = "risk-high"
	confidenceReasonRiskCritical            = "risk-critical"
)

var orderedConfidenceReasonCodeValues = [...]string{
	confidenceReasonRuntimeOverlap,
	confidenceReasonRuntimeStaticOnly,
	confidenceReasonRuntimeEvidenceAbsent,
	confidenceReasonRuntimeOnlyUsage,
	confidenceReasonExportInventoryKnown,
	confidenceReasonMissingExportInventory,
	confidenceReasonPreciseStaticImports,
	confidenceReasonLimitedImportEvidence,
	confidenceReasonWildcardImport,
	confidenceReasonUsageUncertaintyClear,
	confidenceReasonRepoUsageUncertainty,
	confidenceReasonEntryPointsStatic,
	confidenceReasonDependencyDynamicLoader,
	confidenceReasonNoRiskCues,
	confidenceReasonRiskCritical,
	confidenceReasonRiskHigh,
	confidenceReasonRiskMedium,
	confidenceReasonRiskLow,
}

type evaluatedReachabilitySignal struct {
	signal  model.ReachabilitySignal
	summary string
}

func AnnotateReachabilityConfidence(reportData *model.Report) {
	if reportData == nil {
		return
	}
	for depIndex := range reportData.Dependencies {
		reportData.Dependencies[depIndex].ReachabilityConfidence = buildReachabilityConfidence(reportData.Dependencies[depIndex], reportData.UsageUncertainty)
	}
}

func dependencyConfidenceSignal(dep model.DependencyReport) (float64, []string) {
	confidence := resolveReachabilityConfidence(dep)
	if confidence == nil {
		return 0, nil
	}
	return confidence.Score, reachabilityRationale(confidence)
}

func resolveReachabilityConfidence(dep model.DependencyReport) *model.ReachabilityConfidence {
	if dep.ReachabilityConfidence != nil {
		return dep.ReachabilityConfidence
	}
	return buildReachabilityConfidence(dep, nil)
}

func buildReachabilityConfidence(dep model.DependencyReport, usage *model.UsageUncertainty) *model.ReachabilityConfidence {
	evaluated := []evaluatedReachabilitySignal{
		runtimeCorrelationConfidenceSignal(dep.RuntimeUsage),
		exportInventoryConfidenceSignal(dep),
		importPrecisionConfidenceSignal(dep),
		usageUncertaintyConfidenceSignal(usage),
		dynamicLoaderConfidenceSignal(dep.RiskCues),
		riskSeverityConfidenceSignal(dep.RiskCues),
	}

	signals := make([]model.ReachabilitySignal, 0, len(evaluated))
	reasonCodes := make([]string, 0, len(evaluated))
	score := 0.0
	for _, item := range evaluated {
		signal := item.signal
		signal.Score = RoundTo(clamp(signal.Score, 0, 100), 1)
		signal.Weight = RoundTo(signal.Weight, 3)
		contribution := signal.Score * signal.Weight
		signal.Contribution = RoundTo(contribution, 1)
		score += contribution
		signals = append(signals, signal)
		if signal.Code != "" {
			reasonCodes = append(reasonCodes, signal.Code)
		}
	}

	return &model.ReachabilityConfidence{
		Model:          ReachabilityConfidenceModelV2,
		Score:          RoundTo(clamp(score, 0, 100), 1),
		Summary:        summarizeReachabilityConfidence(evaluated),
		RationaleCodes: orderedConfidenceReasonCodes(reasonCodes),
		Signals:        signals,
	}
}

func runtimeCorrelationConfidenceSignal(usage *model.RuntimeUsage) evaluatedReachabilitySignal {
	switch RuntimeUsageCorrelation(usage) {
	case model.RuntimeCorrelationOverlap:
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRuntimeOverlap,
				Score:     100,
				Weight:    reachabilityWeightRuntimeCorrelation,
				Rationale: "runtime and static evidence overlap for this dependency",
			},
			summary: "runtime overlap",
		}
	case model.RuntimeCorrelationStaticOnly:
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRuntimeStaticOnly,
				Score:     70,
				Weight:    reachabilityWeightRuntimeCorrelation,
				Rationale: "runtime trace did not load the dependency, so confidence relies on static evidence",
			},
			summary: "static-only runtime",
		}
	case model.RuntimeCorrelationRuntimeOnly:
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRuntimeOnlyUsage,
				Score:     15,
				Weight:    reachabilityWeightRuntimeCorrelation,
				Rationale: "runtime-only usage indicates weaker static reachability evidence",
			},
			summary: "runtime-only",
		}
	default:
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRuntimeEvidenceAbsent,
				Score:     65,
				Weight:    reachabilityWeightRuntimeCorrelation,
				Rationale: "no runtime trace evidence was available for this dependency",
			},
			summary: "no runtime trace",
		}
	}
}

func exportInventoryConfidenceSignal(dep model.DependencyReport) evaluatedReachabilitySignal {
	if dep.TotalExportsCount > 0 {
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonExportInventoryKnown,
				Score:     100,
				Weight:    reachabilityWeightExportInventory,
				Rationale: "export inventory is available for deterministic symbol coverage",
			},
			summary: "export inventory",
		}
	}
	score := 20.0
	rationale := "export inventory is unavailable, so coverage is estimated from partial evidence"
	if hasStaticImportEvidence(dep) {
		score = 35
		rationale = "export inventory is unavailable, but static import evidence still anchors coverage estimates"
	}
	return evaluatedReachabilitySignal{
		signal: model.ReachabilitySignal{
			Code:      confidenceReasonMissingExportInventory,
			Score:     score,
			Weight:    reachabilityWeightExportInventory,
			Rationale: rationale,
		},
		summary: "no export inventory",
	}
}

func importPrecisionConfidenceSignal(dep model.DependencyReport) evaluatedReachabilitySignal {
	switch {
	case hasWildcardImport(dep.UsedImports) || hasWildcardImport(dep.UnusedImports) || hasWildcardImport(dep.SuppressedUnusedImports):
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonWildcardImport,
				Score:     35,
				Weight:    reachabilityWeightImportPrecision,
				Rationale: "wildcard or namespace imports reduce per-symbol reachability precision",
			},
			summary: "wildcard import",
		}
	case hasStaticImportEvidence(dep):
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonPreciseStaticImports,
				Score:     100,
				Weight:    reachabilityWeightImportPrecision,
				Rationale: "explicit static imports provide precise symbol attribution",
			},
			summary: "precise imports",
		}
	default:
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonLimitedImportEvidence,
				Score:     65,
				Weight:    reachabilityWeightImportPrecision,
				Rationale: "static import evidence is limited, so symbol attribution is less precise",
			},
			summary: "limited import evidence",
		}
	}
}

func usageUncertaintyConfidenceSignal(usage *model.UsageUncertainty) evaluatedReachabilitySignal {
	if usage == nil || usage.UncertainImportUses <= 0 {
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonUsageUncertaintyClear,
				Score:     100,
				Weight:    reachabilityWeightUsageUncertainty,
				Rationale: "no unresolved dynamic import or require usage was observed",
			},
		}
	}

	total := usage.ConfirmedImportUses + usage.UncertainImportUses
	if total <= 0 {
		total = usage.UncertainImportUses
	}
	ratio := float64(usage.UncertainImportUses) / float64(total)
	penalty := math.Min(40, ratio*60)
	score := 100 - penalty
	return evaluatedReachabilitySignal{
		signal: model.ReachabilitySignal{
			Code:      confidenceReasonRepoUsageUncertainty,
			Score:     score,
			Weight:    reachabilityWeightUsageUncertainty,
			Rationale: "unresolved dynamic import or require usage reduces confidence with a bounded repo-level penalty",
		},
		summary: "repo uncertainty",
	}
}

func dynamicLoaderConfidenceSignal(cues []model.RiskCue) evaluatedReachabilitySignal {
	if hasRiskCode(cues, "dynamic-loader") {
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonDependencyDynamicLoader,
				Score:     35,
				Weight:    reachabilityWeightDynamicLoader,
				Rationale: "dependency entrypoints use dynamic loading, which weakens deterministic reachability scoring",
			},
			summary: "dynamic entrypoints",
		}
	}
	return evaluatedReachabilitySignal{
		signal: model.ReachabilitySignal{
			Code:      confidenceReasonEntryPointsStatic,
			Score:     100,
			Weight:    reachabilityWeightDynamicLoader,
			Rationale: "dependency entrypoints appear statically declared",
		},
	}
}

func riskSeverityConfidenceSignal(cues []model.RiskCue) evaluatedReachabilitySignal {
	switch highestRiskSeverity(cues) {
	case "critical":
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRiskCritical,
				Score:     40,
				Weight:    reachabilityWeightRiskSeverity,
				Rationale: "critical-severity dependency risk cues limit reachability confidence",
			},
			summary: "risk critical",
		}
	case "high":
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRiskHigh,
				Score:     40,
				Weight:    reachabilityWeightRiskSeverity,
				Rationale: "high-severity dependency risk cues limit reachability confidence",
			},
			summary: "risk high",
		}
	case "medium":
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRiskMedium,
				Score:     65,
				Weight:    reachabilityWeightRiskSeverity,
				Rationale: "medium-severity dependency risk cues reduce reachability confidence",
			},
			summary: "risk medium",
		}
	case "low":
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonRiskLow,
				Score:     85,
				Weight:    reachabilityWeightRiskSeverity,
				Rationale: "low-severity dependency risk cues slightly reduce reachability confidence",
			},
			summary: "risk low",
		}
	default:
		return evaluatedReachabilitySignal{
			signal: model.ReachabilitySignal{
				Code:      confidenceReasonNoRiskCues,
				Score:     100,
				Weight:    reachabilityWeightRiskSeverity,
				Rationale: "no additional dependency risk cues reduced reachability confidence",
			},
		}
	}
}

// RuntimeUsageCorrelation reads the explicit correlation or the legacy runtime flags.
func RuntimeUsageCorrelation(usage *model.RuntimeUsage) model.RuntimeCorrelation {
	if usage == nil {
		return ""
	}
	if usage.Correlation != "" {
		return usage.Correlation
	}
	if usage.RuntimeOnly {
		return model.RuntimeCorrelationRuntimeOnly
	}
	if usage.LoadCount > 0 {
		return model.RuntimeCorrelationOverlap
	}
	return model.RuntimeCorrelationStaticOnly
}

func hasStaticImportEvidence(dep model.DependencyReport) bool {
	return len(dep.UsedImports)+len(dep.UnusedImports)+len(dep.SuppressedUnusedImports) > 0
}

func hasRiskCode(cues []model.RiskCue, code string) bool {
	for _, cue := range cues {
		if strings.EqualFold(strings.TrimSpace(cue.Code), code) {
			return true
		}
	}
	return false
}

func highestRiskSeverity(cues []model.RiskCue) string {
	highest := ""
	weight := 0
	for _, cue := range cues {
		currentWeight := riskSeverityWeight(cue.Severity)
		if currentWeight <= weight {
			continue
		}
		weight = currentWeight
		highest = strings.ToLower(strings.TrimSpace(cue.Severity))
	}
	return highest
}

func riskSeverityWeight(value string) int {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func summarizeReachabilityConfidence(signals []evaluatedReachabilitySignal) string {
	parts := make([]string, 0, 3)
	for _, signal := range signals {
		if signal.summary == "" {
			continue
		}
		if signal.signal.Score >= 100 && !alwaysIncludeReachabilitySignal(signal.signal.Code) {
			continue
		}
		parts = append(parts, signal.summary)
		if len(parts) == 3 {
			break
		}
	}
	return strings.Join(parts, "; ")
}

func reachabilityRationale(confidence *model.ReachabilityConfidence) []string {
	if confidence == nil {
		return nil
	}
	rationale := make([]string, 0, len(confidence.Signals))
	for _, signal := range confidence.Signals {
		if strings.TrimSpace(signal.Rationale) == "" {
			continue
		}
		if signal.Score >= 100 && !alwaysIncludeReachabilitySignal(signal.Code) {
			continue
		}
		rationale = append(rationale, signal.Rationale)
	}
	if len(rationale) == 0 && confidence.Summary != "" {
		rationale = append(rationale, confidence.Summary)
	}
	return rationale
}

func alwaysIncludeReachabilitySignal(code string) bool {
	switch code {
	case confidenceReasonRuntimeOverlap, confidenceReasonExportInventoryKnown, confidenceReasonPreciseStaticImports:
		return true
	default:
		return false
	}
}

func hasWildcardImport(imports []model.ImportUse) bool {
	for _, imp := range imports {
		if imp.Name == "*" {
			return true
		}
	}
	return false
}
