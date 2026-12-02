package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/advisory"
	"github.com/ben-ranford/lopper/internal/analysis"
	"github.com/ben-ranford/lopper/internal/featureflags"
	"github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/safeio"
	"github.com/ben-ranford/lopper/internal/thresholds"
	"github.com/ben-ranford/lopper/internal/version"
)

type failWriteCloser struct{}

func (*failWriteCloser) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

type unsupportedResult struct {
	Bad chan int `json:"bad"`
}

func TestServeErrorBranches(t *testing.T) {
	server := NewServer(Options{})
	if err := Serve(context.Background(), nil, &bytes.Buffer{}, Options{}); err == nil || !strings.Contains(err.Error(), "input") {
		t.Fatalf("expected nil input error, got %v", err)
	}
	if err := server.Serve(context.Background(), strings.NewReader(""), nil); err == nil || !strings.Contains(err.Error(), "output") {
		t.Fatalf("expected nil output error, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := server.Serve(ctx, strings.NewReader(""), &bytes.Buffer{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled context, got %v", err)
	}

	var parseOutput bytes.Buffer
	if err := server.Serve(context.Background(), strings.NewReader("bad header\r\n\r\n{}"), &parseOutput); err != nil {
		t.Fatalf("serve parse response: %v", err)
	}
	parseFrame, err := readFrame(bufio.NewReader(&parseOutput))
	if err != nil {
		t.Fatalf("read parse error frame: %v", err)
	}
	var parseResponse rpcResponse
	if err := json.Unmarshal(parseFrame, &parseResponse); err != nil {
		t.Fatalf("unmarshal parse response: %v", err)
	}
	if parseResponse.Error == nil || parseResponse.Error.Code != codeParseError {
		t.Fatalf("expected parse error response, got %#v", parseResponse)
	}

	var input bytes.Buffer
	writeTestFrame(t, &input, mustJSON(t, rpcRequest{JSONRPC: jsonrpcVersion, ID: json.RawMessage(`1`), Method: methodInitialize}))
	if err := server.Serve(context.Background(), &input, &failWriteCloser{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("expected write failure, got %v", err)
	}

	var notificationInput bytes.Buffer
	writeTestFrame(t, &notificationInput, mustJSON(t, rpcRequest{JSONRPC: jsonrpcVersion, Method: methodCancelled}))
	var notificationOutput bytes.Buffer
	if err := server.Serve(context.Background(), &notificationInput, &notificationOutput); err != nil {
		t.Fatalf("serve notification: %v", err)
	}
	if notificationOutput.Len() != 0 {
		t.Fatalf("expected notification to produce no response, got %q", notificationOutput.String())
	}
}

func TestFramingErrorBranches(t *testing.T) {
	if _, err := readFrame(bufio.NewReader(strings.NewReader("Content-Length: 1"))); err == nil {
		t.Fatalf("expected partial header EOF error")
	}
	if _, err := readFrame(bufio.NewReader(strings.NewReader("Content-Length: nope\r\n\r\n"))); err == nil || !strings.Contains(err.Error(), "invalid Content-Length") {
		t.Fatalf("expected invalid content length, got %v", err)
	}
	if _, err := readFrame(bufio.NewReader(strings.NewReader("Other: 1\r\n\r\n"))); err == nil || !strings.Contains(err.Error(), "missing Content-Length") {
		t.Fatalf("expected missing content length, got %v", err)
	}
	tooLarge := "Content-Length: 16777217\r\n\r\n"
	if _, err := readFrame(bufio.NewReader(strings.NewReader(tooLarge))); err == nil || !strings.Contains(err.Error(), "frame exceeds") {
		t.Fatalf("expected frame size error, got %v", err)
	}
	if _, err := readFrame(bufio.NewReader(strings.NewReader("Content-Length: 5\r\n\r\nabc"))); err == nil {
		t.Fatalf("expected short body error")
	}
	if err := frameReadError(io.ErrUnexpectedEOF, true); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected non-empty partial header error to pass through, got %v", err)
	}
	if err := writeFrame(&failWriteCloser{}, []byte("{}")); err == nil {
		t.Fatalf("expected writeFrame header write error")
	}
}

