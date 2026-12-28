package analysis

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ben-ranford/lopper/internal/lang/shared"
	"github.com/ben-ranford/lopper/internal/language"
	"github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/runtime"
	"github.com/ben-ranford/lopper/internal/thresholds"
	"github.com/ben-ranford/lopper/internal/workspace"
)

const (
	pythonRuntimeTraceFeature   = "python-runtime-trace"
	pythonRuntimeCaptureFeature = "python-runtime-capture"
)

type analysisPipeline struct {
	service          *Service
	request          Request
	repoPath         string
	analysisRepoPath string
	scopeWarnings    []string
	cleanupFn        func()
	candidates       []language.Candidate
	cache            *analysisCache
	reports          []report.Report
	warnings         []string
	analyzedRoots    []string
	identityPolicy   identityDiscoveryPolicy
}

func (s *Service) newAnalysisPipeline(ctx context.Context, req Request) (*analysisPipeline, error) {
	repoPath, err := s.prepareAnalysis(req)
	if err != nil {
		return nil, err
	}

	req.ScopeMode = normalizeScopeMode(req.ScopeMode)
	req.Cache = normalizeCacheOptionsForRepository(req.Cache, repoPath)
	cacheOptions := resolveCacheOptions(req.Cache, repoPath)
	cacheRoot := ""
	if cacheOptions.Enabled {
		cacheRoot = cacheOptions.Path
	}
	analysisRepoPath, scopeWarnings, cleanupFn, err := applyPathScopeWithContext(ctx, repoPath, req.IncludePatterns, req.ExcludePatterns, cacheRoot)
	if err != nil {
		return nil, err
	}
	candidates, err := s.resolveCandidates(ctx, analysisRepoPath, req)
	if err != nil {
		cleanupFn()
		return nil, err
	}

	cache := newAnalysisCache(req, repoPath, analysisRepoPath)
	cache.observeInputRead = s.observeCacheInputRead
	cache.deferWrites = true
	return &analysisPipeline{
		service:          s,
		request:          req,
		repoPath:         repoPath,
		analysisRepoPath: analysisRepoPath,
		scopeWarnings:    scopeWarnings,
		cleanupFn:        cleanupFn,
		candidates:       candidates,
		cache:            cache,
		identityPolicy:   identityDiscoveryPolicy{limit: selectedGradleIdentityLimit(candidates)},
	}, nil
}

func (p *analysisPipeline) cleanup() {
	if p.cache != nil {
		p.cache.pending = nil
	}
	for i := range p.reports {
		clearMavenEvidence(&p.reports[i])
	}
	if p.cleanupFn != nil {
		p.cleanupFn()
	}
}

func (p *analysisPipeline) execute(ctx context.Context) error {
	reports, warnings, analyzedRoots, err := p.service.runCandidates(ctx, p.request, p.analysisRepoPath, p.candidates, p.cache, p.repoPath)
	if err != nil {
		return err
	}
	runtimeWarnings, runtimeTracePath, pythonRuntimeTraceCaptured := captureRuntimeTraceIfNeeded(ctx, p.request, p.repoPath, p.cache, p.candidates)
	p.reports = reports
	warnings = append(warnings, runtimeWarnings...)
	p.warnings = warnings
	p.analyzedRoots = analyzedRoots
	p.request.RuntimeTracePath = runtimeTracePath
	p.request.PythonRuntimeTraceCaptured = pythonRuntimeTraceCaptured
	return nil
}

func (p *analysisPipeline) finalReport() (report.Report, error) {
	return p.finalReportWithContext(context.Background())
}
func (p *analysisPipeline) finalReportWithContext(ctx context.Context) (report.Report, error) {
	defer func() {
		if p.cache != nil {
			p.cache.pending = nil
		}
		for i := range p.reports {
			clearMavenEvidence(&p.reports[i])
		}
	}()
	reportData := report.Report{
		RepoPath: p.repoPath,
		Warnings: p.collectWarnings(),
		Cache:    p.cacheMetadata(),
	}
	if len(p.reports) == 0 {
		reportData.Warnings = append(reportData.Warnings, "no language adapter produced results")
		return p.finalizeAndPublish(ctx, reportData)
	}

	maven, present, err := mergedMavenEvidence(p.analysisRepoPath, p.reports)
	if err != nil {
		return report.Report{}, err
	}
	merged := mergeReportsWithIdentityRoot(p.repoPath, p.analysisRepoPath, p.reports)
	merged.MavenManifests = maven
	merged.MavenManifestCatalog = present
	merged.Warnings = append(merged.Warnings, reportData.Warnings...)
	merged.Cache = reportData.Cache
	return p.finalizeAndPublish(ctx, merged)
}

func (p *analysisPipeline) collectWarnings() []string {
	warnings := append([]string(nil), p.scopeWarnings...)
	warnings = append(warnings, p.warnings...)
	if p.cache != nil {
		warnings = append(warnings, p.cache.takeWarnings()...)
	}
	return warnings
}

func (p *analysisPipeline) cacheMetadata() *report.CacheMetadata {
	if p.cache == nil {
		return nil
	}
	return p.cache.metadataSnapshot()
}

