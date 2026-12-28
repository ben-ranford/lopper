//go:build !regressionproof

package swift

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/ben-ranford/lopper/internal/language"
	"github.com/ben-ranford/lopper/internal/safeio"
	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestSwiftCarthageOversizedDiscoveryIsInconclusiveAcrossCreationOrders(t *testing.T) {
	paths := []string{carthageManifestName, "zz-application.swift"}
	for index := range maxRootCarthageSourceTraversalEntries + 3 {
		paths = append(paths, fmt.Sprintf("file-%04d.txt", index))
	}
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("reverse=%v", reverse), func(t *testing.T) {
			repo := t.TempDir()
			ordered := slices.Clone(paths)
			if reverse {
				slices.Reverse(ordered)
			}
			for _, name := range ordered {
				testutil.MustWriteFile(t, filepath.Join(repo, name), "fixture\n")
			}
			assertIncompleteCarthageSelection(t, repo)
		})
	}
}

func assertIncompleteCarthageSelection(t *testing.T, repo string) {
	t.Helper()
	ctx := context.Background()
	adapter := NewAdapter()
	detection, err := adapter.DetectWithConfidence(ctx, repo)
	if err != nil || detection.Matched || detection.Confidence != 0 || len(detection.Roots) != 0 || !detection.Incomplete {
		t.Fatalf("detection = %#v, %v, want incomplete without an inferred Carthage match", detection, err)
	}
	registry := language.NewRegistry()
	if err := registry.Register(adapter); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{language.Auto, language.All} {
		_, err := registry.Resolve(ctx, repo, mode)
		if !errors.Is(err, language.ErrNoMatch) || !strings.Contains(err.Error(), "incomplete source discovery: swift") {
			t.Fatalf("%s selection = %v, want incomplete no-match evidence", mode, err)
		}
	}
	candidates, err := registry.Resolve(ctx, repo, adapter.ID())
	if err != nil || len(candidates) != 1 || !candidates[0].Detection.Incomplete {
		t.Fatalf("explicit Swift selection = %#v, %v", candidates, err)
	}
}

func TestSwiftCarthageNestedRootsResumeAndShareCompletedEvidence(t *testing.T) {
	repo := t.TempDir()
	parent := filepath.Join(repo, "a-parent")
	child := filepath.Join(parent, "nested")
	empty := filepath.Join(repo, "z-empty")
	// The child consumes more than its first fair share. Parent and empty
	// roots leave budget for resuming it, without listing the child twice.
	const files = 1500
	writeSwiftProbeFiles(t, child, files, true)
	if err := os.Mkdir(empty, 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := safeio.OpenRootNoFollow(repo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	_, subtrees := nestedCarthageSourceSubtrees(repo, []string{parent, child, empty})
	_, entries, err := findSwiftSourceWithinResumableSubtrees(ctx, root, subtrees, maxNestedCarthageSourceTraversalEntries)
	if err != nil || entries != files+2 || !subtrees[0].nested.confirmed || !subtrees[1].nested.confirmed {
		t.Fatalf("nested evidence examined %d entries, want exactly %d, error=%v", entries, files+2, err)
	}
	detection := language.Detection{}
	roots := make(map[string]struct{})
	err = applyCarthageDetectionRoots(ctx, repo, &detection, roots, map[string]int{parent: 10, child: 10, empty: 10}, nil)
	if err != nil || !detection.Matched || detection.Incomplete || detection.Confidence != 20 || !rootsContain(roots, parent) || !rootsContain(roots, child) || rootsContain(roots, empty) {
		t.Fatalf("reused nested detection = %#v, roots=%v, error=%v", detection, roots, err)
	}
}

func TestSwiftCarthageConfirmedChildKeepsShallowAncestorSearch(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("reverse=%v", reverse), func(t *testing.T) {
			repo := t.TempDir()
			parent := filepath.Join(repo, "a-application")
			child := filepath.Join(parent, "b-library")
			deep := child
			for range maxRootCarthageSourceDepth {
				deep = filepath.Join(deep, "a")
			}
			shallow := filepath.Join(child, "z-client", "main.swift")
			paths := []string{
				filepath.Join(parent, carthageManifestName), filepath.Join(parent, carthageResolvedName),
				filepath.Join(child, carthageManifestName), filepath.Join(child, carthageResolvedName),
				filepath.Join(deep, carthageManifestName), filepath.Join(deep, carthageResolvedName),
				filepath.Join(deep, "main.swift"), shallow,
			}
			if reverse {
				slices.Reverse(paths)
			}
			for _, path := range paths {
				content := "github \"project/library\" \"1.0.0\"\n"
				if filepath.Ext(path) == swiftSourceExtension {
					content = "let value = 42\n"
				}
				testutil.MustWriteFile(t, path, content)
			}
			// The general walk reaches all three Cartfiles, then uses its
			// file budget before either source. The nested walk can use the
			// deep source for the child only. The parent needs the shallow one.
			writeSwiftProbeFiles(t, filepath.Join(deep, "a-assets"), maxDetectFiles, false)
			assertCarthageProjectRoots(t, repo, parent, child, deep)

			if err := os.Remove(shallow); err != nil {
				t.Fatal(err)
			}
			assertCarthageProjectRoots(t, repo, child, deep)
		})
	}
}

