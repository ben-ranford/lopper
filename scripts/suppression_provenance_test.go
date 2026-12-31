package scripts

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestSuppressionProvenanceNodeSuite(t *testing.T) {
	runSuppressionProvenanceNode(t, "--test", "suppression_provenance.test.js")
}

func TestSuppressionProvenanceGitTimeoutReportsStage(t *testing.T) {
	t.Parallel()
	runSuppressionProvenanceNode(t, "--eval", `
		const assert = require('node:assert/strict');
		const childProcess = require('node:child_process');
		const { gitBlobIdentity } = require('./queue_me_git_object');
		require('node:os').platform = () => 'linux';
		childProcess.spawnSync = () => ({ error: { code: 'ETIMEDOUT' }, status: null });
		assert.throws(
			() => gitBlobIdentity(Buffer.from('caption')),
			/Git object verification timed out during backend admission/,
		);
	`)
}

func runSuppressionProvenanceNode(t *testing.T, args ...string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is required to verify suppression artifact provenance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, node, args...)
	command.Dir = repoPath(t, "scripts")
	command.WaitDelay = 5 * time.Second
	if output, err := command.CombinedOutput(); err != nil {
		if contextErr := ctx.Err(); contextErr != nil {
			t.Fatalf("suppression provenance regressions did not finish: %v (%v)\n%s", contextErr, err, output)
		}
		t.Fatalf("suppression provenance regressions failed: %v\n%s", err, output)
	}
}
