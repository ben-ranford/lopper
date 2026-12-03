package analysis

import (
	"github.com/ben-ranford/lopper/internal/featureflags"
	"github.com/ben-ranford/lopper/internal/report"
)

const (
	ScopeModeRepo            = "repo"
	ScopeModePackage         = "package"
	ScopeModeChangedPackages = "changed-packages"
)

type CacheOptions struct {
	Enabled      bool
	Path         string
	ResolvedPath string
	ReadOnly     bool
	// RepositoryWriteRoot is an absolute checkout boundary for a ResolvedPath
	// shared by nested analysis roots. It does not enable trusted cache reads.
	RepositoryWriteRoot string
}

type Request struct {
	RepoPath                          string
	ChangedFiles                      []string
	ChangedFilesExplicit              bool
	Dependency                        string
	TopN                              int
	ScopeMode                         string
	SuggestOnly                       bool
	Language                          string
	ConfigPath                        string
	RuntimeProfile                    string
	RuntimeTracePath                  string
	RuntimeTracePathExplicit          bool
	PythonRuntimeTraceCaptured        bool
	RuntimeTestCommand                string
	IncludePatterns                   []string
	ExcludePatterns                   []string
	Features                          featureflags.Set
	LowConfidenceWarningPercent       *int
	MinUsagePercentForRecommendations *int
	RemovalCandidateWeights           *report.RemovalCandidateWeights
	LicenseDenyList                   []string
	IncludeRegistryProvenance         bool
	VulnerabilityExceptions           []report.VulnerabilityException
	RequireCompleteCoverage           bool
	// DeferCoverageGapEnforcement skips the RequireCompleteCoverage check
	// against CoverageGaps specifically (other completeness signals are
	// unaffected), for a caller -- PR review -- that collects gaps into its
	// own base/head comparison instead of failing on first sight of one.
	DeferCoverageGapEnforcement bool
	Cache                       *CacheOptions
}
