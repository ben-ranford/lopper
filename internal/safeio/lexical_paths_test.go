package safeio

import (
	"path/filepath"
	"testing"
)

func TestLexicallyWithinRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	parent := filepath.Dir(root)
	for _, tc := range []struct {
		name, candidate string
		within, wantErr bool
	}{
		{"root", root, true, false},
		{"descendant", filepath.Join(root, "nested", "file"), true, false},
		{"parent", parent, false, false},
		{"sibling prefix", root + "-other", false, false},
		{"dot-prefixed child", filepath.Join(root, "..notes"), true, false},
		{"cleaned descendant", root + string(filepath.Separator) + filepath.FromSlash("nested/../file"), true, false},
		{"uncomparable paths", "relative", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := LexicallyWithinRoot(root, tc.candidate)
			if got != tc.within || (err != nil) != tc.wantErr {
				t.Errorf("within = %t, err = %v", got, err)
			}
		})
	}
}

func TestIsRelativeDescendant(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"", false}, {".", false}, {"..", false}, {"../outside", false},
		{"nested/../file", true}, {"..notes/file", true}, {t.TempDir(), false},
	} {
		if got := IsRelativeDescendant(filepath.FromSlash(tc.path)); got != tc.want {
			t.Errorf("relative descendant %q = %t, want %t", tc.path, got, tc.want)
		}
	}
}
