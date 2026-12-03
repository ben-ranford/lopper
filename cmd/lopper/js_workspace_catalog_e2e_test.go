package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestAnalyseJSWorkspaceCatalogReportsPatternLimit(t *testing.T) {
	repo := t.TempDir()
	patterns := []string{"packages/*"}
	for i := range 256 {
		patterns = append(patterns, fmt.Sprintf("optional/package-%d/*", i))
	}
	manifest, err := json.Marshal(map[string]any{
		"workspaces": patterns,
	})
	if err != nil {
		t.Fatalf("encode workspace manifest: %v", err)
	}
	testutil.MustWriteFileWithModes(t, filepath.Join(repo, "package.json"), string(manifest), 0o644, 0o755)

	var stdout, stderr bytes.Buffer
	exitCode := run([]string{
		"analyse", "--top", "10", "--language", "js-ts", "--repo", repo, "--format", "json", "--cache=false",
	}, strings.NewReader(""), &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("expected a partial report, got exit code %d and stderr %q", exitCode, stderr.String())
	}
	var result report.Report
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode analysis report: %v", err)
	}
	if len(result.CoverageGaps) != 1 {
		t.Fatalf("expected one JavaScript workspace catalog coverage gap, got %#v", result.CoverageGaps)
	}
	gap := result.CoverageGaps[0]
	if gap.Code != "js-workspace-catalog-truncated" || gap.Language != "js-ts" || gap.Path != "." {
		t.Fatalf("expected a repository-relative JavaScript workspace catalog gap, got %#v", gap)
	}
	if len(gap.Evidence) != 1 || !slices.Contains(result.Warnings, gap.Evidence[0]) {
		t.Fatalf("expected the workspace limit warning in both the report and evidence, got %v and %#v", result.Warnings, gap)
	}
}
