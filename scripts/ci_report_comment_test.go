package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoverageCommentDistinguishesMissingPassingAndFailingReports(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	render := workflowStepByName(t, workflow.Jobs, "publish-pr-reports", "Render coverage comment")
	publish := workflowStepByName(t, workflow.Jobs, "publish-pr-reports", "Comment on coverage failure")
	if publish.With["marker"] != "<!-- lopper-coverage-failure -->" {
		t.Fatalf("unexpected coverage marker: %q", publish.With["marker"])
	}
	if !strings.Contains(publish.If, "steps.render_coverage.outputs.enabled != ''") || publish.With["enabled"] != "${{ steps.render_coverage.outputs.enabled }}" {
		t.Fatal("coverage publication requires a known result")
	}

	for _, tt := range []struct{ name, status, enabled string }{
		{"missing", "", ""}, {"passing", "0", "false"}, {"failing", "1", "true"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkCoverageComment(t, render, publish, tt.status, tt.enabled)
		})
	}
}

func checkCoverageComment(t *testing.T, render, publish workflowStepConfig, status, enabled string) {
	t.Helper()
	root := t.TempDir()
	reports := filepath.Join(root, "pr-report-inputs")
	if err := os.Mkdir(reports, 0o700); err != nil {
		t.Fatal(err)
	}
	if status != "" {
		writeFixtureFileMode(t, reports, "coverage-status.txt", status, 0o600)
	}
	if enabled == "true" {
		writeFixtureFileMode(t, reports, "coverage-total.txt", "97.50\n", 0o600)
	}
	script := "const core = {setOutput(key, value) { if (key !== 'enabled') throw Error(key); process.stdout.write(value); }};\n" +
		"(async () => {\n" + render.With["script"] + "\n})().catch(err => { console.error(err); process.exitCode = 1; });"
	cmd := exec.CommandContext(t.Context(), "node", "-e", script)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "RUNNER_TEMP="+root, "COVERAGE_MIN=98", "COVERAGE_PACKAGE_MIN=98")
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != enabled {
		t.Fatalf("publication enabled = %q, want %q: %v", out, enabled, err)
	}
	if enabled != "true" {
		return
	}
	body := readFile(t, filepath.Join(root, "coverage-pr-comment.md"))
	if !strings.Contains(body, "Actual total: 97.50%") {
		t.Fatal("rendered report is missing the coverage total")
	}
	assertRenderedMarkedPRCommentPublishes(t, publish, root)
}