func (p *analysisPipeline) remappedAnalyzedRoots() []string {
	return remapRepositoryPaths(p.analyzedRoots, p.analysisRepoPath, p.repoPath)
}

func finalizeReportWithContext(ctx context.Context, req Request, repoPath, identityRepoPath string, analyzedRoots []string, reportData report.Report) (report.Report, error) {
	return finalizeReportWithIdentityPolicy(ctx, req, repoPath, identityRepoPath, analyzedRoots, reportData, identityDiscoveryPolicy{})
}
func finalizeReportWithIdentityPolicy(ctx context.Context, req Request, repoPath, identityRepoPath string, analyzedRoots []string, reportData report.Report, identityPolicy identityDiscoveryPolicy) (result report.Report, resultErr error) {
	defer func() { clearMavenEvidence(&reportData); clearMavenEvidence(&result) }()
	if err := ctx.Err(); err != nil {
		return report.Report{}, err
	}
	var err error
	pythonRuntimeTraceEnabled := req.Features.Enabled(pythonRuntimeTraceFeature) ||
		(req.PythonRuntimeTraceCaptured && req.Features.Enabled(pythonRuntimeCaptureFeature))
	reportData, err = annotateRuntimeTraceIfPresent(req.RuntimeTracePath, req.Language, reportData, pythonRuntimeTraceEnabled)
	if err != nil {
		return report.Report{}, err
	}

	lowConfidenceThreshold := float64(resolveLowConfidenceWarningThreshold(req.LowConfidenceWarningPercent))
	annotateDerivedDependencyMetrics(reportData.Dependencies)
	if identityPreviewEnabled(req) {
		if err := annotateDependencyIdentitiesChecked(ctx, identityRepoPath, &reportData, identityPolicy); err != nil {
			return report.Report{}, err
		}
		if err := ctx.Err(); err != nil {
			return report.Report{}, err
		}
	}
	report.AnnotateReachabilityConfidence(&reportData)
	report.AnnotateFindingConfidence(reportData.Dependencies)
	report.FilterFindingsByConfidence(reportData.Dependencies, lowConfidenceThreshold)
	report.NormalizeDependencyLicenses(reportData.Dependencies)
	report.ApplyLicensePolicy(reportData.Dependencies, req.LicenseDenyList)
	reportData.Scope = scopeMetadata(req.ScopeMode, repoPath, analyzedRoots)
	report.AnnotateRemovalCandidateScoresWithWeights(reportData.Dependencies, resolveRemovalCandidateWeights(req.RemovalCandidateWeights))
	report.FinalizeDerivedState(&reportData)
	reportData.SchemaVersion = report.SchemaVersion
	return reportData, nil
}

func resolveRemovalCandidateWeights(weights *report.RemovalCandidateWeights) report.RemovalCandidateWeights {
	if weights == nil {
		return report.DefaultRemovalCandidateWeights()
	}
	return report.NormalizeRemovalCandidateWeights(*weights)
}

func resolveLowConfidenceWarningThreshold(threshold *int) int {
	if threshold != nil {
		return *threshold
	}
	return thresholds.Defaults().LowConfidenceWarningPercent
}

func candidateRoots(roots []string, repoPath string) []string {
	if len(roots) == 0 {
		return []string{repoPath}
	}
	return roots
}

func normalizeScopeMode(mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case ScopeModeRepo, ScopeModeChangedPackages:
		return mode
	default:
		return ScopeModePackage
	}
}

const ChangedPackagesFallbackWarningPrefix = "unable to resolve changed packages; falling back to package scope: "

func scopedCandidateRoots(scopeMode string, roots []string, repoPath string) ([]string, []string) {
	return scopedCandidateRootsForRequest(Request{ScopeMode: scopeMode}, roots, repoPath, repoPath)
}

func scopedCandidateRootsForRequest(req Request, roots []string, repoPath, workspacePath string) ([]string, []string) {
	switch normalizeScopeMode(req.ScopeMode) {
	case ScopeModeRepo:
		return []string{repoPath}, nil
	case ScopeModeChangedPackages:
		baseRoots := candidateRoots(roots, repoPath)
		if req.ChangedFilesExplicit {
			return changedRoots(baseRoots, repoPath, remapRepositoryPaths(req.ChangedFiles, workspacePath, repoPath)), nil
		}
		changedFiles, err := workspace.ChangedFilesInPath(workspacePath)
		if err != nil {
			return baseRoots, []string{ChangedPackagesFallbackWarningPrefix + err.Error()}
		}
		return changedRoots(baseRoots, repoPath, changedFiles), nil
	default:
		return candidateRoots(roots, repoPath), nil
	}
}

func changedRoots(roots []string, repoPath string, changedFiles []string) []string {
	if len(roots) == 0 || len(changedFiles) == 0 {
		return nil
	}
	rootIndex := changedRootIndex(roots, repoPath)
	if len(rootIndex) == 0 {
		return nil
	}

	changed := make([]string, 0, len(roots))
	seen := make(map[string]struct{}, len(roots))
	for _, file := range changedFiles {
		changed = appendChangedRootAncestors(changed, seen, rootIndex, absoluteChangedPath(repoPath, file))
	}
	return uniqueSorted(changed)
}

