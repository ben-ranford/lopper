package thresholds

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ben-ranford/lopper/internal/safeio"
)

func resolveConfigPath(repoPath, explicitPath string) (string, bool, error) {
	if explicitPath != "" {
		if _, remote := parseRemoteURL(explicitPath); remote {
			return "", false, fmt.Errorf("remote policy locations are disabled: %s", explicitPath)
		}
		candidate := explicitPath
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(repoPath, candidate)
		}
		candidate = filepath.Clean(candidate)
		if _, err := os.Stat(candidate); err != nil {
			if os.IsNotExist(err) {
				return "", false, fmt.Errorf("config file not found: %s", candidate)
			}
			return "", false, fmt.Errorf(readConfigFileErrFmt, candidate, err)
		}
		return candidate, true, nil
	}

	for _, name := range []string{".lopper.yml", ".lopper.yaml", "lopper.json"} {
		candidate := filepath.Join(repoPath, name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, true, nil
		} else if err != nil && !os.IsNotExist(err) {
			return "", false, fmt.Errorf(readConfigFileErrFmt, candidate, err)
		}
	}

	return "", false, nil
}

func isPathUnderRoot(rootPath, targetPath string) bool {
	within, err := safeio.LexicallyWithinRoot(rootPath, targetPath)
	return err == nil && within
}