func TestHandlePayloadBranches(t *testing.T) {
	server := NewServer(Options{Analyzer: &fakeAnalyser{report: sampleReport(t.TempDir())}})

	parse := server.handlePayload(context.Background(), []byte("{"))
	if parse.Error == nil || parse.Error.Code != codeParseError {
		t.Fatalf("expected parse error, got %#v", parse)
	}
	invalid := server.handlePayload(context.Background(), mustJSON(t, map[string]any{"jsonrpc": jsonrpcVersion}))
	if invalid.Error == nil || invalid.Error.Code != codeInvalidRequest {
		t.Fatalf("expected invalid request, got %#v", invalid)
	}
	if response := server.handlePayload(context.Background(), mustJSON(t, rpcRequest{JSONRPC: jsonrpcVersion, Method: methodInitialized})); response != nil {
		t.Fatalf("expected initialized notification to be ignored, got %#v", response)
	}
	if response := server.handlePayload(context.Background(), mustJSON(t, rpcRequest{JSONRPC: jsonrpcVersion, Method: "notifications/unknown"})); response != nil {
		t.Fatalf("expected unknown notification to be ignored, got %#v", response)
	}

	call := server.handlePayload(context.Background(), mustJSON(t, rpcRequest{
		JSONRPC: jsonrpcVersion,
		ID:      json.RawMessage(`2`),
		Method:  methodToolsCall,
		Params:  mustJSON(t, toolCallParams{Name: toolListLanguages}),
	}))
	if call.Error != nil {
		t.Fatalf("expected tools/call success, got %#v", call.Error)
	}

	badCall := server.handlePayload(context.Background(), mustJSON(t, rpcRequest{
		JSONRPC: jsonrpcVersion,
		ID:      json.RawMessage(`3`),
		Method:  methodToolsCall,
		Params:  json.RawMessage(`{"name":""}`),
	}))
	if badCall.Error == nil || badCall.Error.Code != codeInvalidParams {
		t.Fatalf("expected invalid params error, got %#v", badCall)
	}
}

func TestWriteResponseBranches(t *testing.T) {
	server := NewServer(Options{})
	if err := server.writeResponse(&bytes.Buffer{}, newResultResponse(nil, unsupportedResult{Bad: make(chan int)})); err != nil {
		t.Fatalf("expected fallback error response to marshal, got %v", err)
	}
	if err := server.writeResponse(&bytes.Buffer{}, &rpcResponse{JSONRPC: jsonrpcVersion, ID: json.RawMessage(`{`), Result: unsupportedResult{Bad: make(chan int)}}); err == nil {
		t.Fatalf("expected fallback marshal failure")
	}

	id := responseID(nil)
	if string(id) != "null" {
		t.Fatalf("expected null response id, got %s", id)
	}

	custom := NewServer(Options{ServerName: "custom", ServerVersion: "1.2.3"})
	if custom.serverName != "custom" || custom.serverVersion != "1.2.3" {
		t.Fatalf("expected custom server metadata, got %q %q", custom.serverName, custom.serverVersion)
	}

	withCurrentVersion(t, version.Info{})
	fallback := NewServer(Options{})
	if fallback.serverVersion != defaultServerVersion {
		t.Fatalf("expected fallback version, got %q", fallback.serverVersion)
	}
}

func TestCallToolValidationBranches(t *testing.T) {
	server := NewServer(Options{})
	if _, rpcErr := server.callTool(context.Background(), json.RawMessage(`{"name":1}`)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("expected invalid params rpc error, got %#v", rpcErr)
	}
	if _, rpcErr := server.callTool(context.Background(), json.RawMessage(`{"name":""}`)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("expected missing tool name rpc error, got %#v", rpcErr)
	}
	if _, rpcErr := server.callTool(context.Background(), json.RawMessage(`{"name":"missing"}`)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("expected unknown tool rpc error, got %#v", rpcErr)
	}
}

func TestRunAnalysisToolErrorBranches(t *testing.T) {
	repo := t.TempDir()
	server := NewServer(Options{Analyzer: &fakeAnalyser{report: sampleReport(repo)}})
	if result := server.runAnalysisTool(context.Background(), json.RawMessage(`{"repoPath":1}`), analysisToolKindTop); !result.IsError {
		t.Fatalf("expected decode error")
	}
	if result := server.runAnalysisTool(context.Background(), mustJSON(t, analysisToolArguments{RepoPath: repo, TimeoutMillis: -1}), analysisToolKindTop); !result.IsError {
		t.Fatalf("expected timeout validation error")
	}
	errServer := NewServer(Options{Analyzer: &fakeAnalyser{err: errors.New("analyse failed")}})
	if result := errServer.runAnalysisTool(context.Background(), mustJSON(t, analysisToolArguments{RepoPath: repo}), analysisToolKindTop); !result.IsError {
		t.Fatalf("expected analyser error")
	}

	badBaseline := server.runAnalysisTool(context.Background(), mustJSON(t, analysisToolArguments{RepoPath: repo, BaselinePath: filepath.Join(repo, "missing.json")}), analysisToolKindCompare)
	if !badBaseline.IsError {
		t.Fatalf("expected missing baseline error")
	}

	nilAnalyzer := NewServer(Options{})
	if result := nilAnalyzer.runAnalysisTool(context.Background(), mustJSON(t, analysisToolArguments{RepoPath: repo, Language: "unknown"}), analysisToolKindTop); !result.IsError {
		t.Fatalf("expected default analyser error for unknown language")
	}
}

