package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ben-ranford/lopper/internal/safeio"
)

// dashboardPathWithinRoot applies the same volume-aware containment rule to
// dashboard output roots and remote checkout roots.
func dashboardPathWithinRoot(rootAbs, targetAbs string) (bool, error) {
	if dashboardPathsUseDifferentWindowsVolumes(rootAbs, targetAbs) {
		return false, nil
	}
	within, err := safeio.LexicallyWithinRoot(rootAbs, targetAbs)
	if err != nil {
		return false, fmt.Errorf("compute relative dashboard path: %w", err)
	}
	return within, nil
}

func dashboardPathWithinDir(rootAbs, targetAbs string) bool {
	within, err := dashboardPathWithinRoot(rootAbs, targetAbs)
	return err == nil && within
}

func dashboardPathsUseDifferentWindowsVolumes(rootAbs, targetAbs string) bool {
	rootVolume := dashboardPathVolumeName(rootAbs)
	targetVolume := dashboardPathVolumeName(targetAbs)
	return rootVolume != "" && targetVolume != "" && rootVolume != targetVolume
}

func dashboardPathVolumeName(path string) string {
	volume := filepath.VolumeName(path)
	if volume == "" && len(path) >= 2 && path[1] == ':' {
		drive := path[0]
		if ('a' <= drive && drive <= 'z') || ('A' <= drive && drive <= 'Z') {
			volume = path[:2]
		}
	}
	return strings.ToLower(volume)
}
