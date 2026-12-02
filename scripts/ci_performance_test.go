package scripts

import (
	"strings"
	"testing"
)

func TestCIWorkflowCancelsSupersededRuns(t *testing.T) {
	t.Parallel()
	var concurrency struct {
		Concurrency struct {
			Group            string `yaml:"group"`
			CancelInProgress bool   `yaml:"cancel-in-progress"`
		} `yaml:"concurrency"`
	}
	readYAMLConfig(t, ".github/workflows/ci.yml", &concurrency)
	if concurrency.Concurrency.Group != "${{ github.workflow }}-${{ github.event.pull_request.number || github.run_id }}" || !concurrency.Concurrency.CancelInProgress {
		t.Fatal("CI must cancel superseded runs per PR and keep manual dispatches independent")
	}
	assertPullRequestTriggerTypes(t, ".github/workflows/ci.yml")
}

func TestCIVerificationAggregatesEveryJob(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	for _, aggregate := range []string{"verify", "verify-rolling"} {
		t.Run(aggregate, func(t *testing.T) {
			t.Parallel()
			assertCIVerificationAggregate(t, workflow.Jobs, aggregate)
		})
	}
	if workflow.Jobs["verify"].Outputs["pr_report_artifact_id"] != "${{ needs.verify-checks.outputs.pr_report_artifact_id }}" {
		t.Fatal("verify must forward the producer's exact artifact ID")
	}
	if workflow.Jobs["verify-rolling"].Name != "verify (rolling)" {
		t.Fatal("rolling required check name changed")
	}
}

func assertCIVerificationAggregate(t *testing.T, jobs map[string]workflowJobConfig, aggregate string) {
	t.Helper()
	job := workflowJobByName(t, jobs, aggregate)
	needs := workflowJobNeeds{aggregate + "-checks", aggregate + "-tests"}
	if aggregate == "verify" {
		needs = append(needs, "regression-proof-windows", "regression-proof-darwin", "native-windows-hook-cleanup", "action-windows-provider-proof")
	} else {
		needs = append(needs, "native-windows-hook-cleanup")
	}
	assertWorkflowJobNeeds(t, job, aggregate, needs)
	if job.If != "${{ !cancelled() }}" || job.RunsOn != "ubuntu-latest" {
		t.Fatal("aggregate must check failed dependencies and release a cancelled workflow")
	}
	permissions := map[string]string{}
	if aggregate == "verify" {
		permissions = map[string]string{"actions": "read", "contents": "read", "issues": "read", "pull-requests": "read"}
	}
	assertWorkflowJobPermissions(t, job, aggregate, permissions)
	assertWorkflowJobOmitsCheckout(t, job, aggregate)
	gate := workflowStepByName(t, jobs, aggregate, "Require every verification job")
	env := map[string]string{
		"CHECKS_RESULT": "${{ needs." + aggregate + "-checks.result }}",
		"TESTS_RESULT":  "${{ needs." + aggregate + "-tests.result }}",
	}
	if aggregate == "verify" {
		env["WINDOWS_PROOF_RESULT"] = "${{ needs.regression-proof-windows.result }}"
		env["DARWIN_PROOF_RESULT"] = "${{ needs.regression-proof-darwin.result }}"
		env["WINDOWS_ACTION_PROOF_RESULT"] = "${{ needs.action-windows-provider-proof.result }}"
	}
	env["NATIVE_WINDOWS_CLEANUP_RESULT"] = "${{ needs.native-windows-hook-cleanup.result }}"
	assertWorkflowStepEnv(t, gate, aggregate, env)
	assertCIVerificationOutcomes(t, gate.Run)
}

func assertCIVerificationOutcomes(t *testing.T, script string) {
	t.Helper()
	actions := []string{"success"}
	if strings.Contains(script, "WINDOWS_ACTION_PROOF_RESULT") {
		actions = []string{"success", "failure", "cancelled", "skipped", ""}
	}
	for _, checks := range []string{"success", "failure", "cancelled", "skipped", ""} {
		for _, tests := range []string{"success", "failure", "cancelled", "skipped", ""} {
			assertCIVerificationPair(t, script, checks, tests, actions)
		}
	}
}

func assertCIVerificationPair(t *testing.T, script, checks, tests string, actions []string) {
	t.Helper()
	for _, native := range []string{"success", "failure", "cancelled", "skipped", ""} {
		for _, action := range actions {
			assertCIOutcome(t, script, checks, tests, native, action)
		}
	}
}

