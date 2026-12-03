package analysis

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

const analysisCacheSchemaVersion = "v10"

type cacheEntryDescriptor struct {
	AdapterID   string
	RootPath    string
	KeyLabel    string
	KeyDigest   string
	InputDigest string
}

type cacheDigestInput struct {
	sortKey      string
	path         string
	allowMissing bool
	literal      string
}

type cacheInputDigestMemoKey struct {
	normalizedRoot  string
	cleanConfigPath string
	exclusions      string
}

func (c *analysisCache) prepareEntry(req Request, adapterID, normalizedRoot string, trueRepoPathOverride ...string) (cacheEntryDescriptor, error) {
	return c.prepareEntryWithIsolationRoots(req, adapterID, normalizedRoot, nil, trueRepoPathOverride...)
}

func (c *analysisCache) prepareEntryWithIsolationRoots(req Request, adapterID, normalizedRoot string, isolationRoots []string, trueRepoPathOverride ...string) (cacheEntryDescriptor, error) {
	return c.prepareEntryWithSchemaVersionAndIsolationRoots(req, adapterID, normalizedRoot, analysisCacheSchemaVersion, isolationRoots, trueRepoPathOverride...)
}

func (c *analysisCache) prepareEntryWithSchemaVersion(req Request, adapterID, normalizedRoot, schemaVersion string, trueRepoPathOverride ...string) (cacheEntryDescriptor, error) {
	return c.prepareEntryWithSchemaVersionAndIsolationRoots(req, adapterID, normalizedRoot, schemaVersion, nil, trueRepoPathOverride...)
}

func (c *analysisCache) prepareEntryWithSchemaVersionAndIsolationRoots(req Request, adapterID, normalizedRoot, schemaVersion string, isolationRoots []string, trueRepoPathOverride ...string) (cacheEntryDescriptor, error) {
	if c == nil || !c.options.Enabled || !c.cacheable {
		return cacheEntryDescriptor{}, nil
	}
	adapterID = strings.TrimSpace(adapterID)
	normalizedRoot = filepath.Clean(normalizedRoot)
	stableRoot := c.stableCacheRoot(normalizedRoot)
	baseKey := map[string]any{
		"schema":         schemaVersion,
		"adapter":        adapterID,
		"root":           stableRoot,
		"dependency":     req.Dependency,
		"language":       normalizeCacheLanguage(req.Language),
		"scopeMode":      normalizeScopeMode(req.ScopeMode),
		"isolationRoots": normalizeIsolationRootsForCache(normalizedRoot, isolationRoots),
		"topN":           req.TopN,
		"suggestOnly":    req.SuggestOnly,
		"runtimeProfile": req.RuntimeProfile,
		"configPath":     strings.TrimSpace(req.ConfigPath),
	}
	switch adapterID {
	case "jvm", kotlinAndroidLanguageName:
		baseKey["gradleDiscoveryPolicy"] = "strict-v1-file32MiB-total256MiB"
		baseKey["javaImportLocations"] = "logical-lines-v1"
	case "swift":
		baseKey["swiftUsagePolicy"] = "v2"
	}
	if adapterID == "dart" {
		baseKey["dartDirectiveLiterals"] = "v1"
	}
	if command := strings.TrimSpace(req.RuntimeTestCommand); command != "" {
		baseKey["runtimeTestCommand"] = command
		baseKey["runtimeTracePathExplicit"] = req.RuntimeTracePathExplicit
		if tracePath := cleanRuntimeTracePath(req.RuntimeTracePath); tracePath != "" {
			baseKey["runtimeTracePath"] = tracePath
		}
	}
	if req.MinUsagePercentForRecommendations != nil {
		baseKey["minUsagePercent"] = *req.MinUsagePercentForRecommendations
	}
	if req.RemovalCandidateWeights != nil {
		baseKey["weights"] = req.RemovalCandidateWeights
	}
	if req.LowConfidenceWarningPercent != nil {
		baseKey["lowConfidenceWarningPercent"] = *req.LowConfidenceWarningPercent
	}
	if featureSnapshot := req.Features.Snapshot(); len(featureSnapshot) > 0 {
		baseKey["features"] = featureSnapshot
	}
	if len(req.LicenseDenyList) > 0 {
		baseKey["licenseDeny"] = req.LicenseDenyList
	}
	if scopeIdentity := normalizedScopeCacheIdentity(req); scopeIdentity != nil {
		baseKey["pathScope"] = scopeIdentity
	}
	baseKey["includeRegistryProvenance"] = req.IncludeRegistryProvenance
	baseDigest, err := hashJSON(baseKey)
	if err != nil {
		return cacheEntryDescriptor{}, err
	}
	inputDigest, err := c.memoizedInputDigest(normalizedRoot, req.ConfigPath, c.cacheAnalysisExclusions(normalizedRoot, req, trueRepoPathOverride...))
	if err != nil {
		return cacheEntryDescriptor{}, err
	}
	return cacheEntryDescriptor{
		AdapterID: adapterID, RootPath: normalizedRoot, KeyLabel: adapterID + ":" + stableRoot,
		KeyDigest:   baseDigest,
		InputDigest: inputDigest,
	}, nil
}

