package dashboard

import "cmp"

// AnalysisOptions keeps the presence of each option so later layers can clear
// an inherited path or list, or choose false for a boolean.
type AnalysisOptions struct {
	ScopeMode      *string   `yaml:"scope_mode"`
	Include        *[]string `yaml:"include"`
	Exclude        *[]string `yaml:"exclude"`
	RuntimeProfile *string   `yaml:"runtime_profile"`
	RuntimeTrace   *string   `yaml:"runtime_trace"`
	Cache          *bool     `yaml:"cache"`
	CachePath      *string   `yaml:"cache_path"`
	CacheReadOnly  *bool     `yaml:"cache_readonly"`
}

func (ao *AnalysisOptions) WithOverrides(override AnalysisOptions) AnalysisOptions {
	return AnalysisOptions{
		ScopeMode:      cmp.Or(override.ScopeMode, ao.ScopeMode),
		Include:        cmp.Or(override.Include, ao.Include),
		Exclude:        cmp.Or(override.Exclude, ao.Exclude),
		RuntimeProfile: cmp.Or(override.RuntimeProfile, ao.RuntimeProfile),
		RuntimeTrace:   cmp.Or(override.RuntimeTrace, ao.RuntimeTrace),
		Cache:          cmp.Or(override.Cache, ao.Cache),
		CachePath:      cmp.Or(override.CachePath, ao.CachePath),
		CacheReadOnly:  cmp.Or(override.CacheReadOnly, ao.CacheReadOnly),
	}
}
