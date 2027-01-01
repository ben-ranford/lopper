package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const runtimeScopePredicate = `!contains(fromJSON('["docs","workflow","action"]'), steps.ci_scope.outputs.scope)`
const actionScopePredicate = `!contains(fromJSON('["docs","workflow","code"]'), steps.ci_scope.outputs.scope)`
const actionProofScopeCondition = "${{ github.job != 'action-windows-provider-proof' || " + actionScopePredicate + " }}"

func scopeCondition(prior, predicate string) string {
	if prior == "" {
		return "${{ " + predicate + " }}"
	}
	return "${{ (" + strings.TrimSuffix(strings.TrimPrefix(prior, "${{ "), " }}") + ") && (" + predicate + ") }}"
}

func TestCIChangeScopeUsesProtectedBaseAndExactInputs(t *testing.T) {
	t.Parallel()
	var ci, reusable, windows workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &ci)
	readYAMLConfig(t, ".github/workflows/ci-tests.yml", &reusable)
	readYAMLConfig(t, ".github/workflows/windows-runtime.yml", &windows)
	policy := workflowStepByName(t, ci.Jobs, "verify-checks", "Determine exact change scope")
	assertWorkflowStepEnv(t, policy, "exact scope", map[string]string{
		"CI_SCOPE_EVENT": "${{ github.event_name }}", "CI_SCOPE_BASE": "${{ github.event.pull_request.base.sha }}",
		"CI_SCOPE_REPOSITORY": "${{ github.repository }}", "CI_SCOPE_BASE_REPOSITORY": "${{ github.event.pull_request.base.repo.full_name }}",
		"CI_SCOPE_BASE_REF": "${{ github.event.pull_request.base.ref }}",
		"CI_SCOPE_HEAD":     "${{ github.event.pull_request.head.sha }}", "CI_SCOPE_MERGE": "${{ github.sha }}",
	})
	assertWorkflowStepRunContainsAll(t, policy, "protected change scope", []string{
		"scope=full", `"${CI_SCOPE_EVENT}" = pull_request`, `-z "${ACT:-}"`,
		`git --no-replace-objects cat-file blob "${CI_SCOPE_BASE}:scripts/ci_change_scope.py"`,
		`--head "${CI_SCOPE_HEAD}" --merge "${CI_SCOPE_MERGE}"`,
		`full|code|workflow|action|docs`, `"$(` + `"$python" -I -S -B`,
	})
	for _, jobName := range []string{"verify-checks", "verify-rolling-checks", "regression-proof-windows",
		"regression-proof-darwin", "native-windows-hook-cleanup", "action-windows-provider-proof", "os-smoke", "vscode-smoke"} {
		job := workflowJobByName(t, ci.Jobs, jobName)
		if job.If != "" {
			t.Fatalf("scoped job %s must retain required job identity", jobName)
		}
		step := workflowStepByName(t, ci.Jobs, jobName, "Determine exact change scope")
		if step.Run != policy.Run || step.ID != policy.ID || step.If != "" {
			t.Fatalf("%s has a different/conditional scope policy", jobName)
		}
	}
	for _, scoped := range []struct {
		jobs map[string]workflowJobConfig
		job  string
	}{
		{reusable.Jobs, "tests"}, {windows.Jobs, "runtime-cancellation"},
	} {
		step := workflowStepByName(t, scoped.jobs, scoped.job, "Determine exact change scope")
		if step.Run != policy.Run || step.ID != policy.ID || step.If != "" {
			t.Fatalf("%s has a different/conditional exact scope policy", scoped.job)
		}
	}
}

func TestCIChangeScopeRetainsFullAndScopedVerification(t *testing.T) {
	t.Parallel()
	var ci, reusable workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &ci)
	readYAMLConfig(t, ".github/workflows/ci-tests.yml", &reusable)
	run := workflowStepByName(t, ci.Jobs, "verify-checks", "Run CI target")
	assertWorkflowStepRunContainsAll(t, run, "all scopes", []string{
		`full) "${LOPPER_CI_MAKE}" ci-checks`,
		`code) "${LOPPER_CI_MAKE}" ci-code-checks`,
		`workflow) "${LOPPER_CI_MAKE}" ci-workflow-checks`,
		`action) "${LOPPER_CI_MAKE}" ci-action-checks`,
		`docs) "${LOPPER_CI_MAKE}" ci-docs-checks`,
		`*) exit 1`,
	})
	for _, name := range []string{"Run coverage gate", "Report repository size and advisory test clones"} {
		step := workflowStepByName(t, ci.Jobs, "verify-checks", name)
		if step.If != scopeCondition("", runtimeScopePredicate) {
			t.Fatalf("%s should only skip a positive non-code scope", name)
		}
	}
	step := workflowStepByName(t, reusable.Jobs, "tests", "Run normal and leak tests")
	if step.If != scopeCondition("", runtimeScopePredicate) {
		t.Fatal("reusable tests must remain applicable on unknown or code changes")
	}
	for _, name := range []string{"Stage PR report inputs", "Upload PR report inputs"} {
		step := workflowStepByName(t, ci.Jobs, "verify-checks", name)
		if strings.Contains(step.If, "ci_scope") {
			t.Fatal("suppression evidence must remain unconditional with respect to scope")
		}
	}
}

