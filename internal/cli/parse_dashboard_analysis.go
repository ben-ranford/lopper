package cli

import (
	"flag"

	"github.com/ben-ranford/lopper/internal/dashboard"
)

type dashboardAnalysisFlags struct {
	scopeMode      *string
	include        *patternListFlag
	exclude        *patternListFlag
	runtimeProfile *string
	runtimeTrace   *string
	cache          *bool
	cachePath      *string
	cacheReadOnly  *bool
}

func addDashboardAnalysisFlags(fs *flag.FlagSet) dashboardAnalysisFlags {
	flags := dashboardAnalysisFlags{
		scopeMode:      fs.String("scope-mode", "", "analysis scope mode for each repo"),
		runtimeProfile: fs.String("runtime-profile", "", "conditional exports runtime profile"),
		runtimeTrace:   fs.String("runtime-trace", "", "runtime trace path for each repo"),
		cache:          fs.Bool("cache", true, "enable analysis caching"),
		cachePath:      fs.String("cache-path", "", "analysis cache path for each repo"),
		cacheReadOnly:  fs.Bool("cache-readonly", false, "read cache without writing new entries"),
		include:        newPatternListFlag(nil),
		exclude:        newPatternListFlag(nil),
	}
	fs.Var(flags.include, "include", "comma-separated include path globs (repeatable)")
	fs.Var(flags.exclude, "exclude", "comma-separated exclude path globs (repeatable)")
	return flags
}

func (f *dashboardAnalysisFlags) options(visited map[string]bool) dashboard.AnalysisOptions {
	include, exclude := f.include.Values(), f.exclude.Values()
	return dashboard.AnalysisOptions{
		ScopeMode:      dashboardFlag(visited, "scope-mode", f.scopeMode),
		Include:        dashboardFlag(visited, "include", &include),
		Exclude:        dashboardFlag(visited, "exclude", &exclude),
		RuntimeProfile: dashboardFlag(visited, "runtime-profile", f.runtimeProfile),
		RuntimeTrace:   dashboardFlag(visited, "runtime-trace", f.runtimeTrace),
		Cache:          dashboardFlag(visited, "cache", f.cache),
		CachePath:      dashboardFlag(visited, "cache-path", f.cachePath),
		CacheReadOnly:  dashboardFlag(visited, "cache-readonly", f.cacheReadOnly),
	}
}

func dashboardFlag[T any](visited map[string]bool, name string, value *T) *T {
	if visited[name] {
		return value
	}
	return nil
}
