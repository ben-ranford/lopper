package js_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/lang/js"
	"github.com/ben-ranford/lopper/internal/language"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestJSAdapterReportsWorkspaceCatalogPatternLimit(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	patterns := make([]string, 0, 257)
	for index := range 257 {
		patterns = append(patterns, fmt.Sprintf("packages/workspace-%d/*", index))
	}
	manifest, err := json.Marshal(map[string][]string{"workspaces": patterns})
	if err != nil {
		t.Fatalf("encode workspace manifest: %v", err)
	}
	testutil.MustWriteFile(t, filepath.Join(repo, "package.json"), string(manifest))

	result, err := js.NewAdapter().Analyse(t.Context(), language.Request{RepoPath: repo, TopN: 10})
	if err != nil {
		t.Fatalf("analyse ranked workspace dependencies: %v", err)
	}
	if len(result.CoverageGaps) != 1 {
		t.Fatalf("expected one workspace catalog coverage gap, got %#v", result.CoverageGaps)
	}
	gap := result.CoverageGaps[0]
	if gap.Code != "js-workspace-catalog-truncated" || gap.Language != "js-ts" || gap.Path != "." {
		t.Fatalf("expected a repository-relative JavaScript workspace catalog gap, got %#v", gap)
	}
	if len(gap.Evidence) != 1 || !slices.Contains(result.Warnings, gap.Evidence[0]) {
		t.Fatalf("expected the same catalog limit in the warning and coverage evidence, got %v and %#v", result.Warnings, gap)
	}
}
