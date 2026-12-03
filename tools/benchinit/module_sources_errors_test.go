package main

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestRevisionModulesRequiresReadableManifests(t *testing.T) {
	const manifest = "module example.org/reviewed\n"
	for _, tc := range []struct{ name, mod, sum string }{
		{"missing go.mod", "", ""},
		{"malformed go.mod", "require\n", ""},
		{"go.sum is a directory", manifest, "go.sum/inner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := t.TempDir()
			if tc.mod != "" {
				testutil.MustWriteFile(t, filepath.Join(tree, "go.mod"), tc.mod)
			}
			if tc.sum != "" {
				testutil.MustWriteFile(t, filepath.Join(tree, tc.sum), "fixture")
			}
			if _, err := revisionModules(tree); err == nil {
				t.Fatal("expected an error reading the revision's module manifests")
			}
		})
	}
}

func TestPrivateModuleCacheRejectsIncompleteArtifacts(t *testing.T) {
	for _, tc := range []struct{ name, record, contents string }{
		{"unexpected location", "stray.mod", "module example.org/library\n"},
		{"unrecognized module path", "invalid!/@v/v1.0.0.mod", "module example.org/library\n"},
		{"unrecognized module version", "example.org/library/@v/v1.0!.mod", "module example.org/library\n"},
		{"incomplete archive", "example.org/library/@v/v1.0.0.zip", "incomplete archive"},
		{"unrecorded manifest", "example.org/library/@v/v1.0.0.mod", "module example.org/library\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := t.TempDir()
			testutil.MustWriteFile(t, filepath.Join(cache, "cache", "download", tc.record), tc.contents)
			if _, err := (revisionModuleInputs{}).verifyDownloads(cache); err == nil {
				t.Fatal("unexpected proof for an unverified module input")
			}
		})
	}
	tree := t.TempDir()
	file := filepath.Join(tree, "occupied")
	testutil.MustWriteFile(t, file, "existing file")
	if _, err := (revisionModuleInputs{}).verifyDownloads(file); err == nil {
		t.Fatal("unavailable private cache supplied evidence")
	}
	if _, err := moduleFileSum(filepath.Join(tree, "absent")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing module file: %v", err)
	}
}

func TestCachedModuleProxyRequiresLocalCacheAndVerifiedGo(t *testing.T) {
	tree := t.TempDir()
	if _, err := cachedModuleProxy(t.Context(), generatedGoCommand{}, tree); err == nil {
		t.Fatal("an unverified Go command located the archive cache")
	}
	goCommand, _ := verifiedGoFixture(t, tree)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cachedModuleProxy(ctx, goCommand, tree); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lookup: %v", err)
	}
	t.Setenv("GOMODCACHE", "relative-cache")
	if _, err := cachedModuleProxy(t.Context(), goCommand, tree); err == nil {
		t.Fatal("relative archive cache accepted")
	}
}
