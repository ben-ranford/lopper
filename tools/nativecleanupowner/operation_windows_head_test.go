//go:build windows

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsProofOwnerReportsSubjectPreparation(t *testing.T) {
	for _, tc := range []struct{ name, contents, operation string }{
		{"missing", "", "read allocation record"},
		{"malformed", "{", "decode allocation record"},
		{"unready", `{"state":"registered"}`, "validate allocation state"},
		{"missing Go", `{"state":"ready"}`, "start subject Go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newSubjectPreparationDriver(t, tc.contents)
			r := d.startSubject(context.Background())
			if r.Err == nil || !strings.HasPrefix(r.Err.Error(), "startup [subject-prepare]: "+tc.operation+": ") {
				t.Fatalf("subject preparation error = %v", r.Err)
			}
			if tc.name == "missing" && !errors.Is(r.Err, fs.ErrNotExist) {
				t.Fatalf("lost underlying allocation error: %v", r.Err)
			}
			if r.Joined || r.CollectedExit || r.Status != -1 || d.joinPath != "" {
				t.Fatalf("subject result was reported before completion: %+v", r)
			}
		})
	}
}

func newSubjectPreparationDriver(t *testing.T, contents string) *driver {
	t.Helper()
	d := nativeTestDriver(t)
	d.cfg.Subject = d.cfg.Root
	d.goTool = filepath.Join(d.cfg.Root, "missing-go.exe")
	d.allocationPath = filepath.Join(d.cfg.Root, "allocation.json")
	if contents == "" {
		return d
	}
	if err := os.WriteFile(d.allocationPath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return d
}
