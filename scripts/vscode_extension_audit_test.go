package scripts

import (
	"strings"
	"testing"

	"golang.org/x/mod/semver"
)

func TestVSCodeExtensionGlobExcludesAffectedReleases(t *testing.T) {
	t.Parallel()

	var lockfile struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	readJSONConfig(t, "extensions/vscode-lopper/package-lock.json", &lockfile)
	for name, entry := range lockfile.Packages {
		if !strings.HasSuffix("/"+name, "/node_modules/glob") {
			continue
		}
		version := "v" + entry.Version
		if semver.Compare(version, "v13.0.5") >= 0 && semver.Compare(version, "v14.0.5") <= 0 {
			t.Errorf("locked %s version %s is affected by GHSA-qxr8-q827-836c", name, entry.Version)
		}
	}
}
