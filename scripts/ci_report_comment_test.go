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
			root := t.TempDir()
			reports := filepath.Join(root, "pr-report-inputs")
			if err := os.Mkdir(reports, 0o700); err != nil {
				t.Fatal(err)
			}
			if tt.status != "" {
				if err := os.WriteFile(filepath.Join(reports, "coverage-status.txt"), []byte(tt.status), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.enabled == "true" {
				if err := os.WriteFile(filepath.Join(reports, "coverage-total.txt"), []byte("97.50\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			script := "const core = {setOutput(key, value) { if (key !== 'enabled') throw Error(key); process.stdout.write(value); }};\n" +
				"(async () => {\n" + render.With["script"] + "\n})().catch(err => { console.error(err); process.exitCode = 1; });"
			cmd := exec.CommandContext(t.Context(), "node", "-e", script)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "RUNNER_TEMP="+root, "COVERAGE_MIN=98", "COVERAGE_PACKAGE_MIN=98")
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != tt.enabled {
				t.Fatalf("publication enabled = %q, want %q: %v", out, tt.enabled, err)
			}
			if tt.enabled == "true" {
				body, err := os.ReadFile(filepath.Join(root, "coverage-pr-comment.md"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(body), "Actual total: 97.50%") {
					t.Fatal("rendered report is missing the coverage total")
				}
				assertRenderedMarkedPRCommentPublishes(t, publish, root)
			}
		})
	}
}