func assertCIOutcome(t *testing.T, script, checks, tests, native, action string) {
	t.Helper()
	output, err := runShellCommand(t.TempDir(), script, map[string]string{
		"CHECKS_RESULT": checks, "TESTS_RESULT": tests,
		"WINDOWS_PROOF_RESULT": "success", "DARWIN_PROOF_RESULT": "success",
		"NATIVE_WINDOWS_CLEANUP_RESULT": native, "WINDOWS_ACTION_PROOF_RESULT": action,
	})
	passed := checks == "success" && tests == "success" && native == "success" && action == "success"
	if (err == nil) != passed {
		t.Fatalf("checks=%q tests=%q native=%q action=%q: %v\n%s", checks, tests, native, action, err, output)
	}
}

func TestCIParallelJobsPreserveSourceAndBuildChannels(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	for jobName, channel := range map[string]string{"verify-tests": "dev", "verify-rolling-tests": "rolling"} {
		job := workflowJobByName(t, workflow.Jobs, jobName)
		if job.Uses != "./.github/workflows/ci-tests.yml" || job.With["source_sha"] != "${{ github.sha }}" || job.With["build_channel"] != channel || len(job.Needs) != 0 {
			t.Fatalf("%s must independently test the exact %s source", jobName, channel)
		}
		assertWorkflowJobPermissions(t, job, jobName, map[string]string{"contents": "read"})
	}
	for _, jobName := range []string{"verify-checks", "verify-rolling-checks"} {
		job := workflowJobByName(t, workflow.Jobs, jobName)
		if len(job.Needs) != 0 {
			t.Fatalf("%s must overlap the test job", jobName)
		}
		checkout := workflowStepByName(t, workflow.Jobs, jobName, "Checkout")
		if checkout.With["ref"] != "${{ github.sha }}" {
			t.Fatalf("%s must pin the same event source as tests", jobName)
		}
	}
	var reusable workflowConfig
	readYAMLConfig(t, ".github/workflows/ci-tests.yml", &reusable)
	checkout := workflowStepByName(t, reusable.Jobs, "tests", "Checkout exact CI source")
	if checkout.With["ref"] != "${{ inputs.source_sha }}" || checkout.With["persist-credentials"] != "false" || checkout.With["fetch-depth"] != "0" {
		t.Fatal("parallel tests must use the supplied source and full history without persisted credentials")
	}
	tests := workflowStepByName(t, reusable.Jobs, "tests", "Run normal and leak tests")
	assertWorkflowStepEnv(t, tests, "parallel tests", map[string]string{"BUILD_CHANNEL": "${{ inputs.build_channel }}"})
	if tests.Run != "make ci-tests BUILD_CHANNEL=\"${BUILD_CHANNEL}\"" {
		t.Fatal("parallel tests must execute the complete test partition")
	}
	cleanup := workflowStepByName(t, reusable.Jobs, "tests", "Check runtime artifacts after tests")
	if cleanup.If != "${{ always() }}" || cleanup.Run != "make runtime-pycache-check" {
		t.Fatal("runtime artifacts must be checked in the test workspace, including failures")
	}
}

func TestCICachesSeparateVerificationFromSmoke(t *testing.T) {
	t.Parallel()
	var workflow, reusable, release workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	readYAMLConfig(t, ".github/workflows/ci-tests.yml", &reusable)
	readYAMLConfig(t, ".github/workflows/release-source-ci.yml", &release)
	wantChecks := "go.sum\nMakefile\n.github/workflows/ci.yml\n"
	for _, job := range []string{"verify-checks", "verify-rolling-checks"} {
		setup := workflowStepByName(t, workflow.Jobs, job, "Setup Go")
		if setup.With["cache-dependency-path"] != wantChecks {
			t.Fatalf("%s must key compiler/tool cache by module and CI tool inputs", job)
		}
	}
	setupRelease := workflowStepByName(t, release.Jobs, "verify-source-ci", "Setup Go")
	if setupRelease.With["cache-dependency-path"] != wantChecks {
		t.Fatal("trusted full-source CI must warm the verification cache key")
	}
	setupTests := workflowStepByName(t, reusable.Jobs, "tests", "Setup Go")
	if setupTests.With["cache-dependency-path"] != "go.sum\nMakefile\n.github/workflows/ci-tests.yml\n" {
		t.Fatal("test-only cache must be separate from checks and smoke")
	}
	for _, job := range []string{"os-smoke", "vscode-smoke"} {
		setup := workflowStepByName(t, workflow.Jobs, job, "Setup Go")
		if setup.With["cache-dependency-path"] == wantChecks {
			t.Fatalf("%s must not populate the larger verification cache", job)
		}
	}
}
