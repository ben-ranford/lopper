package js

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ben-ranford/lopper/internal/lang/shared"
	"github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/safeio"
)

const (
	jsPnpmWorkspaceFile             = "pnpm-workspace.yaml"
	jsYarnRCFile                    = ".yarnrc.yml"
	maxWorkspaceManifestBytes       = 2 * 1024 * 1024
	maxWorkspaceCatalogPatterns     = 256
	maxWorkspaceCatalogPatternBytes = 1024
	maxWorkspaceCatalogEntries      = 32768
	maxWorkspaceCatalogManifests    = 2048
	maxWorkspaceCatalogMatchWork    = 1 << 25
)

const workspaceCatalogDiscoveryScope = "JavaScript workspace catalog discovery"

var errWorkspaceCatalogMatchWork = errors.New("workspace catalog pattern matching work limit exceeded")

type workspaceDependencyCatalog struct {
	declarations map[string]workspaceDependencyDeclaration
	warnings     []string
	coverageGaps []report.CoverageGap
}

type workspaceCatalogLimits struct {
	entries   int
	manifests int
	matchWork int
}

func defaultWorkspaceCatalogLimits() workspaceCatalogLimits {
	return workspaceCatalogLimits{
		entries: maxWorkspaceCatalogEntries, manifests: maxWorkspaceCatalogManifests, matchWork: maxWorkspaceCatalogMatchWork,
	}
}

type workspaceDiscoveryBudget struct {
	walk       shared.RootedWalkBudget
	matchLimit int
	matchLeft  int
	matchWidth int
}

func newWorkspaceDiscoveryBudget(limits workspaceCatalogLimits, rootManifestPath string, patterns []workspacePattern) *workspaceDiscoveryBudget {
	budget := &workspaceDiscoveryBudget{
		walk: shared.RootedWalkBudget{
			MaxTraversalEntries: limits.entries,
			MaxFiles:            limits.manifests,
			CountCandidate: func(path string, entry fs.DirEntry) bool {
				return isWorkspacePackageManifestEntry(path, entry, rootManifestPath)
			},
			Usage: &shared.RootedWalkUsage{},
		},
		matchLimit: limits.matchWork,
		matchLeft:  limits.matchWork,
	}
	for _, pattern := range patterns {
		budget.matchWidth += len(pattern.regex.String()) + 1
	}
	return budget
}

type workspaceDependencyDeclaration struct {
	declarationDirs map[string]struct{}
}

type pnpmWorkspaceManifest struct {
	Packages []string                  `yaml:"packages"`
	Catalog  map[string]any            `yaml:"catalog"`
	Catalogs map[string]map[string]any `yaml:"catalogs"`
}

type yarnCatalogManifest struct {
	Catalog  map[string]any            `yaml:"catalog"`
	Catalogs map[string]map[string]any `yaml:"catalogs"`
}

type workspacePattern struct {
	exclude bool
	regex   *regexp.Regexp
}

func loadWorkspaceDependencyCatalog(ctx context.Context, repoPath string, limits workspaceCatalogLimits) workspaceDependencyCatalog {
	catalog := workspaceDependencyCatalog{
		declarations: make(map[string]workspaceDependencyDeclaration),
		warnings:     make([]string, 0),
	}
	if strings.TrimSpace(repoPath) == "" {
		return catalog
	}

	rootManifest, rootManifestFound, rootManifestWarning := readWorkspacePackageJSON(repoPath, filepath.Join(repoPath, jsPackageFile))
	if rootManifestWarning != "" {
		catalog.warnings = append(catalog.warnings, rootManifestWarning)
	}

	workspacePatterns := make([]string, 0)
	if rootManifestFound {
		workspacePatterns = append(workspacePatterns, parseWorkspacePatterns(rootManifest.Workspaces)...)
	}

	pnpmManifest, pnpmFound, pnpmWarning := readPnpmWorkspaceManifest(repoPath)
	if pnpmWarning != "" {
		catalog.warnings = append(catalog.warnings, pnpmWarning)
	}
	if pnpmFound {
		workspacePatterns = append(workspacePatterns, pnpmManifest.Packages...)
	}

	yarnManifest, yarnFound, yarnWarning := readYarnCatalogManifest(repoPath)
	if yarnWarning != "" {
		catalog.warnings = append(catalog.warnings, yarnWarning)
	}

	workspacePatterns = dedupeWorkspacePatterns(workspacePatterns)
	hasWorkspaceSignals := pnpmFound || len(workspacePatterns) > 0 || yarnFound
	if !hasWorkspaceSignals {
		catalog.warnings = dedupeWorkspaceWarnings(catalog.warnings)
		return catalog
	}

	if rootManifestFound {
		addManifestDependencies(&catalog, repoPath, rootManifest)
	}
	addCatalogEntries(&catalog, repoPath, pnpmManifest.Catalog, pnpmManifest.Catalogs)
	addCatalogEntries(&catalog, repoPath, yarnManifest.Catalog, yarnManifest.Catalogs)

	if len(workspacePatterns) == 0 {
		catalog.warnings = dedupeWorkspaceWarnings(catalog.warnings)
		return catalog
	}

	workspacePackageDirs, discoveryWarnings, coverageGaps := discoverWorkspacePackageDirs(ctx, repoPath, workspacePatterns, limits)
	catalog.warnings = append(catalog.warnings, discoveryWarnings...)
	catalog.coverageGaps = coverageGaps
	for _, dir := range workspacePackageDirs {
		manifestPath := filepath.Join(dir, jsPackageFile)
		pkg, found, warning := readWorkspacePackageJSON(repoPath, manifestPath)
		if warning != "" {
			catalog.warnings = append(catalog.warnings, warning)
		}
		if !found {
			continue
		}
		addManifestDependencies(&catalog, dir, pkg)
	}

	catalog.warnings = dedupeWorkspaceWarnings(catalog.warnings)
	return catalog
}

