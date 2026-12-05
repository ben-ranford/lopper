//go:build !regressionproof

package swift

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestSwiftNestedCarthageObsoleteCursorYieldsLease(t *testing.T) {
	for _, tc := range []struct {
		name   string
		drain  bool
		cancel bool
	}{
		{name: "normal close failure"},
		{name: "lease requested", drain: true},
		{name: "lease requested during cancellation", drain: true, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.cancel {
				ctx = testutil.CanceledContext()
			}
			readErr := errors.New("obsolete source directory was read")
			closeErr := errors.New("directory close failed")
			directory := &swiftCloseErrorReadDirFile{
				swiftReadDirTestFile: swiftReadDirTestFile{readErr: readErr},
				closeErr:             closeErr,
			}
			owner := &nestedCarthageSourceProbe{confirmed: true}
			ancestor := &nestedCarthageSourceProbe{}
			ownerPath := filepath.Join("project", "library")
			owner.roots = map[string]*nestedCarthageSourceProbe{"project": ancestor, ownerPath: owner}
			obsolete := ownerPath
			for range maxRootCarthageSourceDepth {
				obsolete = filepath.Join(obsolete, "a")
			}
			handles := &rootCarthageSourceHandleBudget{used: rootCarthageSourcePathCost(obsolete)}
			subtree := &rootCarthageSourceSubtree{
				nested: owner, pending: []rootCarthageSourceDirectory{{path: filepath.Join("project", "library", "src"), depth: 1}},
				current: &rootCarthageSourceCursor{
					candidate: rootCarthageSourceDirectory{path: obsolete, depth: maxRootCarthageSourceDepth},
					directory: directory, handles: handles, cost: handles.used,
				},
			}
			options := rootCarthageSourceResumeOptions{drainForLease: tc.drain, remaining: 2, budget: 1}
			found, entries, _, blocked, drained, err := advanceResumedRootCarthageSourceSubtree(ctx, nil, subtree, handles, options)
			if found || entries != 0 || blocked || drained != tc.drain || !errors.Is(err, closeErr) || errors.Is(err, readErr) ||
				errors.Is(err, context.Canceled) != tc.cancel || !directory.closed || handles.used != 0 ||
				subtree.current != nil || !subtree.unresolved() || ancestor.confirmed {
				t.Fatalf("obsolete cursor yielded found=%v entries=%d drained=%v handles=%d error=%v unresolved=%v",
					found, entries, drained, handles.used, err, subtree.unresolved())
			}
		})
	}
}

func TestSwiftNestedCarthageDrainedSourceKeepsEligiblePendingSearch(t *testing.T) {
	source := filepath.Join(t.TempDir(), "main.swift")
	testutil.MustWriteFile(t, source, "let value = 42\n")
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	ancestor := &nestedCarthageSourceProbe{}
	owner := &nestedCarthageSourceProbe{
		roots: map[string]*nestedCarthageSourceProbe{"project": ancestor},
	}
	ownerPath := filepath.Join("project", "library")
	owner.roots[ownerPath] = owner
	deep := ownerPath
	for range maxRootCarthageSourceDepth {
		deep = filepath.Join(deep, "a")
	}
	directory := &swiftCloseTrackingReadDirFile{
		swiftReadDirTestFile: swiftReadDirTestFile{entries: []fs.DirEntry{fs.FileInfoToDirEntry(info)}, readErr: io.EOF},
	}
	handles := &rootCarthageSourceHandleBudget{used: rootCarthageSourcePathCost(deep)}
	subtree := &rootCarthageSourceSubtree{
		nested: owner, pending: []rootCarthageSourceDirectory{{path: filepath.Join(ownerPath, "src"), depth: 1}},
		current: &rootCarthageSourceCursor{
			candidate: rootCarthageSourceDirectory{path: deep, depth: maxRootCarthageSourceDepth},
			directory: directory, handles: handles, cost: handles.used,
		},
	}
	found, entries, complete, err := drainRootCarthageSourceCursor(t.Context(), nil, subtree, handles, 2)
	if err != nil || found || entries != 1 || complete || !subtree.unresolved() ||
		!directory.closed || handles.used != 0 || ancestor.confirmed || !owner.confirmed {
		t.Fatalf("drained source yielded found=%v entries=%d complete=%v owner=%v ancestor=%v handles=%d error=%v",
			found, entries, complete, owner.confirmed, ancestor.confirmed, handles.used, err)
	}
}
