package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalActGoTestsUseOrdinaryDACPermissions(t *testing.T) {
	for _, tt := range []struct {
		name, kernel, uid, act string
		drop                   bool
	}{
		{"local Linux root", "Linux", "0", "true", true},
		{"local Linux user", "Linux", "1001", "true", false},
		{"hosted", "Linux", "0", "", false},
		{"macOS host", "Darwin", "0", "true", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bin := t.TempDir()
			writeExecutableFile(t, filepath.Join(bin, "uname"), "#!/bin/sh\necho "+tt.kernel+"\n")
			writeExecutableFile(t, filepath.Join(bin, "id"), "#!/bin/sh\necho "+tt.uid+"\n")
			command := exec.CommandContext(t.Context(), "make", "-n", "test-lockfiledrift-head", "ACT="+tt.act)
			command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			command.Dir = repoPath(t, ".")
			out, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("dry run: %v\n%s", err, out)
			}
			const limits = "-exec '/usr/bin/setpriv --bounding-set=-dac_override,-dac_read_search --'"
			if strings.Contains(string(out), limits) != tt.drop || !strings.Contains(string(out), "go test") {
				t.Fatalf("unexpected Go test command for %s:\n%s", tt.name, out)
			}
		})
	}
}
