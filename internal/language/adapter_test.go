package language

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/report"
)

func TestNewAdapterContractCopiesAliases(t *testing.T) {
	aliases := []string{"golang"}
	contract := NewAdapterContract("go", aliases...)

	aliases[0] = "changed"
	got := contract.Aliases()
	if !slices.Equal(got, []string{"golang"}) {
		t.Fatalf("unexpected aliases: %#v", got)
	}

	got[0] = "mutated"
	if !slices.Equal(contract.Aliases(), []string{"golang"}) {
		t.Fatalf("expected aliases copy on read, got %#v", contract.Aliases())
	}
}

func TestAdapterContractIDAndNilAliases(t *testing.T) {
	contract := NewAdapterContract("rust")
	if contract.ID() != "rust" {
		t.Fatalf("expected adapter id rust, got %q", contract.ID())
	}
	if got := contract.Aliases(); len(got) != 0 {
		t.Fatalf("expected no aliases when none are configured, got %#v", got)
	}
}

func TestRequestAliasMatchesAnalysisOptions(t *testing.T) {
	opts := requireAnalysisOptions(Request{RepoPath: "/repo", Dependency: "dep", TopN: 3})
	if opts.RepoPath != "/repo" || opts.Dependency != "dep" || opts.TopN != 3 {
		t.Fatalf("unexpected analysis options alias value: %#v", opts)
	}
}

func requireAnalysisOptions(opts AnalysisOptions) AnalysisOptions {
	return opts
}

func TestAdapterSummaryComputesOnlyForStandaloneRequests(t *testing.T) {
	dependencies := []report.DependencyReport{{UsedExportsCount: 1, TotalExportsCount: 2}}

	standalone := AnalysisOptions{}
	summary := standalone.AdapterSummary(dependencies)
	if summary == nil || summary.DependencyCount != 1 || summary.UsedPercent != 50 {
		t.Fatalf("expected standalone usage summary, got %#v", summary)
	}
	if summary := standalone.AdapterSummary(nil); summary != nil {
		t.Fatalf("expected no summary for an empty dependency list, got %#v", summary)
	}

	assembled := AnalysisOptions{DeferSummary: true}
	if summary := assembled.AdapterSummary(dependencies); summary != nil {
		t.Fatalf("expected the assembly stage to produce the summary, got %#v", summary)
	}
}

func TestAdapterLifecycleDetectUsesSharedConfidenceHandler(t *testing.T) {
	lifecycle := NewAdapterLifecycle("go", []string{"golang"}, func(ctx context.Context, repoPath string) (Detection, error) {
		if repoPath != "/repo" {
			t.Fatalf("unexpected repo path: %q", repoPath)
		}
		return Detection{Matched: true, Confidence: 80}, nil
	})

	matched, err := lifecycle.Detect(context.Background(), "/repo")
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if !matched {
		t.Fatalf("expected detection match")
	}
	if lifecycle.Clock == nil {
		t.Fatalf("expected default clock to be configured")
	}
}

func TestDetectMatched(t *testing.T) {
	matched, err := DetectMatched(context.Background(), "/repo", func(context.Context, string) (Detection, error) {
		return Detection{Matched: true}, nil
	})
	if err != nil {
		t.Fatalf("detect matched: %v", err)
	}
	if !matched {
		t.Fatalf("expected match")
	}

	expected := errors.New("boom")
	if _, err := DetectMatched(context.Background(), "/repo", func(context.Context, string) (Detection, error) {
		return Detection{}, expected
	}); !errors.Is(err, expected) {
		t.Fatalf("expected detect error %v, got %v", expected, err)
	}

	if _, err := DetectMatched(context.Background(), "/repo", nil); !errors.Is(err, errDetectLifecycleUnconfigured) {
		t.Fatalf("expected unconfigured lifecycle error, got %v", err)
	}
}
