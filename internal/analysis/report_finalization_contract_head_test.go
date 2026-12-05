package analysis

import (
	"reflect"
	"testing"

	"github.com/ben-ranford/lopper/internal/lang/golang"
	"github.com/ben-ranford/lopper/internal/lang/python"
	"github.com/ben-ranford/lopper/internal/language"
)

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