func TestCIChangeScopeLoadsBaseObjectNotCandidatePolicy(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatal("Python 3 is required for CI scope tests")
	}
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	step := workflowStepByName(t, workflow.Jobs, "verify-checks", "Determine exact change scope")
	for _, tc := range []struct {
		name       string
		policy     bool
		editPolicy bool
		act        bool
		want       string
	}{
		{"protected docs", true, false, false, "docs"},
		{"candidate tries to narrow policy", true, true, false, "full"},
		{"bootstrap base", false, false, false, "full"},
		{"act simulation", true, false, true, "full"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, base, head, merge := exactScopeFixture(t, tc.policy, tc.editPolicy)
			result := filepath.Join(t.TempDir(), "scope.txt")
			env := map[string]string{
				"CI_SCOPE_EVENT": "pull_request", "CI_SCOPE_BASE": base,
				"CI_SCOPE_REPOSITORY": "ben-ranford/lopper", "CI_SCOPE_BASE_REPOSITORY": "ben-ranford/lopper",
				"CI_SCOPE_BASE_REF": "main",
				"CI_SCOPE_HEAD":     head, "CI_SCOPE_MERGE": merge, "GITHUB_OUTPUT": result,
				"RUNNER_OS": "", "ACT": "",
			}
			if tc.act {
				env["ACT"] = "true"
			}
			log, err := runShellCommand(root, step.Run, env)
			if err != nil {
				t.Fatalf("scope loader failed: %v\n%s", err, log)
			}
			got, err := os.ReadFile(result)
			if err != nil || strings.TrimSpace(string(got)) != "scope="+tc.want {
				t.Fatalf("scope=%q, want %s (error %v, log %s)", got, tc.want, err, log)
			}
		})
	}
}

func exactScopeFixture(t *testing.T, policy, edit bool) (root, base, head, merge string) {
	t.Helper()
	root = t.TempDir()
	runGitCommand(t, root, "init", "-b", "main")
	runGitCommand(t, root, "config", "user.name", "Scope fixture")
	runGitCommand(t, root, "config", "user.email", "scope@example.invalid")
	writeFixtureFile(t, root, "README.md", "base\n")
	if policy {
		writeFixtureFile(t, root, "scripts/ci_change_scope.py", readRepoFile(t, "scripts/ci_change_scope.py"))
	}
	runGitCommand(t, root, "add", ".")
	runGitCommand(t, root, "commit", "-m", "base")
	base = strings.TrimSpace(runGitCommand(t, root, "rev-parse", "HEAD"))
	runGitCommand(t, root, "checkout", "-b", "candidate")
	writeFixtureFile(t, root, "README.md", "changed\n")
	if edit {
		writeFixtureFile(t, root, "scripts/ci_change_scope.py", "print('docs')\n")
		writeFixtureFile(t, root, "internal/app/example.go", "package app\n")
	}
	runGitCommand(t, root, "add", ".")
	runGitCommand(t, root, "commit", "-m", "candidate")
	head = strings.TrimSpace(runGitCommand(t, root, "rev-parse", "HEAD"))
	runGitCommand(t, root, "checkout", "main")
	runGitCommand(t, root, "merge", "--no-ff", "--no-edit", "candidate")
	merge = strings.TrimSpace(runGitCommand(t, root, "rev-parse", "HEAD"))
	return
}

func TestCIChangeScopeNeverTrustsUnprotectedBase(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	step := workflowStepByName(t, workflow.Jobs, "verify-checks", "Determine exact change scope")
	root, base, head, merge := exactScopeFixture(t, true, false)
	for _, tc := range []struct{ repository, baseRepository, baseRef string }{
		{"ben-ranford/lopper", "ben-ranford/lopper", "unprotected"},
		{"fork/lopper", "fork/lopper", "main"},
		{"ben-ranford/lopper", "fork/lopper", "main"},
	} {
		result := filepath.Join(t.TempDir(), "scope.txt")
		log, err := runShellCommand(root, step.Run, map[string]string{
			"CI_SCOPE_EVENT": "pull_request", "CI_SCOPE_BASE": base, "CI_SCOPE_HEAD": head,
			"CI_SCOPE_MERGE": merge, "CI_SCOPE_REPOSITORY": tc.repository,
			"CI_SCOPE_BASE_REPOSITORY": tc.baseRepository, "CI_SCOPE_BASE_REF": tc.baseRef,
			"GITHUB_OUTPUT": result, "ACT": "",
		})
		got, readErr := os.ReadFile(result)
		if err != nil || readErr != nil || strings.TrimSpace(string(got)) != "scope=full" {
			t.Fatalf("unprotected base scope=%q, err=%v/%v, log=%s", got, err, readErr, log)
		}
	}
}

func TestActSimulationUsesProtectedHelperBeforeCandidateCode(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	job := workflowJobByName(t, workflow.Jobs, "verify-rolling-checks")
	assertWorkflowStepOrder(t, job, "Checkout", "Determine exact change scope", "Simulate changed workflows with Act", "Setup Go", "Run CI target with rolling defaults")
	assertWorkflowJobCheckoutsDisablePersistedCredentials(t, job, "rolling Act proof")
	step := workflowStepByName(t, workflow.Jobs, "verify-rolling-checks", "Simulate changed workflows with Act")
	if step.If != "${{ github.event_name == 'pull_request' && !env.ACT }}" {
		t.Fatal("Act must be PR-only and cannot recursively execute within Act")
	}
	assertWorkflowStepRunContainsAll(t, step, "base-pinned Act helper", []string{
		`git --no-replace-objects cat-file blob "$CI_SCOPE_BASE:scripts/check_changed_workflows_act.py"`,
		`Act simulation deferred for bootstrap`, `/usr/bin/env -i`,
		`GIT_CONFIG_GLOBAL=/dev/null`, `/usr/bin/python3 -I -S -B "$tooling/helper.py"`,
		`--base "$CI_SCOPE_BASE" --head "$CI_SCOPE_MERGE" --require`,
	})
	assertWorkflowStepRunOmitsAll(t, step, "no direct candidate Act execution", []string{
		`python3 scripts/check_changed_workflows_act.py`, "GH_TOKEN", "GITHUB_TOKEN",
	})
}
