package shared

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsPathWithinAcceptsTheRootAndContainedMissingSuffix(t *testing.T) {
	repo := t.TempDir()
	for _, candidate := range []string{
		repo,
		filepath.Join(repo, "future", "package", "manifest.json"),
	} {
		if !IsPathWithin(repo, candidate) {
			t.Fatalf("expected %q to be contained in %q", candidate, repo)
		}
	}
}

func TestIsPathWithinRejectsSiblingWithSamePrefix(t *testing.T) {
	root := filepath.Join(t.TempDir(), "module")
	if IsPathWithin(root, root+"-sibling") {
		t.Fatal("a sibling with the same path prefix must remain outside the root")
	}
}

func TestIsPathWithinAcceptsContainedAliasAndMissingLeaf(t *testing.T) {
	repo := t.TempDir()
	packages := filepath.Join(repo, "packages")
	if err := os.Mkdir(packages, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(repo, "workspace")
	if err := os.Symlink(packages, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, candidate := range []string{alias, filepath.Join(alias, "future", "manifest.json")} {
		if !IsPathWithin(repo, candidate) {
			t.Fatalf("expected the contained alias to admit %q", candidate)
		}
	}
}