func appendChangedRootAncestors(changed []string, seen map[string]struct{}, rootIndex map[string][]string, path string) []string {
	for current := path; ; {
		changed = appendChangedRoots(changed, seen, rootIndex[current])
		parent := filepath.Dir(current)
		if parent == current {
			return changed
		}
		current = parent
	}
}

func appendChangedRoots(changed []string, seen map[string]struct{}, roots []string) []string {
	for _, root := range roots {
		if _, exists := seen[root]; exists {
			continue
		}
		seen[root] = struct{}{}
		changed = append(changed, root)
	}
	return changed
}

func changedRootIndex(roots []string, repoPath string) map[string][]string {
	index := make(map[string][]string, len(roots))
	for _, root := range roots {
		path := absoluteRootPath(repoPath, root)
		index[path] = append(index[path], root)
	}
	return index
}

func absoluteRootPath(repoPath, root string) string {
	if filepath.IsAbs(root) {
		return filepath.Clean(root)
	}
	return filepath.Clean(filepath.Join(repoPath, root))
}

func absoluteChangedPath(repoPath, file string) string {
	if filepath.IsAbs(file) {
		return filepath.Clean(file)
	}
	return filepath.Clean(filepath.Join(repoPath, file))
}

func rootContainsFile(root, file string) bool {
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return false
	}
	return rel == "." || !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".."
}

func scopeMetadata(mode, repoPath string, roots []string) *report.ScopeMetadata {
	packages := make([]string, 0, len(roots))
	for _, root := range uniqueSorted(roots) {
		rel, err := filepath.Rel(repoPath, root)
		if err != nil {
			continue
		}
		if rel == "" {
			rel = "."
		}
		packages = append(packages, filepath.ToSlash(rel))
	}
	return &report.ScopeMetadata{
		Mode:     normalizeScopeMode(mode),
		Packages: packages,
	}
}

// uniqueSorted returns a sorted copy with exact duplicates removed. It preserves
// whitespace and empty strings, never mutates values, and returns nil for no input.
func uniqueSorted(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	items := append([]string(nil), values...)
	sort.Strings(items)
	unique := items[:1]
	for i := 1; i < len(items); i++ {
		if items[i] != items[i-1] {
			unique = append(unique, items[i])
		}
	}
	return unique
}

func normalizeCandidateRoot(repoPath, root string) string {
	normalized := root
	if !filepath.IsAbs(normalized) {
		normalized = filepath.Join(repoPath, normalized)
	}
	normalized = filepath.Clean(normalized)
	if !shared.IsPathWithin(repoPath, normalized) {
		return ""
	}
	return normalized
}

func remapRepositoryPaths(paths []string, fromRepoPath, toRepoPath string) []string {
	if fromRepoPath == toRepoPath || len(paths) == 0 {
		return paths
	}
	remapped := make([]string, 0, len(paths))
	for _, pathname := range paths {
		rel, err := filepath.Rel(fromRepoPath, pathname)
		if err != nil || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
			remapped = append(remapped, pathname)
			continue
		}
		remapped = append(remapped, filepath.Join(toRepoPath, rel))
	}
	return uniqueSorted(remapped)
}

func annotateRuntimeTraceIfPresent(runtimeTracePath, languageID string, reportData report.Report, pythonRuntimeTraceEnabled bool) (report.Report, error) {
	if runtimeTracePath == "" {
		return reportData, nil
	}
	supportedLanguages := supportedRuntimeTraceLanguages(languageID, pythonRuntimeTraceEnabled)
	if len(supportedLanguages) == 0 {
		return reportData, nil
	}
	traceData, err := runtime.Load(runtimeTracePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			reportData.Warnings = append(reportData.Warnings, "runtime trace file not found; continuing with static analysis")
			return reportData, nil
		}
		return report.Report{}, err
	}
	return runtime.Annotate(reportData, traceData, runtime.AnnotateOptions{
		IncludeRuntimeOnlyRows: true,
		SupportedLanguages:     supportedLanguages,
	}), nil
}

func isMultiLanguage(languageID string) bool {
	languageID = strings.TrimSpace(strings.ToLower(languageID))
	return languageID == language.All
}

func supportsJSTraceLanguage(languageID string) bool {
	switch strings.TrimSpace(strings.ToLower(languageID)) {
	case "", "auto", language.All, "js-ts":
		return true
	default:
		return false
	}
}

func supportedRuntimeTraceLanguages(languageID string, pythonRuntimeTraceEnabled bool) []string {
	supported := make([]string, 0, 2)
	if supportsJSTraceLanguage(languageID) {
		supported = append(supported, "js-ts")
	}
	if pythonRuntimeTraceEnabled && supportsPythonTraceLanguage(languageID) {
		supported = append(supported, "python")
	}
	return supported
}

func supportsPythonTraceLanguage(languageID string) bool {
	switch strings.TrimSpace(strings.ToLower(languageID)) {
	case "", "auto", language.All, "python", "py":
		return true
	default:
		return false
	}
}
