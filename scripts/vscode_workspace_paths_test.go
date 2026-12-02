package scripts

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

const workspacePathResolutionTestName = "TestVSCodeWorkspacePathResolution"

var workspacePathResolutionOutput []byte
var workspacePathResolutionAssertion error

// Run setup before m.Run so a Node or TypeScript loading error cannot count as
// a reproduced filesystem behavior failure.
func prepareWorkspacePathResolutionProof() error {
	selected, err := regexp.MatchString(strings.Split(flag.Lookup("test.run").Value.String(), "/")[0], workspacePathResolutionTestName)
	if err != nil || !selected || flag.Lookup("test.list").Value.String() != "" {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "--experimental-strip-types", "testdata/vscode-workspace-paths.cjs")
	workspacePathResolutionOutput, workspacePathResolutionAssertion = cmd.CombinedOutput()
	var exitError *exec.ExitError
	if workspacePathResolutionAssertion != nil && (!errors.As(workspacePathResolutionAssertion, &exitError) ||
		exitError.ExitCode() != 1 || !strings.Contains(string(workspacePathResolutionOutput), "LOPPER_WORKSPACE_PATH_ASSERTION")) {
		return fmt.Errorf("run production TypeScript workspace path proof: %w\n%s", workspacePathResolutionAssertion, workspacePathResolutionOutput)
	}
	return nil
}

func TestVSCodeWorkspacePathResolution(t *testing.T) {
	if workspacePathResolutionAssertion != nil {
		t.Fatalf("workspace path behavior: %v\n%s", workspacePathResolutionAssertion, workspacePathResolutionOutput)
	}
	t.Log(string(workspacePathResolutionOutput))
}
