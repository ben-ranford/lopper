package scripts

import (
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/ben-ranford/lopper/internal/gitexec"
)

func TestReuseControllerRecoversAfterVerifiedInvalidation(t *testing.T) {
	t.Parallel()
	workflow := readReuseControllerAndProof(t)
	step := workflowStepByName(t, workflow.Jobs, "publish", "Revalidate review and publish exact-head result")
	stepEnv, err := json.Marshal(step.Env)
	if err != nil {
		t.Fatal(err)
	}
	script := repoPath(t, "scripts/testdata/reuse_event/bounded_recovery.py")
	command := exec.Command("python3", "-E", "-S", "-B", script, repoPath(t, "scripts"), string(stepEnv))
	command.Env = gitexec.SanitizedEnv()
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("protected recovery regression: %v\n%s", err, output)
	}
}
