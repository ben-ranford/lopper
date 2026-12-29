package scripts

import (
	"os/exec"
	"testing"
)

// Run the exact archived native Ruby fixture corpus through the shipped provider
// on every existing CI platform that has the authenticated Node runtime.
func TestRubyNativeSuppressionProvider(t *testing.T) {
	node := queueLifecycleNode(t)
	command := exec.Command(node, "--test", "ruby_native_provider.test.js")
	command.Dir = repoPath(t, "scripts")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Ruby native evidence tests: %v\n%s", err, output)
	}
}
