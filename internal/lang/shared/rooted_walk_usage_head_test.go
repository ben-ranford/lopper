package shared

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWalkRepoFilesWithinRootSharesCandidateLimitAcrossRoots(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for _, repo := range []string{first, second} {
		for _, name := range []string{"package.json", "readme.txt"} {
			if err := os.WriteFile(filepath.Join(repo, name), nil, 0o600); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
	}
	budget := RootedWalkBudget{
		MaxTraversalEntries: 10,
		MaxFiles:            1,
		CountCandidate:      func(_ string, entry fs.DirEntry) bool { return entry.Name() == "package.json" },
		Usage:               &RootedWalkUsage{},
	}
	visit := func(string, fs.DirEntry) error { return nil }
	if err := WalkRepoFilesWithinRoot(t.Context(), first, openSharedTestRoot(t, first), budget, nil, visit); err != nil {
		t.Fatalf("expected the first root to fit the candidate budget: %v", err)
	}
	if err := WalkRepoFilesWithinRoot(t.Context(), second, openSharedTestRoot(t, second), budget, nil, visit); !errors.Is(err, errRootedWalkFileLimit) {
		t.Fatalf("expected the second candidate to exceed the shared budget: %v", err)
	}
}
