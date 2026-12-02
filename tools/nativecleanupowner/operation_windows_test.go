//go:build windows

package main

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsProofOwnerIdentifiesMissingPolicyInput(t *testing.T) {
	d := nativeTestDriver(t)
	d.cfg.Manifest = filepath.Join(d.cfg.Root, "custody.json")
	d.cfg.Verifier = filepath.Join(d.cfg.Root, "bin", "nativecleanupcheck.exe")
	err := d.initialPolicy(context.Background())
	if !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "check custody manifest path: ") {
		t.Fatalf("missing manifest diagnostic = %v", err)
	}
	if !d.retentionRequired || d.joinPath != "" {
		t.Fatal("missing policy input admitted a subject result")
	}
}
