package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMarkedPRCommentLifecycle(t *testing.T) {
	command := exec.CommandContext(t.Context(), "node", "--test", "testdata/pr_comment/sync.test.cjs")
	command.Dir = repoPath(t, "scripts")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("marked comment lifecycle: %v\n%s", err, output)
	}
}

func TestMarkedPRCommentActionEntrypoint(t *testing.T) {
	assertMarkedPRCommentPublishes(t, repoPath(t, "scripts/testdata/pr_comment/body.md"), "<!-- sample -->", "false")
}

func assertRenderedMarkedPRCommentPublishes(t *testing.T, caller workflowStepConfig, runnerTemp string) {
	t.Helper()
	bodyPath, ok := strings.CutPrefix(caller.With["body-file"], "${{ runner.temp }}/")
	if !ok || bodyPath == "" {
		t.Fatalf("unexpected body-file for %s: %q", caller.Name, caller.With["body-file"])
	}
	assertMarkedPRCommentPublishes(t, filepath.Join(runnerTemp, filepath.FromSlash(bodyPath)), caller.With["marker"], caller.With["check-open"])
}

func assertMarkedPRCommentPublishes(t *testing.T, bodyPath, marker, checkOpen string) {
	t.Helper()
	const actionDir = ".github/actions/sync-pr-comment"
	var action struct {
		Inputs map[string]struct{ Default string }
		Runs   struct {
			Using string
			Steps []workflowStepConfig
		}
	}
	if err := yaml.Unmarshal([]byte(readConfig(t, actionDir+"/action.yml")), &action); err != nil {
		t.Fatal(err)
	}
	if action.Runs.Using != "composite" || len(action.Runs.Steps) != 1 {
		t.Fatal("expected one composite action step")
	}
	step := action.Runs.Steps[0]
	if !regexp.MustCompile(`^actions/github-script@[0-9a-f]{40}$`).MatchString(step.Uses) {
		t.Fatalf("unexpected script action %q", step.Uses)
	}
	wrapper := filepath.Join(t.TempDir(), "entry.cjs")
	source := "module.exports = async (github, context, core) => {\n" + step.With["script"] + "\n};"
	if err := os.WriteFile(wrapper, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if checkOpen == "" {
		checkOpen = action.Inputs["check-open"].Default
	}
	values := map[string]string{
		"${{ github.action_path }}": repoPath(t, actionDir),
		"${{ inputs.pull-number }}": "7",
		"${{ inputs.marker }}":      marker,
		"${{ inputs.body-file }}":   bodyPath,
		"${{ inputs.enabled }}":     "true",
		"${{ inputs.check-open }}":  checkOpen,
	}
	command := exec.CommandContext(t.Context(), "node", repoPath(t, "scripts/testdata/pr_comment/action.cjs"), wrapper, bodyPath, checkOpen)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot")}
	for key, expression := range step.Env {
		value, ok := values[expression]
		if !ok {
			t.Fatalf("unknown action expression for %s: %q", key, expression)
		}
		command.Env = append(command.Env, key+"="+value)
	}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("marked comment action: %v\n%s", err, output)
	}
}