func assertCarthageProjectRoots(t *testing.T, repo string, want ...string) {
	t.Helper()
	detection, err := NewAdapter().DetectWithConfidence(t.Context(), repo)
	if err != nil || !detection.Matched || detection.Incomplete ||
		detection.Confidence != 20*len(want) || !slices.Equal(detection.Roots, want) {
		t.Fatalf("detection = %#v, %v, want complete roots %v", detection, err, want)
	}
}

func TestSwiftNestedCarthageSpendsBudgetAcrossSiblingDirectories(t *testing.T) {
	repo := t.TempDir()
	packagePath := filepath.Join(repo, "app")
	empty := filepath.Join(repo, "empty")
	if err := os.Mkdir(empty, 0o750); err != nil {
		t.Fatal(err)
	}
	const budget = 32
	writeSwiftProbeFiles(t, filepath.Join(packagePath, "a-assets"), budget, false)
	// No conventional directory name is required to find a completed source listing.
	sourceDirectory := filepath.Join(packagePath, "b-client", "lib")
	writeSwiftProbeFiles(t, sourceDirectory, 0, true)
	writeSwiftProbeFiles(t, filepath.Join(packagePath, "c-assets"), budget, false)
	root, err := safeio.OpenRootNoFollow(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	_, subtrees := nestedCarthageSourceSubtrees(repo, []string{packagePath, empty})
	_, entries, err := findSwiftSourceWithinResumableSubtrees(t.Context(), root, subtrees, budget)
	if err != nil || entries > budget || !subtrees[0].nested.confirmed || subtrees[1].nested.confirmed {
		t.Fatalf("sibling search read %d entries, confirmed %v and %v, error %v", entries, subtrees[0].nested.confirmed, subtrees[1].nested.confirmed, err)
	}
}

func TestSwiftNestedCarthageCorroboratesParentWithUnfinishedSibling(t *testing.T) {
	repo := t.TempDir()
	parent := filepath.Join(repo, "parent")
	child := filepath.Join(parent, "nested")
	writeSwiftProbeFiles(t, filepath.Join(parent, "assets"), maxNestedCarthageSourceTraversalEntries, false)
	writeSwiftProbeFiles(t, child, 0, true)
	detection := language.Detection{}
	roots := make(map[string]struct{})
	err := applyCarthageDetectionRoots(t.Context(), repo, &detection, roots, map[string]int{parent: 10, child: 10}, nil)
	if err != nil || detection.Incomplete || !rootsContain(roots, parent) || !rootsContain(roots, child) {
		t.Fatalf("confirmed parent and child = %#v, roots=%v, error=%v", detection, roots, err)
	}
}

func TestSwiftNestedCarthageCancellationReleasesCorroboratedSibling(t *testing.T) {
	directory := &swiftCloseTrackingReadDirFile{}
	handles := &rootCarthageSourceHandleBudget{used: 1}
	sibling := &rootCarthageSourceSubtree{
		current: &rootCarthageSourceCursor{directory: directory, handles: handles, cost: 1},
		nested:  &nestedCarthageSourceProbe{confirmed: true},
	}
	_, entries, err := findSwiftSourceWithinResumableSubtrees(testutil.CanceledContext(), nil, []*rootCarthageSourceSubtree{sibling}, 1)
	if !errors.Is(err, context.Canceled) || entries != 0 || !directory.closed || handles.used != 0 {
		t.Fatalf("canceled corroborated sibling read %d entries, closed=%v, handles=%d, error=%v", entries, directory.closed, handles.used, err)
	}
}

func TestSwiftNestedCarthageProbeSkipsUnavailableCandidates(t *testing.T) {
	for _, kind := range []string{"missing", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			repo := t.TempDir()
			candidate := filepath.Join(repo, "candidate")
			if kind == "symlink" {
				outside := t.TempDir()
				testutil.MustWriteFile(t, filepath.Join(outside, swiftMainFileName), "import Foundation\n")
				if err := os.Symlink(outside, candidate); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}

			var detection language.Detection
			roots := make(map[string]struct{})
			err := applyCarthageDetectionRoots(t.Context(), repo, &detection, roots, map[string]int{candidate: 10}, nil)
			if err != nil || detection.Matched || detection.Incomplete || len(roots) != 0 {
				t.Fatalf("%s nested candidate = %#v, roots=%v, error=%v", kind, detection, roots, err)
			}
		})
	}
}

