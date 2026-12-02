package analysis

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ben-ranford/lopper/internal/lang/golang"
	"github.com/ben-ranford/lopper/internal/lang/python"
	"github.com/ben-ranford/lopper/internal/language"
	"github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestStandaloneAdaptersKeepReportSummaries(t *testing.T) {
	repo := reportDerivationFixture(t)
	for _, adapter := range []language.Adapter{golang.NewAdapter(), python.NewAdapter()} {
		t.Run(adapter.ID(), func(t *testing.T) {
			result, err := adapter.Analyse(t.Context(), language.Request{RepoPath: repo, TopN: 10})
			if err != nil {
				t.Fatalf("analyse standalone fixture: %v", err)
			}
			if len(result.Dependencies) != 1 || result.Dependencies[0].Language != adapter.ID() {
				t.Fatalf("unexpected standalone dependencies: %#v", result.Dependencies)
			}
			if want := report.ComputeSummary(result.Dependencies); !reflect.DeepEqual(result.Summary, want) {
				t.Fatalf("standalone summary = %#v, want %#v", result.Summary, want)
			}
			if len(result.LanguageBreakdown) != 0 {
				t.Fatalf("standalone adapter unexpectedly populated the language breakdown: %#v", result.LanguageBreakdown)
			}
		})
	}
}

func TestDeferredAdapterSummariesPreserveReportData(t *testing.T) {
	repo := reportDerivationFixture(t)
	for _, adapter := range []language.Adapter{golang.NewAdapter(), python.NewAdapter()} {
		t.Run(adapter.ID(), func(t *testing.T) {
			options := language.Request{RepoPath: repo, TopN: 10}
			standalone, err := adapter.Analyse(t.Context(), options)
			if err != nil {
				t.Fatalf("analyse standalone fixture: %v", err)
			}
			options.DeferSummary = true
			deferred, err := adapter.Analyse(t.Context(), options)
			if err != nil {
				t.Fatalf("analyse fixture with deferred summary: %v", err)
			}
			if standalone.Summary == nil || deferred.Summary != nil {
				t.Fatalf("expected summary only in standalone mode: standalone=%#v deferred=%#v", standalone.Summary, deferred.Summary)
			}

			standalone.Summary = nil
			standalone.GeneratedAt = deferred.GeneratedAt
			if !reflect.DeepEqual(standalone, deferred) {
				t.Fatalf("deferred adapter altered report data beyond the summary: standalone=%#v deferred=%#v", standalone, deferred)
			}
		})
	}
}

func TestCombinedReportFinalizationSurvivesAdapterCacheHits(t *testing.T) {
	repo := reportDerivationFixture(t)
	service := NewService()
	request := Request{
		RepoPath:  repo,
		Language:  language.All,
		TopN:      10,
		ScopeMode: ScopeModeRepo,
		Cache:     &CacheOptions{Enabled: true, Path: filepath.Join(t.TempDir(), "cache")},
	}
	cold, err := service.Analyse(t.Context(), request)
	if err != nil {
		t.Fatalf("analyse cold fixture: %v", err)
	}
	if cold.Cache == nil || cold.Cache.Hits != 0 || cold.Cache.Writes != 2 {
		t.Fatalf("expected two cold adapter cache writes, got %#v", cold.Cache)
	}
	assertReportDerivationContract(t, cold)

	warm, err := service.Analyse(t.Context(), request)
	if err != nil {
		t.Fatalf("analyse warm fixture: %v", err)
	}
	if warm.Cache == nil || warm.Cache.Hits != 2 || warm.Cache.Misses != 0 {
		t.Fatalf("expected two warm adapter cache hits, got %#v", warm.Cache)
	}
	assertReportDerivationContract(t, warm)
	if !reflect.DeepEqual(cold.Summary, warm.Summary) || !reflect.DeepEqual(cold.LanguageBreakdown, warm.LanguageBreakdown) {
		t.Fatalf("cache changed derived report fields: cold=%#v/%#v warm=%#v/%#v", cold.Summary, cold.LanguageBreakdown, warm.Summary, warm.LanguageBreakdown)
	}
}

func assertReportDerivationContract(t *testing.T, result report.Report) {
	t.Helper()
	if len(result.Dependencies) != 2 || result.Summary == nil || result.Summary.Reachability == nil {
		t.Fatalf("expected summary derived after reachability enrichment: dependencies=%d summary=%#v", len(result.Dependencies), result.Summary)
	}
	wantSummary := report.ComputeSummary(result.Dependencies)
	wantBreakdown := report.ComputeLanguageBreakdown(result.Dependencies)
	if !reflect.DeepEqual(result.Summary, wantSummary) || !reflect.DeepEqual(result.LanguageBreakdown, wantBreakdown) {
		t.Fatalf("combined report disagrees with the final dependencies: summary=%#v breakdown=%#v", result.Summary, result.LanguageBreakdown)
	}

	data, err := report.NewFormatter().Format(result, report.FormatJSON)
	if err != nil {
		t.Fatalf("format combined report: %v", err)
	}
	var stored struct {
		SchemaVersion string `json:"schemaVersion"`
		Summary       struct {
			DependencyCount int `json:"dependencyCount"`
		} `json:"summary"`
		LanguageBreakdown []struct {
			Language        string `json:"language"`
			DependencyCount int    `json:"dependencyCount"`
		} `json:"languageBreakdown"`
	}
	if err := json.Unmarshal([]byte(data), &stored); err != nil {
		t.Fatalf("decode formatted report: %v", err)
	}
	if stored.SchemaVersion != report.SchemaVersion || stored.Summary.DependencyCount != 2 || len(stored.LanguageBreakdown) != 2 {
		t.Fatalf("unexpected combined report schema fields: %#v", stored)
	}
	if first, second := stored.LanguageBreakdown[0], stored.LanguageBreakdown[1]; first.Language != "go" || second.Language != "python" || first.DependencyCount != 1 || second.DependencyCount != 1 {
		t.Fatalf("unexpected serialized language totals: %#v", stored.LanguageBreakdown)
	}
}

func reportDerivationFixture(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(repo, "go.mod"), "module example.com/reportfixture\n\nrequire github.com/google/uuid v1.6.0\n")
	testutil.MustWriteFile(t, filepath.Join(repo, "main.go"), "package main\nimport \"github.com/google/uuid\"\nfunc main() { _ = uuid.NewString() }\n")
	testutil.MustWriteFile(t, filepath.Join(repo, "main.py"), "from requests import get, post\nget('x')\n")
	return repo
}