type scopeCacheIdentity struct {
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

func normalizedScopeCacheIdentity(req Request) *scopeCacheIdentity {
	identity := &scopeCacheIdentity{
		Include: normalizePatterns(req.IncludePatterns),
		Exclude: normalizePatterns(req.ExcludePatterns),
	}
	if len(identity.Include) == 0 && len(identity.Exclude) == 0 {
		return nil
	}
	return identity
}

func (c *analysisCache) memoizedInputDigest(rootPath, configPath string, exclusions cacheAnalysisExclusions) (string, error) {
	if c.inputDigestMemo == nil {
		c.inputDigestMemo = make(map[cacheInputDigestMemoKey]string)
	}
	memoKey := cacheInputDigestMemoKey{
		normalizedRoot:  filepath.Clean(rootPath),
		cleanConfigPath: cleanConfigPath(configPath),
		exclusions:      strings.Join(exclusions.directories, "\x00") + "\n" + strings.Join(exclusions.files, "\x00"),
	}
	if digest, ok := c.inputDigestMemo[memoKey]; ok {
		return digest, nil
	}
	digest, err := c.computeInputDigestWithExclusions(memoKey.normalizedRoot, memoKey.cleanConfigPath, exclusions)
	if err != nil {
		return "", err
	}
	c.inputDigestMemo[memoKey] = digest
	return digest, nil
}

func (c *analysisCache) computeInputDigest(rootPath, configPath string) (string, error) {
	return c.computeInputDigestWithExclusions(rootPath, configPath, c.cacheAnalysisExclusions(rootPath, Request{}))
}

func (c *analysisCache) computeInputDigestWithExclusions(rootPath, configPath string, exclusions cacheAnalysisExclusions) (string, error) {
	rootPath = filepath.Clean(rootPath)
	files, err := c.collectRelevantFilesWithExclusions(rootPath, exclusions)
	if err != nil {
		return "", err
	}
	traversalEntries, err := collectPHPShortOpenTagTraversalEntries(rootPath, exclusions)
	if err != nil {
		return "", err
	}

	inputs := make([]cacheDigestInput, 0, len(files)+len(traversalEntries)+1)
	for _, file := range files {
		inputs = append(inputs, cacheDigestInput{
			sortKey: file.relativePath,
			path:    file.absolutePath,
		})
	}
	for _, entry := range traversalEntries {
		inputs = append(inputs, cacheDigestInput{
			sortKey: "php-short-open-tag-traversal\x00" + entry.relativePath,
			literal: entry.kind,
		})
	}

	cleanedConfigPath := cleanConfigPath(configPath)
	if cleanedConfigPath != "" {
		inputs = append(inputs, cacheDigestInput{
			sortKey:      "config\x00" + cleanedConfigPath,
			path:         cleanedConfigPath,
			allowMissing: true,
		})
	}

	sort.Slice(inputs, func(i, j int) bool {
		return inputs[i].sortKey < inputs[j].sortKey
	})
	hasher := sha256.New()
	for _, input := range inputs {
		if err := writeInputDigestRecord(hasher, input, c.observeInputRead); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func cleanConfigPath(configPath string) string {
	if strings.TrimSpace(configPath) == "" {
		return ""
	}
	return filepath.Clean(strings.TrimSpace(configPath))
}

func cleanRuntimeTracePath(tracePath string) string {
	if strings.TrimSpace(tracePath) == "" {
		return ""
	}
	return filepath.Clean(strings.TrimSpace(tracePath))
}

func normalizeCacheLanguage(languageID string) string {
	return strings.ToLower(strings.TrimSpace(languageID))
}

func writeInputDigestRecord(w io.Writer, input cacheDigestInput, observe ...func(string, int64)) error {
	if _, err := io.WriteString(w, input.sortKey); err != nil {
		return err
	}
	if _, err := io.WriteString(w, "\x00"); err != nil {
		return err
	}
	if input.literal != "" {
		if _, err := io.WriteString(w, input.literal); err != nil {
			return err
		}
	} else if input.allowMissing {
		if err := writeFileDigestOrMissing(w, input.path, observe...); err != nil {
			return err
		}
	} else if err := writeFileDigest(w, input.path, observe...); err != nil {
		return err
	}
	if _, err := io.WriteString(w, "\n"); err != nil {
		return err
	}
	return nil
}

func normalizeIsolationRootsForCache(rootPath string, roots []string) []string {
	if len(roots) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(roots))
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		relativePath, err := filepath.Rel(rootPath, root)
		if err != nil || relativePath == "." || relativePath == "" || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) || relativePath == ".." {
			continue
		}
		normalized = append(normalized, filepath.ToSlash(relativePath))
	}
	sort.Strings(normalized)
	normalized = slices.Compact(normalized)
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}
