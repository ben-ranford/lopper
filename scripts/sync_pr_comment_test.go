package scripts

import (
	"os/exec"
	"testing"
)

func TestMarkedPRCommentLifecycle(t *testing.T) {
	command := exec.CommandContext(t.Context(), "node", "--test", "testdata/pr_comment/sync.test.cjs")
	command.Dir = repoPath(t, "scripts")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("marked comment lifecycle: %v\n%s", err, output)
	}
}
