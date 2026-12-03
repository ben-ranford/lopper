package benchinit

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

// HarnessSource identifies a compiler-selected test source or embedded input.
type HarnessSource struct {
	Variant string
	Kind    string
	Path    string
	SHA256  string
}

// HarnessSourcesDigest binds the complete reviewed test-side input set. The
// source digests must already be verified against the selected Git revision.
func HarnessSourcesDigest(sources []HarnessSource) string {
	rows := make([]string, 0, len(sources))
	for _, source := range sources {
		rows = append(rows, strings.Join([]string{source.Variant, source.Kind, source.Path, source.SHA256}, "\x00")+"\x00")
	}
	slices.Sort(rows)
	digest := sha256.Sum256([]byte("benchmark-harness-sources-v1\x00" + strings.Join(rows, "")))
	return "sha256:" + hex.EncodeToString(digest[:])
}