func readWorkspacePackageJSON(repoPath, manifestPath string) (packageJSON, bool, string) {
	if strings.TrimSpace(manifestPath) == "" {
		return packageJSON{}, false, ""
	}

	if info, err := os.Stat(manifestPath); err != nil {
		if os.IsNotExist(err) {
			return packageJSON{}, false, ""
		}
		return packageJSON{}, false, fmt.Sprintf("unable to read workspace manifest %s: %v", workspaceDisplayPath(repoPath, manifestPath), err)
	} else if info.IsDir() {
		return packageJSON{}, false, fmt.Sprintf("workspace manifest path is a directory: %s", workspaceDisplayPath(repoPath, manifestPath))
	}

	content, err := safeio.ReadRegularFileUnderLimit(repoPath, manifestPath, maxWorkspaceManifestBytes)
	if err != nil {
		return packageJSON{}, false, fmt.Sprintf("unable to read workspace manifest %s: %v", workspaceDisplayPath(repoPath, manifestPath), err)
	}

	var pkg packageJSON
	if err := json.Unmarshal(content, &pkg); err != nil {
		return packageJSON{}, false, fmt.Sprintf("failed to parse workspace manifest %s: %v", workspaceDisplayPath(repoPath, manifestPath), err)
	}
	return pkg, true, ""
}

func readPnpmWorkspaceManifest(repoPath string) (pnpmWorkspaceManifest, bool, string) {
	path := filepath.Join(repoPath, jsPnpmWorkspaceFile)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return pnpmWorkspaceManifest{}, false, ""
		}
		return pnpmWorkspaceManifest{}, false, fmt.Sprintf("unable to read %s: %v", jsPnpmWorkspaceFile, err)
	}

	manifest, err := shared.ReadYAMLUnderRepoLimit[pnpmWorkspaceManifest](repoPath, path, maxWorkspaceManifestBytes)
	if err != nil {
		return pnpmWorkspaceManifest{}, false, fmt.Sprintf("failed to parse %s: %v", jsPnpmWorkspaceFile, err)
	}
	return manifest, true, ""
}

func readYarnCatalogManifest(repoPath string) (yarnCatalogManifest, bool, string) {
	path := filepath.Join(repoPath, jsYarnRCFile)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return yarnCatalogManifest{}, false, ""
		}
		return yarnCatalogManifest{}, false, fmt.Sprintf("unable to read %s: %v", jsYarnRCFile, err)
	}

	manifest, err := shared.ReadYAMLUnderRepoLimit[yarnCatalogManifest](repoPath, path, maxWorkspaceManifestBytes)
	if err != nil {
		return yarnCatalogManifest{}, false, fmt.Sprintf("failed to parse %s: %v", jsYarnRCFile, err)
	}
	if len(manifest.Catalog) == 0 && len(manifest.Catalogs) == 0 {
		return manifest, false, ""
	}
	return manifest, true, ""
}

