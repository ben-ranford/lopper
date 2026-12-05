package main

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestReadLimitsAcrossBuildVariants(t *testing.T) {
	for _, tt := range []struct {
		name, first, second string
		review              bool
	}{
		{"matching platforms", "const size = 4 << 10", "const size = 4096", false},
		{"different platforms", "const size = 4096", "const size = 8192", true},
		{"unknown expression", "const size = 4096", "const size = int64(4096)", true},
		{"runtime value", "var size int64 = 4096", "const size = 4096", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, tags := range []bool{false, true} {
				root := t.TempDir()
				names := []string{"limit_linux.go", "limit_windows.go", "read.go"}
				one, two := "package sample\n"+tt.first, "package sample\n"+tt.second
				if tags {
					names[0], names[1] = "limit_small.go", "limit_default.go"
					one, two = "//go:build small\n\n"+one, "//go:build !small\n\n"+two
				}
				writeGoFiles(t, root, map[string]string{
					names[0]: one, names[1]: two,
					names[2]: `package sample
import "github.com/ben-ranford/lopper/internal/safeio"
const limit = size
func read(path string) { _, _ = safeio.ReadFileLimit(path, limit) }
`,
				})
				paths := []string{filepath.Join(root, names[0]), filepath.Join(root, names[1]), filepath.Join(root, names[2])}
				assertBuildVariantOrder(t, root, paths, tt.review)
				slices.Reverse(paths)
				assertBuildVariantOrder(t, root, paths, tt.review)
			}
		})
	}
}

func assertBuildVariantOrder(t *testing.T, root string, paths []string, wantReview bool) {
	t.Helper()
	refs, err := parsePackageFiles(root, paths)
	if err != nil {
		t.Fatalf("parse %v: %v", paths, err)
	}
	if (len(refs) > 0) != wantReview {
		t.Fatalf("paths %v: refs = %v, want review %t", paths, refs, wantReview)
	}
}
