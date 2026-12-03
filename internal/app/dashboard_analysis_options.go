package app

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ben-ranford/lopper/internal/analysis"
	"github.com/ben-ranford/lopper/internal/dashboard"
	"github.com/ben-ranford/lopper/internal/safeio"
	"github.com/ben-ranford/lopper/internal/workspace"
)

func validateDashboardAnalysisOptions(options dashboard.AnalysisOptions) error {
	switch normalizedDashboardOption(options.ScopeMode) {
	case "", analysis.ScopeModeRepo, analysis.ScopeModePackage, analysis.ScopeModeChangedPackages:
	default:
		return fmt.Errorf("invalid dashboard scope mode %q", *options.ScopeMode)
	}
	switch normalizedDashboardOption(options.RuntimeProfile) {
	case "", "node-import", "node-require", "browser-import", "browser-require":
		return nil
	default:
		return fmt.Errorf("invalid dashboard runtime profile %q", *options.RuntimeProfile)
	}
}

func dashboardExecutionOptions(repo dashboard.RepoInput) analysisExecutionOptions {
	options := repo.Analysis
	tracePath := strings.TrimSpace(optionValue(options.RuntimeTrace, ""))
	if tracePath != "" && !filepath.IsAbs(tracePath) {
		tracePath = filepath.Join(repo.Path, tracePath)
	}
	return analysisExecutionOptions{
		scopeMode:      cmp.Or(normalizedDashboardOption(options.ScopeMode), analysis.ScopeModeRepo),
		runtimeProfile: cmp.Or(normalizedDashboardOption(options.RuntimeProfile), "node-import"),
		runtimeTrace:   tracePath,
		include:        slices.Clone(optionValue(options.Include, nil)),
		exclude:        slices.Clone(optionValue(options.Exclude, nil)),
		cache:          dashboardCacheOptions(options),
	}
}

func dashboardCacheOptions(options dashboard.AnalysisOptions) *analysis.CacheOptions {
	if options.Cache == nil && options.CachePath == nil && options.CacheReadOnly == nil {
		return nil
	}
	return &analysis.CacheOptions{
		Enabled:  optionValue(options.Cache, true),
		Path:     strings.TrimSpace(optionValue(options.CachePath, "")),
		ReadOnly: optionValue(options.CacheReadOnly, false),
	}
}

func resolveDashboardLocalAnalysisCache(repoPath string, options *analysis.CacheOptions) *analysis.CacheOptions {
	if options == nil || !options.Enabled || options.Path == "" {
		return options
	}
	root, err := workspace.NormalizeRepoPath(repoPath)
	if err != nil {
		return options
	}
	path := filepath.Clean(options.Path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	// A repository-local location can be used for writes without opting into
	// read hits from files controlled by that repository.
	resolved := *options
	resolved.Path = ""
	resolved.ResolvedPath = path
	if dashboardAnalysisCachePathWithin(root, path) {
		return &resolved
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return options
	}
	resolvedPath, err := resolveDashboardAnalysisCacheDirectory(path)
	if err != nil {
		return options
	}
	if dashboardAnalysisCachePathWithin(resolvedRoot, resolvedPath) {
		return &resolved
	}
	checkoutRoot := dashboardLocalCacheCheckoutRoot(resolvedRoot, resolvedPath)
	if checkoutRoot == "" {
		return options
	}
	resolved.ResolvedPath = resolvedPath
	resolved.RepositoryWriteRoot = checkoutRoot
	return &resolved
}

func dashboardLocalCacheCheckoutRoot(root, path string) string {
	for parent := filepath.Dir(root); parent != root; parent = filepath.Dir(root) {
		root = parent
		if !dashboardAnalysisCachePathWithin(root, path) {
			continue
		}
		// A worktree gitfile marks the boundary at its own directory. The
		// location recorded inside it is not part of cache resolution.
		info, err := os.Lstat(filepath.Join(root, ".git"))
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return root
		}
	}
	return ""
}

func resolveDashboardRemoteAnalysisCache(repo dashboard.RepoInput, cacheRoot string, options *analysis.CacheOptions) (*analysis.CacheOptions, error) {
	if options == nil || !options.Enabled {
		return options, nil
	}
	path, err := dashboardRemoteAnalysisCachePath(repo, cacheRoot, options.Path)
	if err != nil {
		return nil, fmt.Errorf("resolve remote analysis cache: %w", err)
	}
	resolved := *options
	resolved.Path = path
	return &resolved, nil
}

func dashboardRemoteAnalysisCachePath(repo dashboard.RepoInput, cacheRoot, path string) (string, error) {
	// The host config selects the checkout cache root. Resolve its aliases
	// before comparing it with explicit paths and give analysis a reserved
	// subtree outside the generated checkout directories.
	root, err := filepath.EvalSymlinks(cacheRoot)
	if err != nil {
		return "", err
	}
	spec, err := parseDashboardRepoURL(repo.RepoURL)
	if err != nil {
		return "", err
	}
	repoRoot, err := dashboardCheckoutPath(filepath.Join(root, "analysis"), spec, repo.Revision, false)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		if path != "" && !filepath.IsLocal(path) {
			return "", fmt.Errorf("relative cache path escapes the repository analysis cache: %q", path)
		}
		path = filepath.Join(repoRoot, path)
	}
	resolvedPath, err := resolveDashboardAnalysisCacheDirectory(path)
	if err != nil {
		return "", err
	}
	if dashboardAnalysisCachePathWithin(root, resolvedPath) && !dashboardAnalysisCachePathWithin(repoRoot, resolvedPath) {
		return "", fmt.Errorf("cache path overlaps managed dashboard checkout storage: %q", path)
	}
	return resolvedPath, nil
}

func resolveDashboardAnalysisCacheDirectory(path string) (string, error) {
	root, ancestor, missing, err := safeio.OpenRootExistingAncestorNoFollow(path)
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{ancestor}, missing...)...), root.Close()
}

func dashboardAnalysisCachePathWithin(root, path string) bool {
	if dashboardPathWithinDir(root, path) {
		return true
	}
	// A case-insensitive volume can expose the same directory under another
	// spelling even when filepath.Rel classifies the paths as unrelated.
	for current := path; ; current = filepath.Dir(current) {
		if strings.EqualFold(root, current) {
			rootInfo, rootErr := os.Stat(root)
			currentInfo, currentErr := os.Stat(current)
			return rootErr == nil && currentErr == nil && os.SameFile(rootInfo, currentInfo)
		}
		if filepath.Dir(current) == current {
			return false
		}
	}
}

func normalizedDashboardOption(value *string) string {
	return strings.ToLower(strings.TrimSpace(optionValue(value, "")))
}

func optionValue[T any](option *T, fallback T) T {
	if option != nil {
		return *option
	}
	return fallback
}