func parseWorkspacePatterns(value any) []string {
	patterns := make([]string, 0)
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			pattern, ok := item.(string)
			if !ok {
				continue
			}
			trimmed := strings.TrimSpace(pattern)
			if trimmed != "" {
				patterns = append(patterns, trimmed)
			}
		}
	case map[string]any:
		patterns = append(patterns, parseWorkspacePatterns(typed["packages"])...)
	}
	return dedupeWorkspacePatterns(patterns)
}

func addManifestDependencies(catalog *workspaceDependencyCatalog, declarationDir string, pkg packageJSON) {
	for _, dependencies := range []map[string]string{
		pkg.Dependencies,
		pkg.DevDependencies,
		pkg.PeerDependencies,
		pkg.OptionalDependencies,
	} {
		for name := range dependencies {
			catalog.addDependency(name, declarationDir)
		}
	}
}

func addCatalogEntries(catalog *workspaceDependencyCatalog, declarationDir string, defaults map[string]any, named map[string]map[string]any) {
	for name := range defaults {
		catalog.addDependency(name, declarationDir)
	}
	for _, entries := range named {
		for name := range entries {
			catalog.addDependency(name, declarationDir)
		}
	}
}

func (c *workspaceDependencyCatalog) addDependency(dep, declarationDir string) {
	name := strings.TrimSpace(dep)
	if !isSafeDependencyName(name) {
		return
	}

	entry := c.declarations[name]
	if entry.declarationDirs == nil {
		entry.declarationDirs = make(map[string]struct{})
	}
	if strings.TrimSpace(declarationDir) != "" {
		entry.declarationDirs[declarationDir] = struct{}{}
	}
	c.declarations[name] = entry
}

func discoverWorkspacePackageDirs(ctx context.Context, repoPath string, workspacePatterns []string, limits workspaceCatalogLimits) ([]string, []string, []report.CoverageGap) {
	if warning := workspacePatternBudgetWarning(workspacePatterns); warning != "" {
		return nil, []string{warning}, workspaceCatalogCoverageGap(warning)
	}

	compiledPatterns, warnings := compileWorkspacePatterns(workspacePatterns)
	dirs := make(map[string]struct{})
	rootManifestPath := filepath.Join(repoPath, jsPackageFile)
	budget := newWorkspaceDiscoveryBudget(limits, rootManifestPath, compiledPatterns)
	var gaps []report.CoverageGap

	for _, searchRoot := range workspacePatternSearchRoots(repoPath, workspacePatterns) {
		if ctx.Err() != nil {
			break
		}
		foundDirs, rootWarnings, limitWarning := discoverWorkspacePackageDirsInRoot(ctx, repoPath, rootManifestPath, searchRoot, compiledPatterns, budget)
		warnings = append(warnings, rootWarnings...)
		for dir := range foundDirs {
			dirs[dir] = struct{}{}
		}
		if limitWarning != "" {
			gaps = workspaceCatalogCoverageGap(limitWarning)
			break
		}
	}

	out := make([]string, 0, len(dirs))
	for dir := range dirs {
		out = append(out, dir)
	}
	sort.Strings(out)
	return out, dedupeWorkspaceWarnings(warnings), gaps
}

func workspacePatternBudgetWarning(patterns []string) string {
	if len(patterns) > maxWorkspaceCatalogPatterns {
		return fmt.Sprintf("%s reached the limit of %d workspace patterns; results may be partial", workspaceCatalogDiscoveryScope, maxWorkspaceCatalogPatterns)
	}
	for _, pattern := range patterns {
		if len(pattern) > maxWorkspaceCatalogPatternBytes {
			return fmt.Sprintf("%s reached the workspace pattern size limit of %d bytes; results may be partial", workspaceCatalogDiscoveryScope, maxWorkspaceCatalogPatternBytes)
		}
	}
	return ""
}

func workspaceCatalogCoverageGap(warning string) []report.CoverageGap {
	return []report.CoverageGap{{
		Code: report.CoverageGapJSWorkspaceCatalogLimit, Language: "js-ts", Path: ".", Evidence: []string{warning},
	}}
}

