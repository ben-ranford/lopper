package js

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestScanRepoExcludesIndividualMalformedFile(t *testing.T) {
	repo := t.TempDir()
	excluded := filepath.Join(repo, "broken.js")
	testutil.MustWriteFile(t, excluded, "const broken = {\n")
	testutil.MustWriteFile(t, filepath.Join(repo, "kept.js"), "export const value = 1;\n")
	result, err := ScanRepoWithExcludedPaths(context.Background(), repo, map[string]struct{}{excluded: {}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "kept.js" || result.UsageIncomplete || len(result.Warnings) != 0 {
		t.Fatalf("excluded malformed file affected neighboring scan: %#v", result)
	}
}