func TestSwiftNestedCarthageProbeKeepsResourceExhaustionIncomplete(t *testing.T) {
	probe := &nestedCarthageSourceProbe{}
	subtree := &rootCarthageSourceSubtree{
		pending: []rootCarthageSourceDirectory{{path: "candidate"}},
		nested:  probe,
	}
	root := &swiftEMFILEProbeRoot{openErr: syscall.EMFILE}

	found, entries, err := findSwiftSourceWithinResumableSubtrees(t.Context(), root, []*rootCarthageSourceSubtree{subtree}, 1)
	if err != nil || found || probe.confirmed || !probe.incomplete || entries != 0 {
		t.Fatalf("resource exhaustion = found=%v, probe=%#v, entries=%d, error=%v", found, probe, entries, err)
	}
}

func TestSwiftNestedCarthageProbeReportsExhaustedSharedBudget(t *testing.T) {
	repo := t.TempDir()
	child := filepath.Join(repo, "nested")
	writeSwiftProbeFiles(t, child, maxNestedCarthageSourceTraversalEntries, true)
	detection := language.Detection{}
	roots := make(map[string]struct{})
	err := applyCarthageDetectionRoots(context.Background(), repo, &detection, roots, map[string]int{child: 10}, nil)
	if err != nil || !detection.Incomplete || detection.Matched || len(roots) != 0 {
		t.Fatalf("exhausted nested probe = %#v, roots=%v, error=%v", detection, roots, err)
	}
}

func TestSwiftCarthageProbeCancellationAfterReadClosesDirectory(t *testing.T) {
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Run("root", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		directory := &swiftCancelOnReadDirectory{swiftInfoReadDirFile: swiftInfoReadDirFile{info: info}, cancel: cancel}
		root := &swiftEMFILEProbeRoot{info: info, directory: directory}
		found, entries, err := probeSwiftSourceWithinTrustedRoot(ctx, root, ".", 1)
		if !errors.Is(err, context.Canceled) || found || entries != 1 || !directory.closed {
			t.Fatalf("post-read cancellation = found=%v, entries=%d, closed=%v, error=%v", found, entries, directory.closed, err)
		}
	})
	t.Run("child cursor", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		directory := &swiftCancelOnReadDirectory{swiftInfoReadDirFile: swiftInfoReadDirFile{info: info}, cancel: cancel}
		handles := &rootCarthageSourceHandleBudget{used: 1}
		cursor := &rootCarthageSourceCursor{directory: directory, handles: handles, cost: 1}
		found, _, _, entries, err := advanceRootCarthageSourceCursor(ctx, nil, cursor, handles, 1)
		if !errors.Is(err, context.Canceled) || found || entries != 1 || !directory.closed || handles.used != 0 {
			t.Fatalf("post-read cancellation = found=%v, entries=%d, closed=%v, handles=%d, error=%v", found, entries, directory.closed, handles.used, err)
		}
	})
}

type swiftCancelOnReadDirectory struct {
	swiftInfoReadDirFile
	cancel context.CancelFunc
}

func (f *swiftCancelOnReadDirectory) ReadDir(int) ([]fs.DirEntry, error) {
	f.cancel()
	return []fs.DirEntry{fs.FileInfoToDirEntry(f.info)}, nil
}

func TestSwiftCarthageProbeStopsWhenReadMakesNoProgress(t *testing.T) {
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := &swiftInfoReadDirFile{info: info}
	root := &swiftEMFILEProbeRoot{info: info, directory: directory}
	found, entries, err := probeSwiftSourceWithinTrustedRoot(t.Context(), root, ".", 1)
	if !errors.Is(err, io.ErrNoProgress) || found || entries != 0 || !directory.closed {
		t.Fatalf("no progress = found=%v, entries=%d, closed=%v, error=%v", found, entries, directory.closed, err)
	}
}