func discoverWorkspacePackageDirsInRoot(ctx context.Context, repoPath, rootManifestPath, searchRoot string, compiledPatterns []workspacePattern, budget *workspaceDiscoveryBudget) (dirs map[string]struct{}, warnings []string, truncated string) {
	dirs = make(map[string]struct{})
	warnings = make([]string, 0)
	if shared.ShouldSkipDir(filepath.Base(searchRoot), skipDirectories) {
		return dirs, warnings, ""
	}

	root, warning := openWorkspaceSearchRoot(repoPath, searchRoot)
	if root == nil {
		if warning != "" {
			warnings = append(warnings, warning)
		}
		return dirs, warnings, ""
	}
	defer func() {
		if err := root.Close(); err != nil {
			warnings = append(warnings, fmt.Sprintf("unable to close workspace search root %q: %v", searchRoot, err))
		}
	}()

	walkErr := shared.WalkRepoFilesWithinRoot(
		ctx,
		searchRoot,
		root,
		budget.walk,
		func(name string) bool { return shared.ShouldSkipDir(name, skipDirectories) },
		workspacePackageDirVisitor(repoPath, rootManifestPath, compiledPatterns, dirs, budget),
	)
	switch {
	case shared.IsPureSentinelError(walkErr, errWorkspaceCatalogMatchWork):
		truncated = fmt.Sprintf("%s reached the pattern matching work limit of %d; results may be partial", workspaceCatalogDiscoveryScope, budget.matchLimit)
	case walkErr != nil:
		truncated, _ = shared.RootedWalkBudgetWarning(workspaceCatalogDiscoveryScope, budget.walk, walkErr)
	}
	if truncated != "" {
		warnings = append(warnings, truncated)
	} else if walkErr != nil {
		warnings = append(warnings, fmt.Sprintf("unable to scan workspace package manifests under %q: %v", searchRoot, walkErr))
	}
	return dirs, warnings, truncated
}

func openWorkspaceSearchRoot(repoPath, searchRoot string) (safeio.Root, string) {
	if _, ok := workspaceRelativeDir(repoPath, searchRoot); !ok {
		return nil, fmt.Sprintf("unable to access workspace search root %q outside repository", searchRoot)
	}

	info, err := os.Lstat(searchRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ""
		}
		return nil, fmt.Sprintf("unable to access workspace search root %q: %v", searchRoot, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Sprintf("unable to open workspace search root %q: path is a symlink", searchRoot)
	}
	if !info.IsDir() {
		return nil, ""
	}

	root, err := safeio.OpenRootNoFollow(searchRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ""
		}
		return nil, fmt.Sprintf("unable to open workspace search root %q: %v", searchRoot, err)
	}
	return root, ""
}

func workspacePackageDirVisitor(repoPath, rootManifestPath string, compiledPatterns []workspacePattern, dirs map[string]struct{}, budget *workspaceDiscoveryBudget) func(string, fs.DirEntry) error {
	return func(path string, entry fs.DirEntry) error {
		if !isWorkspacePackageManifestEntry(path, entry, rootManifestPath) {
			return nil
		}
		dir := filepath.Dir(path)
		matches, err := workspacePackageDirMatches(repoPath, dir, compiledPatterns, budget)
		if matches {
			dirs[dir] = struct{}{}
		}
		return err
	}
}

func isWorkspacePackageManifestEntry(path string, entry fs.DirEntry, rootManifestPath string) bool {
	if entry.Name() != jsPackageFile {
		return false
	}
	return filepath.Clean(path) != filepath.Clean(rootManifestPath)
}

func workspacePackageDirMatches(repoPath, dir string, patterns []workspacePattern, budget *workspaceDiscoveryBudget) (bool, error) {
	relDir, ok := workspaceRelativeDir(repoPath, dir)
	if !ok {
		return false, nil
	}
	// Each compiled pattern can examine the complete candidate path.
	pathWidth := len(relDir) + 1
	if budget.matchWidth > budget.matchLeft/pathWidth {
		return false, errWorkspaceCatalogMatchWork
	}
	budget.matchLeft -= budget.matchWidth * pathWidth
	return matchesWorkspacePatterns(relDir, patterns), nil
}

func workspacePatternSearchRoots(repoPath string, workspacePatterns []string) []string {
	repoRoot := filepath.Clean(repoPath)
	roots := make(map[string]struct{})
	hasPositivePattern := false

	for _, rawPattern := range workspacePatterns {
		pattern, exclude := normalizeWorkspacePattern(rawPattern)
		if pattern == "" || exclude {
			continue
		}
		hasPositivePattern = true

		searchRoot := repoRoot
		literalRoot := workspacePatternLiteralRoot(pattern)
		if literalRoot != "" {
			candidateRoot := filepath.Clean(filepath.Join(repoRoot, filepath.FromSlash(literalRoot)))
			if _, within := workspaceRelativeDir(repoRoot, candidateRoot); within {
				searchRoot = candidateRoot
			}
		}
		roots[searchRoot] = struct{}{}
	}

	if !hasPositivePattern || len(roots) == 0 {
		return []string{repoRoot}
	}

	out := make([]string, 0, len(roots))
	for root := range roots {
		out = append(out, root)
	}
	sort.Strings(out)
	return collapseWorkspaceSearchRoots(out)
}

