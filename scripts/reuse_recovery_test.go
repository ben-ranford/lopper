package scripts

import (
	"os/exec"
	"testing"

	"github.com/ben-ranford/lopper/internal/gitexec"
)

func TestReuseControllerRecoversAfterVerifiedInvalidation(t *testing.T) {
	t.Parallel()
	script := repoPath(t, "scripts/testdata/reuse_event/bounded_recovery.py")
	command := exec.Command("python3", "-E", "-S", "-B", script, repoPath(t, "scripts"))
	command.Env = gitexec.SanitizedEnv()
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("protected recovery regression: %v\n%s", err, output)
	}
}
