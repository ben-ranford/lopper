package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ben-ranford/lopper/internal/analysis"
	"github.com/ben-ranford/lopper/internal/app"
	"github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/testutil"
)

const dashboardAnalysisPolicyPreviewFlag = "--enable-feature=" + app.DashboardAnalysisPolicyPreviewFeature

type dashboardInvocationRecorder struct {
	mu    sync.Mutex
	calls map[string]analysis.Request
}

func (r *dashboardInvocationRecorder) Analyse(_ context.Context, req analysis.Request) (report.Report, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[req.RepoPath] = req
	return report.Report{}, nil
}

func TestDashboardCLIForwardsEffectiveAnalysisOptions(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "dashboard.yml")
	const yaml = `dashboard:
  output: json
  analysis:
    scope_mode: package
    include: ["src/**"]
    exclude: ["src/generated/**"]
    runtime_profile: browser-import
    runtime_trace: traces/default.ndjson
    cache: true
    cache_path: .analysis-cache
    cache_readonly: true
  repos:
    - path: api
      language: js-ts
    - path: worker
      analysis:
        scope_mode: changed-packages
        include: []
        runtime_profile: node-require
        runtime_trace: worker.ndjson
        cache: false
        cache_readonly: false
`
	if err := os.WriteFile(config, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	api := filepath.Join(root, "api")
	worker := filepath.Join(root, "worker")

	t.Run("per repo merge", func(t *testing.T) {
		calls := runDashboardInvocation(t, "dashboard", "--config", config)
		requireDashboardExecution(t, calls[api], analysis.Request{
			RepoPath: api, ScopeMode: "package", Language: "js-ts",
			IncludePatterns: []string{"src/**"}, ExcludePatterns: []string{"src/generated/**"},
			RuntimeProfile: "browser-import", RuntimeTracePath: filepath.Join(api, "traces", "default.ndjson"),
			RuntimeTracePathExplicit: true,
			Cache:                    &analysis.CacheOptions{Enabled: true, ResolvedPath: filepath.Join(api, ".analysis-cache"), ReadOnly: true},
		})
		requireDashboardExecution(t, calls[worker], analysis.Request{
			RepoPath: worker, ScopeMode: "changed-packages", Language: "auto",
			ExcludePatterns: []string{"src/generated/**"}, RuntimeProfile: "node-require",
			RuntimeTracePath: filepath.Join(worker, "worker.ndjson"), RuntimeTracePathExplicit: true,
			Cache: &analysis.CacheOptions{Path: ".analysis-cache"},
		})
	})

	t.Run("explicit flags replace config", func(t *testing.T) {
		calls := runDashboardInvocation(t, "dashboard", "--config", config, "--scope-mode", "repo", "--include", "cli/**",
			"--exclude=", "--runtime-profile", "browser-require", "--runtime-trace", "cli.ndjson",
			"--cache=false", "--cache-path", "cli-cache", "--cache-readonly=false")
		for _, repo := range []string{api, worker} {
			requireDashboardExecution(t, calls[repo], analysis.Request{
				RepoPath: repo, ScopeMode: "repo", Language: calls[repo].Language,
				IncludePatterns: []string{"cli/**"}, RuntimeProfile: "browser-require",
				RuntimeTracePath: filepath.Join(repo, "cli.ndjson"), RuntimeTracePathExplicit: true,
				Cache: &analysis.CacheOptions{Path: "cli-cache"},
			})
		}
	})

	t.Run("explicit repo list keeps global defaults", func(t *testing.T) {
		calls := runDashboardInvocation(t, "dashboard", "--config", config, "--repos", worker)
		if len(calls) != 1 {
			t.Fatalf("got %d calls for one explicit repo", len(calls))
		}
		requireDashboardExecution(t, calls[worker], analysis.Request{
			RepoPath: worker, ScopeMode: "package", Language: "auto",
			IncludePatterns: []string{"src/**"}, ExcludePatterns: []string{"src/generated/**"},
			RuntimeProfile: "browser-import", RuntimeTracePath: filepath.Join(worker, "traces", "default.ndjson"),
			RuntimeTracePathExplicit: true,
			Cache:                    &analysis.CacheOptions{Enabled: true, ResolvedPath: filepath.Join(worker, ".analysis-cache"), ReadOnly: true},
		})
	})
}

func TestDashboardCLIAnalysisOptionsKeepLegacyDefaults(t *testing.T) {
	repo := t.TempDir()
	calls := runDashboardInvocationRequest(t, []string{"dashboard", "--repos", repo, "--format", "json"})
	requireDashboardExecution(t, calls[repo], analysis.Request{
		RepoPath: repo, ScopeMode: "repo", Language: "auto", RuntimeProfile: "node-import",
	})
}

func TestDashboardCLIPolicyRequiresPreview(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "dashboard.yml")
	const base = "dashboard:\n  repos:\n    - path: api\n"
	for _, tc := range []struct {
		name   string
		config string
		flags  []string
	}{
		{name: "analysis flag", flags: []string{"--cache=false"}},
		{name: "dashboard analysis config", config: "  analysis:\n    include: []\n"},
		{name: "repo analysis config", config: "      analysis:\n        scope_mode: package\n"},
		{name: "notification config", config: "  notifications:\n    on: always\n"},
		{name: "notification flag", flags: []string{"--notify-on=always"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.MustWriteFile(t, config, base+tc.config)
			args := []string{"dashboard", "--config", config, "--disable-feature", app.DashboardAnalysisPolicyPreviewFeature}
			req := mustParseArgs(t, append(args, tc.flags...))
			recorder := &dashboardInvocationRecorder{calls: make(map[string]analysis.Request)}
			application := &app.App{Analyzer: recorder}
			_, err := application.Execute(t.Context(), req)
			if err == nil || !strings.Contains(err.Error(), "--enable-feature "+app.DashboardAnalysisPolicyPreviewFeature) || len(recorder.calls) != 0 {
				t.Fatalf("dashboard policy must fail before analysis when the feature is disabled, calls=%#v error=%v", recorder.calls, err)
			}
		})
	}
}