func TestRunAnalysisRejectsMalformedPolicyAdvisorySource(t *testing.T) {
	repo := t.TempDir()
	source := filepath.Join(repo, "advisories.yml")
	if err := os.WriteFile(source, []byte("advisories: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	server := NewServer(Options{Analyzer: &fakeAnalyser{report: sampleReport(repo)}})
	args := mustJSON(t, analysisToolArguments{RepoPath: repo, AdvisorySourcePath: source, EnableFeatures: []string{report.ReachabilityVulnerabilityPrioritizationPreviewFeature}})
	result := server.runAnalysisTool(context.Background(), args, analysisToolKindTop)
	if !result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, "parse advisory source") {
		t.Fatalf("expected an advisory load error before publishing effective policy: %+v", result)
	}
}

func TestRunAnalysisToolAppliesLocalAdvisories(t *testing.T) {
	repo := t.TempDir()
	advisoryPath := filepath.Join(repo, "advisories.yml")
	if err := os.WriteFile(advisoryPath, []byte("advisories:\n  - id: GHSA-mcp\n    package: lodash\n    ecosystem: npm\n    severity: high\n"), 0o600); err != nil {
		t.Fatalf("write advisory source: %v", err)
	}
	reportData := sampleReport(repo)
	reportData.Dependencies[0].UsedImports = []report.ImportUse{{Name: "default", Module: "lodash", Locations: []report.Location{{File: "app.ts", Line: 1}}}}
	reportData.Summary = &report.Summary{DependencyCount: 99}
	reportData.LanguageBreakdown = []report.LanguageSummary{{Language: "preserved", DependencyCount: 77}}
	server := NewServer(Options{Analyzer: &fakeAnalyser{report: reportData}})

	args := mustJSON(t, analysisToolArguments{
		RepoPath:                       repo,
		AdvisorySourcePath:             advisoryPath,
		RuntimeTracePath:               "trace.ndjson",
		Include:                        []string{"src/**/*.ts"},
		Exclude:                        []string{"src/**/*.test.ts"},
		ReachableVulnerabilityPriority: stringPtr(report.VulnerabilityPriorityHigh),
		EnableFeatures:                 []string{report.ReachabilityVulnerabilityPrioritizationPreviewFeature},
	})
	result := server.runAnalysisTool(context.Background(), args, analysisToolKindTop)
	if result.IsError {
		t.Fatalf("expected advisory analysis success, got %#v", result)
	}
	payload, ok := result.StructuredContent.(analysisPayload)
	if !ok {
		t.Fatalf("expected analysis payload, got %#v", result.StructuredContent)
	}
	if len(payload.Report.Dependencies) != 1 || len(payload.Report.Dependencies[0].Vulnerabilities) != 1 {
		t.Fatalf("expected annotated vulnerability finding, got %#v", payload.Report.Dependencies)
	}
	if payload.Report.Summary == nil || payload.Report.Summary.DependencyCount != 1 || payload.Report.Summary.Vulnerabilities == nil || payload.Report.Summary.Vulnerabilities.ReachableFindings != 1 {
		t.Fatalf("expected advisory finalization to refresh summary, got %#v", payload.Report.Summary)
	}
	if len(payload.Report.LanguageBreakdown) != 1 || payload.Report.LanguageBreakdown[0].Language != "js-ts" {
		t.Fatalf("expected advisory finalization to refresh language breakdown, got %#v", payload.Report.LanguageBreakdown)
	}
	if payload.Report.EffectivePolicy == nil || payload.Report.EffectivePolicy.Vulnerabilities.AdvisorySourcePath != advisoryPath {
		t.Fatalf("expected advisory policy metadata, got %#v", payload.Report.EffectivePolicy)
	}
}

func TestRunAnalysisToolRequiresVulnerabilityPreviewFeature(t *testing.T) {
	withCurrentVersion(t, version.Info{BuildChannel: "dev"})

	repo := t.TempDir()
	server := NewServer(Options{Analyzer: &fakeAnalyser{report: sampleReport(repo)}})

	args := mustJSON(t, analysisToolArguments{
		RepoPath:                       repo,
		AdvisorySourcePath:             "advisories.yml",
		ReachableVulnerabilityPriority: stringPtr(report.VulnerabilityPriorityHigh),
	})
	result := server.runAnalysisTool(context.Background(), args, analysisToolKindTop)
	if !result.IsError || !strings.Contains(result.Content[0].Text, report.ReachabilityVulnerabilityPrioritizationPreviewFeature) {
		t.Fatalf("expected vulnerability preview feature error, got %#v", result)
	}
}

func TestResolveAnalysisRequestValidationBranches(t *testing.T) {
	repo := t.TempDir()
	server := NewServer(Options{})
	cases := []struct {
		name string
		args analysisToolArguments
		kind analysisToolKind
		want string
	}{
		{"missing dependency", analysisToolArguments{RepoPath: repo}, analysisToolKindDependency, "dependency is required"},
		{"top rejects dependency", analysisToolArguments{RepoPath: repo, Dependency: "dep"}, analysisToolKindTop, "dependency is not supported"},
		{"compare requires baseline", analysisToolArguments{RepoPath: repo}, analysisToolKindCompare, "baselinePath or baselineStorePath"},
		{"invalid topN", analysisToolArguments{RepoPath: repo, TopN: intPtr(0)}, analysisToolKindTop, "topN"},
		{"invalid scope", analysisToolArguments{RepoPath: repo, ScopeMode: "bad"}, analysisToolKindTop, "scopeMode"},
		{"unknown kind", analysisToolArguments{RepoPath: repo}, analysisToolKind("bad"), "unknown analysis tool kind"},
		{"baseline conflict", analysisToolArguments{RepoPath: repo, BaselinePath: "a.json", BaselineStorePath: "store", BaselineKey: "key"}, analysisToolKindCompare, "baselinePath and baselineStorePath"},
		{"store missing key", analysisToolArguments{RepoPath: repo, BaselineStorePath: "store"}, analysisToolKindCompare, "baselineKey"},
		{"feature error", analysisToolArguments{RepoPath: repo, EnableFeatures: []string{"missing"}}, analysisToolKindTop, "unknown feature"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := server.resolveAnalysisRequest(context.Background(), tc.args, tc.kind)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q error, got %v", tc.want, err)
			}
		})
	}

	configPath := filepath.Join(repo, ".lopper.yml")
	if err := os.WriteFile(configPath, []byte("thresholds:\n  low_confidence_warning_percent: 101\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := server.resolveAnalysisRequest(context.Background(), analysisToolArguments{RepoPath: repo}, analysisToolKindTop); err == nil || !strings.Contains(err.Error(), "low_confidence") {
		t.Fatalf("expected config validation error, got %v", err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	cleanRepo := t.TempDir()
	_, err := server.resolveAnalysisRequest(cancelled, analysisToolArguments{RepoPath: cleanRepo}, analysisToolKindTop)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled, got %v", err)
	}
}

func TestListLanguagesBranches(t *testing.T) {
	repo := t.TempDir()
	configPath := filepath.Join(repo, "lopper.json")
	if err := os.WriteFile(configPath, []byte(`{"thresholds":{"low_confidence_warning_percent":35}}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	server := NewServer(Options{})
	if result := server.runListLanguagesTool(context.Background(), json.RawMessage(`{"repoPath":1}`)); !result.IsError {
		t.Fatalf("expected decode error")
	}
	if result := server.runListLanguagesTool(context.Background(), mustJSON(t, listLanguagesArguments{ConfigPath: configPath})); !result.IsError {
		t.Fatalf("expected repoPath required with config")
	}
	if result := server.runListLanguagesTool(context.Background(), mustJSON(t, listLanguagesArguments{RepoPath: repo, ConfigPath: configPath})); result.IsError {
		t.Fatalf("expected config metadata success, got %#v", result)
	}
	if result := server.runListLanguagesTool(context.Background(), mustJSON(t, listLanguagesArguments{RepoPath: repo, ConfigPath: "missing.yml"})); !result.IsError {
		t.Fatalf("expected missing config error")
	}
	if result := server.runListLanguagesTool(context.Background(), mustJSON(t, listLanguagesArguments{TimeoutMillis: -1})); !result.IsError {
		t.Fatalf("expected timeout validation error")
	}
	if result := server.runListLanguagesTool(context.Background(), mustJSON(t, listLanguagesArguments{EnableFeatures: []string{"missing"}})); !result.IsError {
		t.Fatalf("expected feature resolution error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := server.runListLanguagesTool(ctx, mustJSON(t, listLanguagesArguments{})); !result.IsError {
		t.Fatalf("expected context error")
	}
}

func TestLanguageMetadataBranches(t *testing.T) {
	service := analysis.NewService()
	serviceServer := NewServer(Options{Analyzer: service})
	if len(serviceServer.languageMetadata()) == 0 {
		t.Fatalf("expected metadata from analyser service registry")
	}
	defaultServer := NewServer(Options{})
	if len(defaultServer.languageMetadata()) == 0 {
		t.Fatalf("expected metadata from default registry")
	}
}

func TestResolveFeaturesBranches(t *testing.T) {
	registry, err := featureflags.NewRegistry([]featureflags.Flag{{
		Code:      "LOP-FEAT-0001",
		Name:      "preview-one",
		Lifecycle: featureflags.LifecyclePreview,
	}})
	if err != nil {
		t.Fatalf("new registry: %v", err)
	}
	server := NewServer(Options{FeatureRegistry: registry})
	if _, err := server.resolveFeatures(emptyFeatureConfig(), []string{"preview-one"}, []string{"preview-one"}); err == nil {
		t.Fatalf("expected conflicting feature override error")
	}
	resolved, err := server.resolveFeatures(emptyFeatureConfig(), []string{"preview-one"}, nil)
	if err != nil {
		t.Fatalf("resolve feature: %v", err)
	}
	if !resolved.Enabled("preview-one") {
		t.Fatalf("expected preview feature enabled")
	}

	withCurrentVersion(t, version.Info{Version: "1.2.3", BuildChannel: "release"})
	if _, err := server.resolveFeatures(emptyFeatureConfig(), nil, nil); err != nil {
		t.Fatalf("expected release-channel feature resolution, got %v", err)
	}
	withCurrentVersion(t, version.Info{BuildChannel: "bad"})
	if _, err := server.resolveFeatures(emptyFeatureConfig(), nil, nil); err == nil {
		t.Fatalf("expected invalid build channel error")
	}
}

func TestDefaultServerFeatureBranches(t *testing.T) {
	t.Run("invalid channel returns empty defaults", func(t *testing.T) {
		withCurrentVersion(t, version.Info{BuildChannel: "bad"})
		features := resolveDefaultServerFeatures(featureflags.DefaultRegistry())
		if features.Snapshot() != nil {
			t.Fatalf("expected empty feature set for invalid channel, got %#v", features.Snapshot())
		}
	})

	t.Run("release channel resolves defaults", func(t *testing.T) {
		withCurrentVersion(t, version.Info{Version: "v1.6.0", BuildChannel: "release"})
		features := resolveDefaultServerFeatures(featureflags.DefaultRegistry())
		if features.Snapshot() == nil {
			t.Fatalf("expected release feature defaults")
		}
	})

	t.Run("nil registry fallback", func(t *testing.T) {
		withCurrentVersion(t, version.Info{BuildChannel: "dev"})
		server := &Server{}
		features, err := server.resolveFeatures(emptyFeatureConfig(), nil, nil)
		if err != nil {
			t.Fatalf("resolve fallback features: %v", err)
		}
		if features.Snapshot() == nil {
			t.Fatalf("expected fallback default registry features")
		}
	})
}

func TestThresholdAndPolicyHelpers(t *testing.T) {
	repo := t.TempDir()
	assertResolveThresholdsErrors(t, repo)
	assertResolvedThresholdPolicyValues(t, repo)
	assertAdvisorySourceResolution(t, repo)
}

func TestResolveAnalysisRequestAdvisoryTrustBoundaries(t *testing.T) {
	server := NewServer(Options{})
	for _, tc := range advisoryTrustBoundaryCases() {
		t.Run(tc.name, func(t *testing.T) {
			repo, args, assertResolved := tc.prepare(t)
			assertAdvisoryTrustBoundary(t, server, repo, args, assertResolved)
		})
	}
}

func TestBaselineHelpers(t *testing.T) {
	repo := t.TempDir()
	assertResolveBaselineComparisonError(t, repo, analysisToolArguments{BaselinePath: "a", BaselineStorePath: "b", BaselineKey: "k"}, "baseline conflict")
	assertResolveBaselineComparisonError(t, repo, analysisToolArguments{BaselineStorePath: "store"}, "missing baseline key")
	assertDirectBaselineResolution(t, repo)
	assertBaselineStoreResolution(t, repo)

	baselinePath := filepath.Join(repo, "baseline.json")
	writeJSONFile(t, baselinePath, report.Report{SchemaVersion: report.SchemaVersion, Dependencies: []report.DependencyReport{{Name: "dep", UsedExportsCount: 1, TotalExportsCount: 2, UsedPercent: 50}}})
	currentReport := report.Report{Dependencies: []report.DependencyReport{{Name: "dep", UsedExportsCount: 2, TotalExportsCount: 2, UsedPercent: 100}}}
	updated, err := applyBaseline(currentReport, baselinePath, "", "current")
	if err != nil {
		t.Fatalf("apply baseline: %v", err)
	}
	if updated.BaselineComparison == nil {
		t.Fatalf("expected baseline comparison")
	}
	if _, err := applyBaseline(currentReport, filepath.Join(repo, "missing.json"), "", "current"); err == nil {
		t.Fatalf("expected missing baseline error")
	}
}

func assertResolveBaselineComparisonError(t *testing.T, repo string, args analysisToolArguments, message string) {
	t.Helper()
	if _, _, _, err := resolveBaselineComparison(repo, args); err == nil {
		t.Fatalf("expected %s", message)
	}
}

func assertDirectBaselineResolution(t *testing.T, repo string) {
	t.Helper()
	path, key, current, err := resolveBaselineComparison(repo, analysisToolArguments{BaselinePath: "baseline.json", BaselineKey: "ignored"})
	if err != nil {
		t.Fatalf("resolve direct baseline: %v", err)
	}
	if path != "baseline.json" || key != "ignored" || current == "" {
		t.Fatalf("unexpected direct baseline resolution: path=%q key=%q current=%q", path, key, current)
	}
}

func assertBaselineStoreResolution(t *testing.T, repo string) {
	t.Helper()
	path, key, current, err := resolveBaselineComparison(repo, analysisToolArguments{BaselineStorePath: "store", BaselineKey: "release/1"})
	if err != nil {
		t.Fatalf("resolve baseline store: %v", err)
	}
	if !strings.Contains(path, "release_1") || key != "release/1" || current == "" {
		t.Fatalf("unexpected baseline resolution: path=%q key=%q current=%q", path, key, current)
	}
}

func TestSmallHelperBranches(t *testing.T) {
	repo := t.TempDir()
	assertContextForTimeoutRejectsInvalid(t)
	assertValidateRepoPathBranches(t, repo)
	assertParseScopeModeBranches(t)
	assertCacheEnabledDefaults(t)
	assertMergeStringOptionsBranches(t)
	decorateReport(nil, defaultThresholdValues(), nil, nil, "")
}

func assertContextForTimeoutRejectsInvalid(t *testing.T) {
	t.Helper()
	if _, _, err := contextForTimeout(context.Background(), maxTimeoutMillis+1); err == nil {
		t.Fatalf("expected invalid timeout")
	}
}

func assertValidateRepoPathBranches(t *testing.T, repo string) {
	t.Helper()
	if got, err := validateRepoPath(repo); err != nil || got == "" {
		t.Fatalf("expected valid repo path, got path=%q err=%v", got, err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	for _, path := range []string{"", "https://example.com/repo", "\x00", filepath.Join(t.TempDir(), "missing"), file} {
		if _, err := validateRepoPath(path); err == nil {
			t.Fatalf("expected validateRepoPath(%q) error", path)
		}
	}
}

func assertParseScopeModeBranches(t *testing.T) {
	t.Helper()
	for _, mode := range []string{"", analysis.ScopeModePackage, analysis.ScopeModeRepo, analysis.ScopeModeChangedPackages} {
		if _, err := parseScopeMode(mode); err != nil {
			t.Fatalf("parse scope %q: %v", mode, err)
		}
	}
	if _, err := parseScopeMode("bad"); err == nil {
		t.Fatalf("expected bad scope error")
	}
}

func assertCacheEnabledDefaults(t *testing.T) {
	t.Helper()
	if !cacheEnabled(nil) || cacheEnabled(boolPtr(false)) {
		t.Fatalf("unexpected cache enabled defaults")
	}
}

func assertMergeStringOptionsBranches(t *testing.T) {
	t.Helper()
	if got := mergeStringOptions([]string{"config"}, nil); !slicesEqual(got, []string{"config"}) {
		t.Fatalf("expected config patterns, got %#v", got)
	}
	if got := mergeStringOptions([]string{"config"}, []string{"arg"}); !slicesEqual(got, []string{"arg"}) {
		t.Fatalf("expected arg patterns, got %#v", got)
	}
	if got := mergeStringOptions(nil, nil); len(got) != 0 {
		t.Fatalf("expected nil patterns, got %#v", got)
	}
}

func TestDecodeStrictBranches(t *testing.T) {
	var target analysisToolArguments
	if err := decodeStrict(nil, &target); err != nil {
		t.Fatalf("expected empty args decode success, got %v", err)
	}
	if err := decodeStrict(json.RawMessage(` null `), &target); err != nil {
		t.Fatalf("expected null args decode success, got %v", err)
	}
	if err := decodeStrict(json.RawMessage(`{} {}`), &target); err == nil {
		t.Fatalf("expected trailing JSON error")
	}
}

func TestSummarizeReportBranches(t *testing.T) {
	if got := summarizeReport(analysisToolKindTop, report.Report{}); !strings.Contains(got, "no dependencies") {
		t.Fatalf("unexpected empty summary: %q", got)
	}
	noTotals := report.Report{Summary: &report.Summary{DependencyCount: 2, UsedPercent: 25}}
	if got := summarizeReport(analysisToolKindTop, noTotals); !strings.Contains(got, "used exports") {
		t.Fatalf("unexpected no-total summary: %q", got)
	}
	withBaseline := sampleReport(".")
	withBaseline.BaselineComparison = &report.BaselineComparison{SummaryDelta: report.SummaryDelta{WastePercentDelta: 2.5}}
	if got := summarizeReport(analysisToolKindCompare, withBaseline); !strings.Contains(got, "Waste delta") {
		t.Fatalf("unexpected baseline summary: %q", got)
	}
	withRuntimeChanges := sampleReport(".")
	withRuntimeChanges.BaselineComparison = &report.BaselineComparison{
		SummaryDelta:        report.SummaryDelta{WastePercentDelta: 1.0},
		RuntimeRegressions:  []report.DependencyDelta{{Name: "dep-a"}},
		RuntimeImprovements: []report.DependencyDelta{{Name: "dep-b"}},
	}
	if got := summarizeReport(analysisToolKindCompare, withRuntimeChanges); !strings.Contains(got, "Runtime regressions: 1. Runtime improvements: 1.") {
		t.Fatalf("unexpected runtime delta summary: %q", got)
	}
}

func TestReadFrameEOF(t *testing.T) {
	if _, err := readFrame(bufio.NewReader(strings.NewReader(""))); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func emptyFeatureConfig() thresholds.FeatureConfig {
	return thresholds.FeatureConfig{}
}

func defaultThresholdValues() thresholds.Values {
	return thresholds.Defaults()
}

func intPtr(value int) *int {
	return &value
}

func floatPtr(value float64) *float64 {
	return &value
}

func stringPtr(value string) *string {
	return &value
}

func boolPtr(value bool) *bool {
	return &value
}

func assertResolveThresholdsErrors(t *testing.T, repo string) {
	t.Helper()
	bad := analysisToolArguments{LowConfidenceWarningPercent: intPtr(101)}
	if _, _, _, _, err := resolveThresholds(repo, bad); err == nil {
		t.Fatalf("expected threshold override validation error")
	}
	if _, _, _, _, err := resolveThresholds(repo, analysisToolArguments{ConfigPath: "missing.yml"}); err == nil {
		t.Fatalf("expected missing config error")
	}
}

func assertResolvedThresholdPolicyValues(t *testing.T, repo string) {
	t.Helper()
	args := analysisToolArguments{
		LowConfidenceWarningPercent:       intPtr(35),
		MinUsagePercentForRecommendations: intPtr(45),
		MaxUncertainImportCount:           intPtr(3),
		ScoreWeightUsage:                  floatPtr(0.5),
		ScoreWeightImpact:                 floatPtr(0.3),
		ScoreWeightConfidence:             floatPtr(0.2),
		LicenseDeny:                       []string{"MIT"},
		LicenseFailOnDeny:                 boolPtr(true),
		LicenseProvenanceRegistry:         boolPtr(true),
		ReachableVulnerabilityPriority:    stringPtr(report.VulnerabilityPriorityHigh),
		AdvisorySourcePath:                "advisories.yml",
	}
	_, values, sources, trace, err := resolveThresholds(repo, args)
	if err != nil {
		t.Fatalf("resolve thresholds: %v", err)
	}
	if sources[0] != "mcp" || policyTraceSource(trace, "license.fail_on_deny") != "mcp" || policyTraceSource(trace, "advisories.source") != "mcp" {
		t.Fatalf("expected mcp policy metadata, sources=%#v trace=%#v", sources, trace)
	}
	if !values.LicenseFailOnDeny || !values.LicenseIncludeRegistryProvenance || values.ReachableVulnerabilityPriority != report.VulnerabilityPriorityHigh {
		t.Fatalf("expected license policy values, got %#v", values)
	}
}

func assertAdvisorySourceResolution(t *testing.T, repo string) {
	t.Helper()
	if gotPath, gotRoot := resolveAdvisorySource(thresholds.LoadResult{AdvisorySourcePath: "config.yml", AdvisorySourceTrustRoot: repo}, analysisToolArguments{}); gotPath != "config.yml" || gotRoot != repo {
		t.Fatalf("expected config advisory source and trust root, got path=%q root=%q", gotPath, gotRoot)
	}
	if gotPath, gotRoot := resolveAdvisorySource(thresholds.LoadResult{AdvisorySourcePath: "config.yml", AdvisorySourceTrustRoot: repo}, analysisToolArguments{AdvisorySourcePath: "cli.yml"}); gotPath != "cli.yml" || gotRoot != "" {
		t.Fatalf("expected argument advisory source to clear trust root, got path=%q root=%q", gotPath, gotRoot)
	}
}

func writeAdvisoryFixture(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("advisories:\n  - id: GHSA-outside\n    package: lib\n    ecosystem: npm\n    severity: high\n"), 0o600); err != nil {
		t.Fatalf("write advisories: %v", err)
	}
	return path
}

func writeConfigAdvisorySource(t *testing.T, repo, source string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, ".lopper.yml"), []byte("advisories:\n  source: "+source+"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

type advisoryTrustBoundaryCase struct {
	name    string
	prepare func(t *testing.T) (string, analysisToolArguments, func(*testing.T, resolvedToolRequest))
}

func advisoryTrustBoundaryCases() []advisoryTrustBoundaryCase {
	return []advisoryTrustBoundaryCase{
		{
			name: "config advisory source keeps trusted root",
			prepare: func(t *testing.T) (string, analysisToolArguments, func(*testing.T, resolvedToolRequest)) {
				repo := t.TempDir()
				advisoriesPath := writeAdvisoryFixture(t, repo, "advisories.yml")
				writeConfigAdvisorySource(t, repo, "advisories.yml")
				return repo, advisoryFeatureArgs(repo), func(t *testing.T, resolved resolvedToolRequest) {
					t.Helper()
					if resolved.advisorySourcePath != advisoriesPath || resolved.advisorySourceRoot != repo {
						t.Fatalf("expected config advisory trust boundary, got path=%q root=%q", resolved.advisorySourcePath, resolved.advisorySourceRoot)
					}
				}
			},
		},
		{
			name: "explicit MCP override clears trusted root",
			prepare: func(t *testing.T) (string, analysisToolArguments, func(*testing.T, resolvedToolRequest)) {
				repo := t.TempDir()
				writeConfigAdvisorySource(t, repo, "advisories.yml")
				args := advisoryFeatureArgs(repo)
				args.AdvisorySourcePath = "/tmp/override.yml"
				return repo, args, func(t *testing.T, resolved resolvedToolRequest) {
					t.Helper()
					if resolved.advisorySourcePath != "/tmp/override.yml" || resolved.advisorySourceRoot != "" {
						t.Fatalf("expected explicit override to clear trust root, got path=%q root=%q", resolved.advisorySourcePath, resolved.advisorySourceRoot)
					}
				}
			},
		},
		{
			name: "absolute config advisory path stays confined",
			prepare: func(t *testing.T) (string, analysisToolArguments, func(*testing.T, resolvedToolRequest)) {
				repo := t.TempDir()
				outsidePath := writeAdvisoryFixture(t, t.TempDir(), "outside.yml")
				writeConfigAdvisorySource(t, repo, filepath.ToSlash(outsidePath))
				return repo, advisoryFeatureArgs(repo), assertAdvisoryLoadError(safeio.ErrPathEscapesRoot)
			},
		},
		{
			name: "parent traversal config advisory path stays confined",
			prepare: func(t *testing.T) (string, analysisToolArguments, func(*testing.T, resolvedToolRequest)) {
				parent := t.TempDir()
				repo := filepath.Join(parent, "repo")
				if err := os.Mkdir(repo, 0o755); err != nil {
					t.Fatalf("mkdir repo: %v", err)
				}
				writeAdvisoryFixture(t, parent, "outside.yml")
				writeConfigAdvisorySource(t, repo, "../outside.yml")
				return repo, advisoryFeatureArgs(repo), assertAdvisoryLoadError(safeio.ErrPathEscapesRoot)
			},
		},
		{
			name: "symlink config advisory path stays confined",
			prepare: func(t *testing.T) (string, analysisToolArguments, func(*testing.T, resolvedToolRequest)) {
				repo := t.TempDir()
				outsideDir := t.TempDir()
				outsidePath := writeAdvisoryFixture(t, outsideDir, "outside.yml")
				linkPath := filepath.Join(repo, "linked.yml")
				if err := os.Symlink(outsidePath, linkPath); err != nil {
					t.Skipf("symlink not supported: %v", err)
				}
				writeConfigAdvisorySource(t, repo, "linked.yml")
				return repo, advisoryFeatureArgs(repo), assertAdvisoryLoadError(safeio.ErrTargetPathSymlink)
			},
		},
	}
}

func advisoryFeatureArgs(repo string) analysisToolArguments {
	return analysisToolArguments{
		RepoPath:       repo,
		EnableFeatures: []string{report.ReachabilityVulnerabilityPrioritizationPreviewFeature},
	}
}

func assertAdvisoryTrustBoundary(t *testing.T, server *Server, repo string, args analysisToolArguments, assertResolved func(*testing.T, resolvedToolRequest)) {
	t.Helper()
	resolved, err := server.resolveAnalysisRequest(context.Background(), args, analysisToolKindTop)
	if err != nil {
		t.Fatalf("resolve analysis request: %v", err)
	}
	assertResolved(t, resolved)
}

func assertAdvisoryLoadError(want error) func(*testing.T, resolvedToolRequest) {
	return func(t *testing.T, resolved resolvedToolRequest) {
		t.Helper()
		if _, err := advisory.LoadWithinRoot(resolved.advisorySourceRoot, resolved.advisorySourcePath); !errors.Is(err, want) {
			t.Fatalf("expected advisory path to remain confined, got %v", err)
		}
	}
}

func slicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func withCurrentVersion(t *testing.T, info version.Info) {
	t.Helper()
	previous := currentVersion
	currentVersion = func() version.Info {
		return info
	}
	t.Cleanup(func() {
		currentVersion = previous
	})
}

func TestMCPDenyListProvenanceBeforeNormalization(t *testing.T) {
	repo := t.TempDir()
	config := filepath.Join(repo, ".lopper.yml")
	if err := os.WriteFile(config, []byte("thresholds:\n  license_deny: [MIT]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input  []string
		source string
	}{{nil, config}, {[]string{}, config}, {[]string{" "}, "mcp"}} {
		_, values, _, trace, err := resolveThresholds(repo, analysisToolArguments{LicenseDeny: tc.input})
		if err != nil {
			t.Fatal(err)
		}
		if len(values.LicenseDenyList) != 1 || values.LicenseDenyList[0] != "MIT" || policyTraceSource(trace, "license.deny") != tc.source {
			t.Errorf("input %#v: deny = %v, trace = %v", tc.input, values.LicenseDenyList, trace)
		}
	}
}
