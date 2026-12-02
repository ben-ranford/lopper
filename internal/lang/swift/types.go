package swift

import (
	"github.com/ben-ranford/lopper/internal/lang/shared"
	"github.com/ben-ranford/lopper/internal/report"
)

const (
	swiftAdapterID                        = "swift"
	swiftCarthagePreviewFlagName          = "swift-carthage"
	packageManifestName                   = "Package.swift"
	packageResolvedName                   = "Package.resolved"
	podManifestName                       = "Podfile"
	podLockName                           = "Podfile.lock"
	carthageManifestName                  = "Cartfile"
	carthageResolvedName                  = "Cartfile.resolved"
	swiftSourceExtension                  = ".swift"
	maxDetectFiles                        = 2048
	maxRootCarthageSourceTraversalEntries = 2048
	maxRootCarthageSourceDepth            = 32
	rootCarthageSourceReadBatchSize       = 128
	maxScanFiles                          = 4096
	maxScannableSwiftFile                 = 2 * 1024 * 1024
	maxCarthageManifestBytes              = 2 * 1024 * 1024
	maxManifestDeclarations               = 512
	maxSwiftPackageManifestBytes          = 2 * 1024 * 1024
	maxSwiftPackageResolvedBytes          = 8 * 1024 * 1024
	maxResolvedPins                       = 8192
	maxPodDeclarations                    = 512
	maxPodManifestBytes                   = 2 * 1024 * 1024
	maxPodLockBytes                       = 8 * 1024 * 1024
	maxPodLockEntries                     = 4096
	maxCarthageDeclarations               = 512
	maxWarningSamples                     = 5
	ambiguousDependencyKey                = "\x00"
	swiftPackageManager                   = "swiftpm"
	cocoaPodsManager                      = "cocoapods"
	carthageManager                       = "carthage"
)

const maxNestedCarthageSourceTraversalEntries = 2048

type importBinding = shared.ImportRecord

type fileScan struct {
	Path    string
	Imports []importBinding
	Usage   map[string]int
}

type dependencyMeta struct {
	Declared             bool
	Resolved             bool
	Version              string
	Revision             string
	Source               string
	DeclaredViaSwiftPM   bool
	ResolvedViaSwiftPM   bool
	DeclaredViaCocoaPods bool
	ResolvedViaCocoaPods bool
	DeclaredViaCarthage  bool
	ResolvedViaCarthage  bool
}

type dependencyCatalog struct {
	Dependencies       map[string]dependencyMeta
	AliasToDependency  map[string]string
	ModuleToDependency map[string]string
	LocalModules       map[string]struct{}
	CoverageGaps       []report.CoverageGap
	HasSwiftPM         bool
	HasCocoaPods       bool
	HasCarthage        bool
}

type scanResult struct {
	Files                []fileScan
	Warnings             []string
	KnownDependencies    map[string]struct{}
	ImportedDependencies map[string]struct{}
}

type unqualifiedUsageContext struct {
	scope      string
	candidates []string
}

type repoScanner struct {
	repoPath                 string
	catalog                  dependencyCatalog
	scan                     scanResult
	unresolvedImports        map[string]int
	declaredSymbolsByScope   map[string]map[string]struct{}
	unqualifiedUsageContexts []unqualifiedUsageContext
	foundSwift               bool
	skippedLargeFiles        int
	visited                  int
}

type swiftStringScanState struct {
	inString     bool
	multiline    bool
	rawHashCount int
	escaped      bool
	blockDepth   int
	lastCodeEnd  int // Position after the last code byte outside horizontal whitespace and comments.
}

type resolvedPin struct {
	Identity      string `json:"identity"`
	Package       string `json:"package"`
	Location      string `json:"location"`
	RepositoryURL string `json:"repositoryURL"`
	State         struct {
		Version  string `json:"version"`
		Revision string `json:"revision"`
		Branch   string `json:"branch"`
	} `json:"state"`
}

type podLockDocument struct {
	Pods            []any                     `yaml:"PODS"`
	Dependencies    []string                  `yaml:"DEPENDENCIES"`
	ExternalSources map[string]map[string]any `yaml:"EXTERNAL SOURCES"`
	CheckoutOptions map[string]map[string]any `yaml:"CHECKOUT OPTIONS"`
}

type podLockEntry struct {
	Name    string
	Version string
	Source  string
}

type carthageDependency struct {
	Kind       string
	Source     string
	Reference  string
	Dependency string
}

// CarthageResolvedIdentity is the package identity and semantic version pinned
// by a Cartfile.resolved entry.
type CarthageResolvedIdentity struct {
	Name    string
	Version string
}