func runDashboardInvocation(t *testing.T, args ...string) map[string]analysis.Request {
	t.Helper()
	return runDashboardInvocationRequest(t, append(args, dashboardAnalysisPolicyPreviewFlag))
}

func runDashboardInvocationRequest(t *testing.T, args []string) map[string]analysis.Request {
	t.Helper()
	req, err := ParseArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	recorder := &dashboardInvocationRecorder{calls: make(map[string]analysis.Request)}
	application := &app.App{Analyzer: recorder}
	if _, err := application.Execute(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	return recorder.calls
}

func requireDashboardExecution(t *testing.T, got, want analysis.Request) {
	t.Helper()
	if got.RepoPath != want.RepoPath || got.ScopeMode != want.ScopeMode || got.Language != want.Language ||
		got.RuntimeProfile != want.RuntimeProfile || got.RuntimeTracePath != want.RuntimeTracePath ||
		got.RuntimeTracePathExplicit != want.RuntimeTracePathExplicit || got.RuntimeTestCommand != "" {
		t.Errorf("request mismatch\ngot  %#v\nwant %#v", got, want)
	}
	if !slices.Equal(got.IncludePatterns, want.IncludePatterns) || !slices.Equal(got.ExcludePatterns, want.ExcludePatterns) {
		t.Errorf("scope patterns = (%v, %v), want (%v, %v)", got.IncludePatterns, got.ExcludePatterns, want.IncludePatterns, want.ExcludePatterns)
	}
	if (got.Cache == nil) != (want.Cache == nil) || (got.Cache != nil && want.Cache != nil && *got.Cache != *want.Cache) {
		t.Errorf("cache = %v, want %v", got.Cache, want.Cache)
	}
}

func TestDashboardCLIRejectsInvalidEffectiveAnalysisOptions(t *testing.T) {
	repo := t.TempDir()
	for _, flag := range []string{"--scope-mode=unexpected", "--runtime-profile=unexpected"} {
		t.Run(flag, func(t *testing.T) {
			req, err := ParseArgs([]string{"dashboard", "--repos", repo, flag, dashboardAnalysisPolicyPreviewFlag})
			if err != nil {
				t.Fatal(err)
			}
			recorder := &dashboardInvocationRecorder{calls: make(map[string]analysis.Request)}
			application := &app.App{Analyzer: recorder}
			if _, err := application.Execute(t.Context(), req); err == nil || len(recorder.calls) != 0 {
				t.Fatalf("invalid option must fail before analysis, calls=%#v error=%v", recorder.calls, err)
			}
		})
	}
}

func TestDashboardCLIClearsInheritedRuntimeAndCachePaths(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "dashboard.yml")
	const yaml = `dashboard:
  analysis:
    runtime_trace: previous.ndjson
    cache_path: previous-cache
  repos:
    - path: api
`
	if err := os.WriteFile(config, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := runDashboardInvocation(t, "dashboard", "--config", config,
		"--runtime-trace=", "--cache-path=", "--cache-readonly")
	api := filepath.Join(root, "api")
	requireDashboardExecution(t, calls[api], analysis.Request{
		RepoPath: api, ScopeMode: "repo", Language: "auto", RuntimeProfile: "node-import",
		Cache: &analysis.CacheOptions{Enabled: true, ReadOnly: true},
	})
}

func TestDashboardCLIReportsChangedPackagesFallback(t *testing.T) {
	repo := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(repo, "go.mod"), "module example.com/test\n\ngo 1.22\n")
	testutil.MustWriteFile(t, filepath.Join(repo, "main.go"), "package test\n")

	for _, format := range []string{"csv", "html", "json"} {
		t.Run(format, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			command := New(app.New(&stdout, strings.NewReader("")), &stdout, &stderr)
			code := command.Run(t.Context(), []string{
				"dashboard", "--repos", repo, "--format", format,
				"--scope-mode", "changed-packages", "--language", "go", "--cache=false", dashboardAnalysisPolicyPreviewFlag,
			})
			if code != 0 {
				t.Fatalf("dashboard failed with exit code %d: %s", code, stderr.String())
			}
			assertChangedPackagesFallbackOutput(t, format, repo, stdout.String(), stderr.String())
		})
	}
}

func assertChangedPackagesFallbackOutput(t *testing.T, format, repo, stdout, stderr string) {
	t.Helper()
	if format == "json" {
		if !strings.Contains(stdout, analysis.ChangedPackagesFallbackWarningPrefix) || stderr != "" {
			t.Fatalf("expected a report warning for changed-packages fallback, got stdout=%q, stderr=%q", stdout, stderr)
		}
		return
	}
	warning := "warning: " + filepath.Base(repo) + ": " + analysis.ChangedPackagesFallbackWarningPrefix
	if strings.Count(stderr, warning) != 1 || strings.Contains(stdout, analysis.ChangedPackagesFallbackWarningPrefix) {
		t.Fatalf("expected one changed-packages fallback warning on stderr, got stdout=%q, stderr=%q", stdout, stderr)
	}
}
