package swift

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestSwiftCarthageSelectionDoesNotUseIncompleteDirectoryPrefix(t *testing.T) {
	repo := t.TempDir()
	var entries []fs.DirEntry
	for _, name := range []string{"source.swift", "a.txt", "b.txt", "c.txt"} {
		path := filepath.Join(repo, name)
		testutil.MustWriteFile(t, path, "fixture\n")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, fs.FileInfoToDirEntry(info))
	}
	directoryInfo, err := os.Stat(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		budget int
		found  bool
	}{
		{name: "truncated", budget: len(entries) - 1},
		{name: "unconfirmed EOF", budget: len(entries)},
		{name: "complete", budget: len(entries) + 1, found: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				ordered := slices.Clone(entries)
				if reverse {
					slices.Reverse(ordered)
				}
				assertCarthagePrefixProbe(t, directoryInfo, ordered, test.budget, test.found)
			}
		})
	}
}

func assertCarthagePrefixProbe(t *testing.T, info fs.FileInfo, entries []fs.DirEntry, budget int, wantFound bool) {
	t.Helper()
	directory := &swiftOrderedReadDirFile{swiftInfoReadDirFile: swiftInfoReadDirFile{info: info}, remaining: entries}
	root := &swiftEMFILEProbeRoot{info: info, directory: directory}
	found, seen, err := probeSwiftSourceWithinTrustedRoot(context.Background(), root, ".", budget)
	validError := err == nil
	if !wantFound {
		validError = swiftProbeIncomplete(err)
	}
	if !validError || found != wantFound || seen != min(budget, len(entries)) || !directory.closed {
		t.Errorf("entries %v: found=%v, seen=%d, closed=%v, error=%v", entries, found, seen, directory.closed, err)
	}
}

type swiftOrderedReadDirFile struct {
	swiftInfoReadDirFile
	remaining []fs.DirEntry
}

func (f *swiftOrderedReadDirFile) ReadDir(count int) ([]fs.DirEntry, error) {
	if count <= 0 {
		return nil, fs.ErrInvalid
	}
	if len(f.remaining) == 0 {
		return nil, io.EOF
	}
	entries := f.remaining[:min(count, len(f.remaining))]
	f.remaining = f.remaining[len(entries):]
	return entries, nil
}
