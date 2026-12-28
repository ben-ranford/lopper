//go:build !windows

package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestExecutableFixtureCanRunWithPreviousVersionOpen(t *testing.T) {
	dir := t.TempDir()
	const shim = "fixture-tool"
	const mode = 0o700
	writeFixtureFileMode(t, dir, shim, "#!/bin/sh\nexit 1\n", mode)
	target := filepath.Join(dir, shim)
	previous, err := os.OpenFile(target, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := previous.Close(); err != nil {
			t.Error(err)
		}
	})
	writeFixtureFileMode(t, dir, shim, "#!/bin/sh\nprintf ready\n", mode)
	oldInfo, err := previous.Stat()
	if err != nil {
		t.Fatal(err)
	}
	newInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(oldInfo, newInfo) {
		t.Fatal("replaced executable still shares its inode with the open writer")
	}
	if output, err := exec.Command(target).CombinedOutput(); err != nil || string(output) != "ready" {
		t.Fatalf("replacement executable produced %q: %v", output, err)
	}
}
