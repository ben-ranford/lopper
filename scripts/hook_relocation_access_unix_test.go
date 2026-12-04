//go:build unix

package scripts

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRepairRelocatedHookPreservesSharedConfigGroup(t *testing.T) {
	original := newHookFixture(t)
	repo := filepath.Join(filepath.Dir(original), "moved")
	if err := os.Rename(original, repo); err != nil {
		t.Fatal(err)
	}
	common := hookCommonDirectory(t, repo)
	probe := filepath.Join(common, "new-file-group")
	writeFile(t, probe, "")
	naturalGroup, _ := hookConfigAccess(t, probe)
	config := filepath.Join(common, "config")
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	group := naturalGroup
	for _, candidate := range groups {
		if candidate != naturalGroup && os.Chown(config, -1, candidate) == nil {
			group = candidate
			break
		}
	}
	if group == naturalGroup {
		t.Skip("needs a supplemental group that can own the shared config")
	}
	const mode = 0o640
	if err := os.Chmod(config, mode); err != nil {
		t.Fatal(err)
	}

	runCommand(t, repo, "make", "hooks-repair")
	actualGroup, actualMode := hookConfigAccess(t, config)
	if actualGroup != group || actualMode != mode {
		t.Fatalf("repair changed shared config access to group %d mode %04o, want group %d mode %04o",
			actualGroup, actualMode, group, mode)
	}
}

func hookConfigAccess(t *testing.T, path string) (int, os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	attributes, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat for %s did not report Unix ownership", path)
	}
	return int(attributes.Gid), info.Mode().Perm()
}
