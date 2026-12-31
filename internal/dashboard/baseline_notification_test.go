package dashboard

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardNotificationIdentity(t *testing.T) {
	const remoteURL = "https://example.invalid/team/api.git"
	revision := &RepoRevision{Branch: "main"}
	base := RepoResult{
		Name: "api", Path: filepath.Join(t.TempDir(), "api"), RepoURL: remoteURL,
		Revision: revision, ResolvedCommit: "abcdef", DependencyCount: 2,
	}
	current := RepoResult{
		Name: "api", Path: filepath.Join(t.TempDir(), "api"), RepoURL: remoteURL,
		Revision: revision, ResolvedCommit: "012345", DependencyCount: 2, WasteCandidateCount: 1,
	}
	t.Run("same remote uses requested revision across cache roots", func(t *testing.T) {
		comparison := ComputeBaselineComparison(Report{Repos: []RepoResult{current}}, Report{Repos: []RepoResult{base}})
		if change := comparison.ComparableWasteIncrease(); change == nil || *change != 50 {
			t.Fatalf("comparable waste change = %v, want 50 percentage points", change)
		}
		if len(comparison.Added) != 1 || len(comparison.Removed) != 1 || len(comparison.Changed) != 0 ||
			comparison.SummaryDelta.TotalWasteCandidatesDelta != 1 {
			t.Fatalf("legacy baseline deltas changed: %#v", comparison)
		}
	})

	t.Run("different tag and branch are distinct", func(t *testing.T) {
		other := current
		other.Revision = &RepoRevision{Tag: "main"}
		comparison := ComputeBaselineComparison(Report{Repos: []RepoResult{other}}, Report{Repos: []RepoResult{base}})
		if comparison.ComparableWasteIncrease() != nil {
			t.Fatal("different remote revision selectors produced a comparison")
		}
	})

	t.Run("duplicate remote entries are ambiguous", func(t *testing.T) {
		duplicate := current
		duplicate.Name = "api duplicate"
		comparison := ComputeBaselineComparison(Report{Repos: []RepoResult{current, duplicate}}, Report{Repos: []RepoResult{base}})
		if comparison.ComparableWasteIncrease() != nil {
			t.Fatal("duplicate remote entries produced a comparison")
		}
	})
}

func TestDashboardNotificationLocalPathKeepsHistoricalRelativeRootUnknown(t *testing.T) {
	current := RepoResult{Name: "api", Path: filepath.Join(t.TempDir(), "api"), DependencyCount: 2, WasteCandidateCount: 1}
	baseline := current
	baseline.Path = "." + string(filepath.Separator) + "api"
	baseline.WasteCandidateCount = 0
	comparison := ComputeBaselineComparison(Report{Repos: []RepoResult{current}}, Report{Repos: []RepoResult{baseline}})
	if comparison.ComparableWasteIncrease() != nil {
		t.Fatal("a historical relative path was matched to an absolute path")
	}

	current.Path = "api"
	comparison = ComputeBaselineComparison(Report{Repos: []RepoResult{current}}, Report{Repos: []RepoResult{baseline}})
	if change := comparison.ComparableWasteIncrease(); change == nil || *change != 50 {
		t.Fatalf("comparable waste change = %v, want 50 percentage points", change)
	}

	baseline.Path = strings.Join([]string{"parent", "..", "api"}, string(filepath.Separator))
	comparison = ComputeBaselineComparison(Report{Repos: []RepoResult{current}}, Report{Repos: []RepoResult{baseline}})
	if comparison.ComparableWasteIncrease() != nil {
		t.Fatal("a path that could traverse a symlink was matched to its lexical clean path")
	}
}