func workspacePatternLiteralRoot(pattern string) string {
	normalized := strings.TrimSpace(pattern)
	for strings.HasPrefix(normalized, "./") {
		normalized = strings.TrimPrefix(normalized, "./")
	}
	normalized = strings.TrimPrefix(filepath.ToSlash(normalized), "/")

	parts := strings.Split(normalized, "/")
	literalParts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." || strings.ContainsAny(part, "*?[{") {
			break
		}
		literalParts = append(literalParts, part)
	}
	if len(literalParts) == 0 {
		return ""
	}
	return filepath.Join(literalParts...)
}

func collapseWorkspaceSearchRoots(roots []string) []string {
	collapsed := make([]string, 0, len(roots))
	for _, root := range roots {
		nested := false
		for _, existing := range collapsed {
			if _, within := workspaceRelativeDir(existing, root); within {
				nested = true
				break
			}
		}
		if !nested {
			collapsed = append(collapsed, root)
		}
	}
	return collapsed
}

func workspaceRelativeDir(repoPath, dir string) (string, bool) {
	rel, err := filepath.Rel(repoPath, dir)
	if err != nil {
		return "", false
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(clean), true
}

func compileWorkspacePatterns(patterns []string) ([]workspacePattern, []string) {
	compiled := make([]workspacePattern, 0, len(patterns))
	warnings := make([]string, 0)

	for _, raw := range patterns {
		normalized, exclude := normalizeWorkspacePattern(raw)
		if normalized == "" {
			continue
		}
		re, err := compileWorkspacePatternRegex(normalized)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("unable to parse workspace pattern %q: %v", raw, err))
			continue
		}
		compiled = append(compiled, workspacePattern{
			exclude: exclude,
			regex:   re,
		})
	}

	return compiled, dedupeWorkspaceWarnings(warnings)
}

func normalizeWorkspacePattern(pattern string) (string, bool) {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" {
		return "", false
	}
	exclude := false
	if strings.HasPrefix(trimmed, "!") {
		exclude = true
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "!"))
	}
	trimmed = filepath.ToSlash(trimmed)
	trimmed = strings.TrimPrefix(trimmed, "./")
	trimmed = strings.TrimSuffix(trimmed, "/")
	return strings.TrimSpace(trimmed), exclude
}

func compileWorkspacePatternRegex(pattern string) (*regexp.Regexp, error) {
	var builder strings.Builder
	builder.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		switch ch {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				builder.WriteString(".*")
				i++
				continue
			}
			builder.WriteString(`[^/]*`)
		case '?':
			builder.WriteString(`[^/]`)
		case '.', '+', '(', ')', '|', '[', ']', '{', '}', '^', '$', '\\':
			builder.WriteByte('\\')
			builder.WriteByte(ch)
		default:
			builder.WriteByte(ch)
		}
	}
	builder.WriteString("$")
	return regexp.Compile(builder.String())
}

func matchesWorkspacePatterns(relDir string, patterns []workspacePattern) bool {
	if len(patterns) == 0 {
		return true
	}

	matched := workspacePatternDefaultMatch(patterns)
	for _, pattern := range patterns {
		if pattern.regex.MatchString(relDir) {
			matched = !pattern.exclude
		}
	}
	return matched
}

func workspacePatternDefaultMatch(patterns []workspacePattern) bool {
	for _, pattern := range patterns {
		if !pattern.exclude {
			return false
		}
	}
	return true
}

func workspaceDisplayPath(repoPath, targetPath string) string {
	rel, err := filepath.Rel(repoPath, targetPath)
	if err != nil {
		return filepath.Base(targetPath)
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return filepath.Base(targetPath)
	}
	return clean
}

func dedupeWorkspaceWarnings(warnings []string) []string {
	deduped := shared.UniqueTrimmedStrings(warnings)
	sort.Strings(deduped)
	return deduped
}

func dedupeWorkspacePatterns(patterns []string) []string {
	return shared.UniqueTrimmedStrings(patterns)
}
