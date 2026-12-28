package scripts

import (
	"strings"
	"testing"
)

func TestActRunnerUsesDockerHostArchitecture(t *testing.T) {
	config := readConfig(t, ".actrc")
	foundRunner := false
	for line := range strings.SplitSeq(config, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if fields[0] == "--container-architecture" || strings.HasPrefix(fields[0], "--container-architecture=") {
			t.Fatalf("act overrides Docker's native runner architecture: %s", line)
		}
		if len(fields) == 2 && fields[0] == "-P" && strings.HasPrefix(fields[1], "ubuntu-latest=catthehacker/ubuntu:") {
			foundRunner = true
		}
	}
	if !foundRunner {
		t.Fatal("local CI needs the multi-platform Ubuntu runner image")
	}
}
