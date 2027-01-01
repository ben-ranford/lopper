package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/gitexec"
)

type pullRequestTrigger struct {
	Types []string `yaml:"types"`
}

type pullRequestWorkflowOn struct {
	PullRequest pullRequestTrigger `yaml:"pull_request"`
}

type pullRequestTriggerWorkflow struct {
	On pullRequestWorkflowOn `yaml:"on"`
}

type pullRequestTargetWorkflowOn struct {
	PullRequestTarget pullRequestTrigger `yaml:"pull_request_target"`
}

type pullRequestTargetTriggerWorkflow struct {
	On pullRequestTargetWorkflowOn `yaml:"on"`
}

const markedCommentAction = "ben-ranford/lopper/.github/actions/sync-pr-comment@faf433277e6a360cdf3cedb240e7b18f4acfa114"

type workflowActionCheck struct {
	jobName   string
	stepName  string
	wantUses  string
	stepLabel string
}

func TestCIWorkflowPinsPrivilegedVerifyActions(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	verify := workflowJobByName(t, workflow.Jobs, "verify-checks")
	assertWorkflowJobPermissions(t, verify, "ci verify", map[string]string{"contents": "read", "issues": "read"})
	assertWorkflowJobCheckoutsDisablePersistedCredentials(t, verify, "ci verify")
	assertWorkflowStepOrder(t, verify, "Run coverage gate", "Stage PR report inputs", "Upload PR report inputs", "Upload binary artifact", "Fail workflow on coverage gate")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "ci verify trusted PR report output", got: verify.Outputs["pr_report_artifact_id"], want: "${{ steps.upload_pr_report_inputs.outputs.artifact-id }}"},
	})

	for _, check := range []workflowActionCheck{
		{"verify-checks", "Checkout", "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1", "verify checkout"},
		{"verify-checks", "Setup Go", "actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e", "verify setup-go"},
		{"verify-checks", "Upload PR report inputs", "actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a", "verify PR report upload"},
		{"verify-checks", "Upload binary artifact", "actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a", "verify binary upload"},
		{"publish-pr-reports", "Download PR report inputs", "actions/download-artifact@3e5f45b2cfb9172054b4087a40e8e0b5a5461e7c", "PR report download"},
		{"publish-pr-reports", "Comment memory benchmark report on PR", markedCommentAction, "memory benchmark comment"},
		{"publish-pr-reports", "Comment lopper report on PR", markedCommentAction, "lopper report comment"},
		{"publish-pr-reports", "Comment on coverage failure", markedCommentAction, "coverage failure comment"},
	} {
		step := workflowStepByName(t, workflow.Jobs, check.jobName, check.stepName)
		if step.Uses != check.wantUses {
			t.Fatalf("%s uses %q, want %q", check.stepLabel, step.Uses, check.wantUses)
		}
	}

	immutableAction := regexp.MustCompile(`^[^@[:space:]]+@[0-9a-f]{40}$`)
	for _, jobName := range []string{"verify-checks", "publish-pr-reports"} {
		for _, step := range workflow.Jobs[jobName].Steps {
			if step.Uses != "" && !immutableAction.MatchString(step.Uses) {
				t.Fatalf("%s step %q must use an immutable action SHA: %q", jobName, step.Name, step.Uses)
			}
		}
	}
}

func TestNativeWindowsCleanupProofIsRequiredAndRetained(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	job := workflowJobByName(t, workflow.Jobs, "native-windows-hook-cleanup")
	if job.RunsOn != "windows-latest" {
		t.Fatalf("native cleanup proof runner = %q", job.RunsOn)
	}
	assertWorkflowJobPermissions(t, job, "native cleanup proof", map[string]string{"contents": "read"})
	assertWorkflowJobCheckoutsDisablePersistedCredentials(t, job, "native cleanup proof")
	assertWorkflowStepOrder(t, job, "Checkout exact source", "Setup Go", "Bootstrap native proof receipt", "Exercise native fixture helper controls", "Run fixed native cleanup owner", "Finalize native fixture evidence", "Validate native proof files", "Upload native Windows proof")
	for _, expectation := range []struct{ name, command, condition string }{
		{"Bootstrap native proof receipt", "./scripts/native-windows-ci-fixture.ps1 -Mode bootstrap", ""},
		{"Exercise native fixture helper controls", "./scripts/native-windows-ci-fixture.ps1 -Mode self-test", ""},
		{"Run fixed native cleanup owner", "./scripts/native-windows-ci-fixture.ps1 -Mode execute", ""},
		{"Finalize native fixture evidence", "./scripts/native-windows-ci-fixture.ps1 -Mode finally", "${{ always() }}"},
		{"Validate native proof files", "./scripts/native-windows-ci-fixture.ps1 -Mode validate", "${{ always() }}"},
	} {
		step := workflowStepByName(t, workflow.Jobs, "native-windows-hook-cleanup", expectation.name)
		if step.Run != expectation.command || step.If != scopeCondition(expectation.condition, runtimeScopePredicate) {
			t.Fatalf("native step %q has run=%q if=%q", expectation.name, step.Run, step.If)
		}
	}
	upload := workflowStepByName(t, workflow.Jobs, "native-windows-hook-cleanup", "Upload native Windows proof")
	assertCIArtifactAction(t, upload, "native cleanup evidence upload", "actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a", map[string]string{
		"name":              "native-windows-proof-${{ github.run_id }}-${{ github.run_attempt }}",
		"path":              "${{ runner.temp }}/lopper-native-proof-${{ github.run_id }}-${{ github.run_attempt }}",
		"if-no-files-found": "error",
		"retention-days":    "14",
	})
	if upload.If != scopeCondition("${{ always() && !env.ACT }}", runtimeScopePredicate) {
		t.Fatalf("native evidence upload condition = %q", upload.If)
	}
	for _, aggregate := range []string{"verify", "verify-rolling"} {
		if !slices.Contains(workflow.Jobs[aggregate].Needs, "native-windows-hook-cleanup") {
			t.Fatalf("%s must require native Windows cleanup", aggregate)
		}
	}
}

func TestCIWorkflowIsolatesPRPublicationCredentials(t *testing.T) {
	t.Parallel()

	const hardenedShell = "/usr/bin/env -u BASH_ENV -u ENV -u PROMPT_COMMAND -u PS4 -u SHELLOPTS -u BASHOPTS /bin/bash --noprofile --norc -euo pipefail {0}"

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	stageInputs := workflowStepByName(t, workflow.Jobs, "verify-checks", "Stage PR report inputs")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "PR report staging shell", got: stageInputs.Shell, want: hardenedShell},
	})
	assertWorkflowStepEnv(t, stageInputs, "PR report staging", map[string]string{
		"LOPPER_BASE_OUTCOME":  "${{ steps.lopper_base.outcome }}",
		"LOPPER_DELTA_OUTCOME": "${{ steps.lopper_delta.outcome }}",
		"PATH":                 "/usr/bin:/bin",
	})
	assertWorkflowStepRunContainsAll(t, stageInputs, "ci PR report staging", []string{
		`write_bounded_output() {`,
		`copy_bounded_report() {`,
		`report_root="${RUNNER_TEMP}/pr-report-inputs"`,
		`write_bounded_output "${report_root}/lopper-base-outcome.txt" 64 "${LOPPER_BASE_OUTCOME}"`,
		`write_bounded_output "${report_root}/lopper-delta-outcome.txt" 64 "${LOPPER_DELTA_OUTCOME}"`,
		`src=".artifacts/${report}"`,
		`limit_bytes=1048576`,
		`coverage-package-failures.txt)`,
		`limit_bytes=131072`,
		`inline-suppressions.json)`,
		`coverage-status.txt|coverage-total.txt|memory-bench-status.txt)`,
		`copy_bounded_report "${src}" "${report_root}/${report}" "${limit_bytes}"`,
	})
	uploadInputs := workflowStepByName(t, workflow.Jobs, "verify-checks", "Upload PR report inputs")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "PR report upload step id", got: uploadInputs.ID, want: "upload_pr_report_inputs"},
	})
	assertCIArtifactAction(t, uploadInputs, "PR report upload", "actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a", map[string]string{
		"name":              "pr-report-inputs-${{ github.event.pull_request.number }}",
		"path":              "${{ runner.temp }}/pr-report-inputs",
		"if-no-files-found": "error",
	})

	publication := workflowJobByName(t, workflow.Jobs, "publish-pr-reports")
	assertWorkflowJobNeeds(t, publication, "PR report publication", workflowJobNeeds{"verify"})
	assertWorkflowJobPermissions(t, publication, "PR report publication", map[string]string{
		"actions":       "read",
		"contents":      "read",
		"issues":        "write",
		"pull-requests": "write",
	})
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "PR report publication guard", got: publication.If, want: "${{ !cancelled() && github.event_name == 'pull_request' && needs.verify.outputs.pr_report_artifact_id != '' }}"},
	})
	assertWorkflowJobEnvEmpty(t, publication, "PR report publication")
	assertWorkflowJobOmitsCheckout(t, publication, "PR report publication")
	assertWorkflowJobStepRunsOmitAllFold(t, publication, "PR report publication", []string{
		"go run ./",
		"make ",
		"npm ",
		"npx ",
		"scripts/",
		"./extensions/",
		"git ",
	})
	assertWorkflowStepOrder(t, publication, "Download PR report inputs", "Validate PR report inputs", "Comment memory benchmark report on PR", "Comment lopper report on PR", "Comment on coverage failure")
	coverageComment := workflowStepByName(t, workflow.Jobs, "publish-pr-reports", "Comment on coverage failure")
	if !coverageComment.ContinueOnError {
		t.Fatal("coverage comment publication must not fail an otherwise-green CI run")
	}

	downloadInputs := workflowStepByName(t, workflow.Jobs, "publish-pr-reports", "Download PR report inputs")
	assertWorkflowArtifactDownloadByID(t, downloadInputs, workflowArtifactDownloadExpectation{
		label: "PR report download", wantID: "${{ needs.verify.outputs.pr_report_artifact_id }}", wantPath: "pr-report-inputs",
		wantRepo: "${{ github.repository }}", wantRunID: "${{ github.run_id }}", wantToken: "${{ github.token }}",
	})

	validateInputs := workflowStepByName(t, workflow.Jobs, "publish-pr-reports", "Validate PR report inputs")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "PR report validation shell", got: validateInputs.Shell, want: hardenedShell},
	})
	assertWorkflowStepEnv(t, validateInputs, "PR report validation", map[string]string{
		"PATH":        "/usr/bin:/bin",
		"REPORT_ROOT": "pr-report-inputs",
	})
	assertWorkflowStepRunContainsAll(t, validateInputs, "PR report validation", []string{
		`find -P "${REPORT_ROOT}" -mindepth 1 -maxdepth 1 ! -type f -print -quit`,
		`allowed_files=(`,
		`required_files=(`,
		`path="${REPORT_ROOT}/${required}"`,
		`Unexpected PR report input: ${name}`,
		`PR report input exceeds the 1 MiB publication limit: ${name}`,
		`inline-suppressions.json)`,
		`PR report input exceeds the 128 KiB publication limit: ${name}`,
	})
	if got, want := shellArrayValues(t, validateInputs.Run, "required_files"), []string{"lopper-base-outcome.txt", "lopper-delta-outcome.txt"}; !slices.Equal(got, want) {
		t.Fatalf("required PR report inputs = %q, want %q", got, want)
	}

	assertWorkflowStepAbsent(t, workflow.Jobs, "publish-pr-reports", "Post SonarQube review comments (PR)")
	assertWorkflowEnvKeyAbsent(t, workflow.Jobs, "SONAR_TOKEN")
}

func TestInlineSuppressionTrackingWorkflowUsesTrustedPullRequestTarget(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/inline-suppression-tracking.yml", &workflow)
	workflowText := readConfig(t, ".github/workflows/inline-suppression-tracking.yml")

	for _, fragment := range []string{
		"pull_request_target:",
		"contents: read",
		"issues: write",
		"pull-requests: read",
		"concurrency:",
		"group: inline-suppression-tracking-${{ github.event.pull_request.number }}",
		"cancel-in-progress: false",
		"TRUSTED_TRACKER_REF: ${{ github.workflow_sha }}",
		"path: 'scripts/inline_suppression_tracker.js'",
		"ref: process.env.TRUSTED_TRACKER_REF",
		"flag: 'wx'",
		"require(process.env.SUPPRESSION_TRACKER_PATH)",
	} {
		if !strings.Contains(workflowText, fragment) {
			t.Fatalf("inline suppression tracking workflow missing %q", fragment)
		}
	}
	for _, forbidden := range []string{
		"actions/checkout@",
		"actions/download-artifact@",
		"pr-report-inputs",
		"pull_request:\n",
		"github.event.pull_request.head",
	} {
		if strings.Contains(workflowText, forbidden) {
			t.Fatalf("inline suppression tracking workflow contains unsafe fragment %q", forbidden)
		}
	}

	// A pull request that closes without merging gets no further
	// opened/edited/synchronize/reopened/ready_for_review event, so without
	// a "closed" trigger its bot-created tracking issues would remain open
	// indefinitely for suppressions that never entered the repository.
	var trigger pullRequestTargetTriggerWorkflow
	readYAMLConfig(t, ".github/workflows/inline-suppression-tracking.yml", &trigger)
	if !slices.Contains(trigger.On.PullRequestTarget.Types, "closed") {
		t.Fatalf("inline suppression tracking workflow must trigger on the \"closed\" pull_request_target event, got types: %v", trigger.On.PullRequestTarget.Types)
	}

	track := workflowJobByName(t, workflow.Jobs, "track")
	assertWorkflowJobOmitsCheckout(t, track, "inline suppression tracking")
	assertWorkflowJobStepRunsOmitAllFold(t, track, "inline suppression tracking", []string{
		"go run ./",
		"make ",
		"npm ",
		"npx ",
		"git ",
		"scripts/",
		"./extensions/",
	})
	assertWorkflowStepOrder(t, track, "Materialize trusted suppression tracker", "Track inline suppressions from trusted diff")
}

func TestInlineSuppressionTrackerControllerFailsClosedBeforeMutations(t *testing.T) {
	t.Parallel()

	controller := readConfig(t, "scripts/inline_suppression_tracker.js")
	assertWorkflowStepRunContainsAll(t, workflowStepConfig{Run: controller}, "inline suppression tracker controller", []string{
		"MAX_CHANGED_FILES = 3000",
		"count > MAX_CHANGED_FILES",
		"files.length !== expectedCount",
		"diff patch is unavailable",
		"refusing to publish tracking mutations",
		"records.size > MAX_RECORDS",
		"pull.state && pull.state !== 'open'",
		"github.rest.pulls.listFiles",
		"github.rest.search.issuesAndPullRequests",
		"github.rest.issues.update",
		"github.rest.issues.create",
		"lopper-inline-suppression-pr:",
		"reconcileDisappearedSuppressions",
		"state: 'closed'",
	})
	assertWorkflowMarkerOrder(t, controller, "records.size > MAX_RECORDS", "return records;")
	assertWorkflowMarkerOrder(t, controller, "const { records, pull } = await recomputeSuppressionRecords({ github, context });", "await reconcileDisappearedSuppressions({ github, context, pull, records, core });")
	assertWorkflowMarkerOrder(t, controller, "await reconcileDisappearedSuppressions({ github, context, pull, records, core });", "await upsertTrackingIssue({ github, context, record, pullNumber: pull.number });")
	assertWorkflowStepRunOmitsAll(t, workflowStepConfig{Run: controller}, "inline suppression tracker controller", []string{
		"inline-suppressions.json",
		"pr-report-inputs",
		"isForkPullRequest",
		"skipped for fork pull request",
	})
}

func TestCIWorkflowEmitsInlineSuppressionRecordsFromVerifyJob(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	runCI := workflowStepByName(t, workflow.Jobs, "verify-checks", "Run CI target")
	assertWorkflowStepEnv(t, runCI, "ci verify run target", map[string]string{
		"GH_EVENT_NAME":               "${{ github.event_name }}",
		"CI_SCOPE":                    "${{ steps.ci_scope.outputs.scope }}",
		"SUPPRESSION_TRACKING_OUTPUT": ".artifacts/inline-suppressions.json",
		"LOPPER_CI_MAKE":              "${{ steps.duplication_executables.outputs.make }}",
		"LOPPER_DUPLICATION_GO":       "${{ steps.duplication_executables.outputs.go }}",
		"LOPPER_DUPLICATION_GIT":      "${{ steps.duplication_executables.outputs.git }}",
		"LOPPER_DUPLICATION_REVISION": "${{ steps.duplication_executables.outputs.revision }}",
		"DUPLICATION_PYTHON":          "${{ steps.duplication_executables.outputs.python }}",
	})
	assertWorkflowStepRunOmitsAll(t, runCI, "ci verify run target", []string{
		`GH_TOKEN`,
	})
}

// Consolidation deliberately puts the read-only gate in PR-editable ci.yml.
// This no longer prevents a malicious PR from deleting its own validator;
// issue creation remains isolated in the trusted tracking workflow.
func TestCIWorkflowIsolatesSuppressionValidationFromCheckedOutCode(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	assertWorkflowStepAbsent(t, workflow.Jobs, "verify-checks", "Verify inline suppression tracking issues were published")
	verify := workflowJobByName(t, workflow.Jobs, "verify-checks")
	assertWorkflowStepOrder(t, verify, "Run CI target", "Prove regression tests for fix PRs")
	aggregate := workflowJobByName(t, workflow.Jobs, "verify")
	assertWorkflowJobOmitsCheckout(t, aggregate, "suppression validation")
	assertWorkflowStepOrder(t, aggregate, "Require every verification job", "Verify inline suppression tracking issues were published")
}

func assertWorkflowMarkerOrder(t *testing.T, script, beforeMarker, afterMarker string) {
	t.Helper()

	beforeIndex := strings.Index(script, beforeMarker)
	afterIndex := strings.Index(script, afterMarker)
	if beforeIndex == -1 || afterIndex == -1 {
		t.Fatalf("workflow script missing order marker %q or %q", beforeMarker, afterMarker)
	}
	if afterIndex < beforeIndex {
		t.Fatalf("workflow marker %q appeared before %q", afterMarker, beforeMarker)
	}
}

func assertCIArtifactAction(t *testing.T, step workflowStepConfig, label, wantUses string, wantInputs map[string]string) {
	t.Helper()
	if step.Uses != wantUses {
		t.Fatalf("%s action = %q, want %q", label, step.Uses, wantUses)
	}
	for name, want := range wantInputs {
		if got := step.With[name]; got != want {
			t.Fatalf("%s %s = %q, want %q", label, name, got, want)
		}
	}
}

func shellArrayValues(t *testing.T, script, name string) []string {
	t.Helper()
	marker := name + "=("
	start := strings.Index(script, marker)
	if start == -1 {
		t.Fatalf("shell array %q is missing", name)
	}
	body := script[start+len(marker):]
	end := strings.Index(body, "\n)")
	if end == -1 {
		t.Fatalf("shell array %q is unterminated", name)
	}
	values := make([]string, 0)
	for _, line := range strings.Split(body[:end], "\n") {
		if value := strings.TrimSpace(line); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func assertWorkflowStepAbsent(t *testing.T, jobs map[string]workflowJobConfig, jobName, stepName string) {
	t.Helper()

	job, ok := jobs[jobName]
	if !ok {
		t.Fatalf("workflow must define job %s", jobName)
	}
	for _, step := range job.Steps {
		if step.Name == stepName {
			t.Fatalf("%s must not define step %q", jobName, stepName)
		}
	}
}

func assertWorkflowEnvKeyAbsent(t *testing.T, jobs map[string]workflowJobConfig, key string) {
	t.Helper()

	for jobName, job := range jobs {
		if _, present := job.Env[key]; present {
			t.Fatalf("%s must not be scoped to job %q", key, jobName)
		}
		for _, step := range job.Steps {
			if _, present := step.Env[key]; present {
				t.Fatalf("%s must not be scoped to step %q in job %q", key, step.Name, jobName)
			}
		}
	}
}

func TestCIWorkflowRunsRegressionProofGateInVerifyJob(t *testing.T) {
	t.Parallel()
	assertPullRequestTriggerTypes(t, ".github/workflows/ci.yml")
	assertManualDispatchTrigger(t, ".github/workflows/ci.yml")

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	verify := workflowJobByName(t, workflow.Jobs, "verify-checks")
	expectedOrder := []string{
		"Resolve PR base ref",
		"Write PR body for regression proof",
		"Fetch PR base",
		"Run CI target",
		"Prove regression tests for fix PRs",
	}
	assertWorkflowStepOrder(t, verify, expectedOrder...)

	resolveBase := workflowStepByName(t, workflow.Jobs, "verify-checks", "Resolve PR base ref")
	assertWorkflowStepRunContainsAll(t, resolveBase, "resolve PR base ref", []string{
		`printf 'BASE_REF=%s\n' "${base_ref}"`,
		`printf 'BASE_SHA=%s\n' "${PR_BASE_SHA}"`,
		`printf 'PR_HEAD_SHA=%s\n' "${PR_HEAD_SHA}"`,
		`} >> "$GITHUB_ENV"`,
	})

	writeBody := workflowStepByName(t, workflow.Jobs, "verify-checks", "Write PR body for regression proof")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "regression body writer action", got: writeBody.Uses, want: "actions/github-script@3a2844b7e9c422d3c10d287c895573f7108da1b3"},
		{label: "regression body writer condition", got: writeBody.If, want: "${{ github.event_name == 'pull_request' }}"},
	})
	assertWorkflowStepRunContainsAll(t, workflowStepConfig{Run: writeBody.With["script"]}, "regression body writer", []string{
		`const bodyPath = path.join(process.env.RUNNER_TEMP, 'pr-regression-body.md');`,
		`core.exportVariable('PR_BODY_FILE', bodyPath);`,
	})

	fetchBase := workflowStepByName(t, workflow.Jobs, "verify-checks", "Fetch PR base")
	assertWorkflowStepRunContainsAll(t, fetchBase, "fetch PR base", []string{
		`resolve_act_merge_base() {`,
		`base_sha="${BASE_SHA:-}"`,
		`if [ -z "${base_sha}" ]; then`,
		`base_sha="$(resolve_act_merge_base "${base_ref}")"`,
		`git fetch --no-tags origin "${base_sha}"`,
		`git fetch --no-tags origin "${base_ref}"`,
		`git rev-parse --verify -q --end-of-options "${base_sha}^{commit}"`,
		`git merge-base --is-ancestor "${base_sha}" HEAD`,
		`checkout_base_sha="$(git rev-parse --verify -q HEAD^1 2>/dev/null || true)"`,
		`checkout_head_sha="$(git rev-parse --verify -q HEAD^2 2>/dev/null || true)"`,
		`git merge-base --is-ancestor "${base_sha}" "${checkout_base_sha}"`,
		`base_sha="${checkout_base_sha}"`,
		`printf 'MEMORY_BENCH_BASE=%s\n' "${base_sha}" >> "$GITHUB_ENV"`,
	})

	lopperBase := workflowStepByName(t, workflow.Jobs, "verify-checks", "Run lopper self-analysis (base branch)")
	assertWorkflowStepRunContainsAll(t, lopperBase, "lopper immutable base", []string{
		`base_sha="${MEMORY_BENCH_BASE:?prepared PR memory benchmark base is required}"`,
		`git worktree add --detach .artifacts/base "${base_sha}"`,
	})
	assertWorkflowStepRunOmitsAll(t, lopperBase, "lopper immutable base", []string{
		`git worktree add --detach .artifacts/base "origin/${base_ref}"`,
	})

	proof := workflowStepByName(t, workflow.Jobs, "verify-checks", "Prove regression tests for fix PRs")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "regression proof condition", got: proof.If, want: "${{ github.event_name == 'pull_request' && github.event.pull_request.user.login != 'renovate[bot]' }}"},
		{label: "regression proof title env", got: proof.Env["PR_TITLE"], want: "${{ github.event.pull_request.title }}"},
		{label: "regression proof base env", got: proof.Env["PR_BASE_SHA"], want: "${{ github.event.pull_request.base.sha }}"},
		{label: "regression proof exemption label env", got: proof.Env["PR_REGRESSION_EXEMPT_LABEL"], want: "${{ contains(github.event.pull_request.labels.*.name, 'regression-exempt') }}"},
	})
	assertPinnedNodeConsumerEnvironment(t, proof)
	assertWorkflowStepRunContainsAll(t, proof, "regression proof step", []string{
		`"${LOPPER_PROOF_GO}" run ./tools/regressionproof --repo . --body-file "$PR_BODY_FILE" --title "$PR_TITLE" --base-sha "$PR_BASE_SHA" --regression-exempt-label "$PR_REGRESSION_EXEMPT_LABEL"`,
	})
}

func TestCIWorkflowBindsBenchmarkReceiptTestsToSelectedGo(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	receipts := workflowStepByName(t, workflow.Jobs, "verify-checks", "Test report benchmark qualification receipts")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "receipt test Go root", got: receipts.Env["GOROOT"], want: "${{ steps.proof_runtime.outputs.go_root }}"},
		{label: "receipt test offline modules", got: receipts.Env["GOPROXY"], want: "off"},
	})
	assertWorkflowStepRunContainsAll(t, receipts, "benchmark qualification receipts", []string{
		`PATH="${GOROOT:?}/bin:$PATH" python3 -B -m unittest scripts/verify_report_qualification_test.py`,
	})
}

func TestCIWorkflowUsesActOnlyMergeBasePRBaseFallback(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	fetchBase := workflowStepByName(t, workflow.Jobs, "verify-checks", "Fetch PR base")
	assertWorkflowStepRunContainsAll(t, fetchBase, "fetch PR base act fallback", []string{
		`if [ -n "${ACT:-}" ]; then`,
		`base_sha="$(resolve_act_merge_base "${base_ref}")"`,
		`ACT pull_request event payload omitted PR base SHA; resolved immutable merge base ${base_sha} from ${base_ref}.`,
		`echo "::error::ACT pull_request event payload omitted PR base SHA and base ref '${requested_ref}' is unavailable; cannot resolve immutable merge base." >&2`,
		`echo "::error::ACT pull_request event payload omitted PR base SHA and base ref '${requested_ref}' is unrelated to HEAD; cannot resolve immutable merge base." >&2`,
	})
}

func TestCIWorkflowFailsClosedWithoutHostedPRBaseSHA(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	fetchBase := workflowStepByName(t, workflow.Jobs, "verify-checks", "Fetch PR base")
	assertWorkflowStepRunContainsAll(t, fetchBase, "fetch PR base hosted guard", []string{
		`echo "::error::PR base SHA is unavailable; cannot prepare memory benchmark base." >&2`,
		`git rev-parse --verify -q --end-of-options "${base_sha}^{commit}" >/dev/null`,
		`git merge-base --is-ancestor "${base_sha}" HEAD`,
		`echo "::error::PR base SHA '${base_sha}' is not an ancestor of HEAD; memory benchmark gate cannot run safely." >&2`,
	})
	assertWorkflowStepRunOmitsAll(t, fetchBase, "fetch PR base hosted guard", []string{
		`git merge-base -- "${base_sha}" HEAD`,
	})
}

func TestCIWorkflowOnlyAllowsMemoryApprovalForStatusOne(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	runCI := workflowStepByName(t, workflow.Jobs, "verify-checks", "Run CI target")
	assertWorkflowStepRunContainsAll(t, runCI, "ci verify run target", []string{
		`export MEMORY_BENCH_BASE="${MEMORY_BENCH_BASE:?prepared PR memory benchmark base is required}"`,
		`export DUPLICATION_BASE="${MEMORY_BENCH_BASE}"`,
		`export MEMORY_BENCH_ENFORCE=0`,
		`"${LOPPER_CI_MAKE}" ci-checks`,
	})
	assertWorkflowStepRunOmitsAll(t, runCI, "ci verify run target", []string{
		`MEMORY_BENCH_BASE="origin/${base_ref}"`,
	})

	failUnapproved := workflowStepByName(t, workflow.Jobs, "verify-checks", "Fail on unapproved memory regression")
	assertWorkflowStepRunContainsAll(t, failUnapproved, "ci unapproved memory regression gate", []string{
		`status="$(tr -d '[:space:]' < .artifacts/memory-bench-status.txt)"`,
		`if [ "$status" = "1" ]; then`,
	})
	assertWorkflowStepRunOmitsAll(t, failUnapproved, "ci unapproved memory regression gate", []string{
		`if [ "$status" = "2" ]`,
		`if [ "$status" -eq 2 ]`,
	})
}

func TestCIWorkflowVerifyRollingUsesImmutablePRBaseSHA(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	verifyRolling := workflowJobByName(t, workflow.Jobs, "verify-rolling-checks")
	assertWorkflowStepOrder(t, verifyRolling, "Resolve PR base ref", "Fetch PR base", "Run CI target with rolling defaults")

	resolveBase := workflowStepByName(t, workflow.Jobs, "verify-rolling-checks", "Resolve PR base ref")
	assertWorkflowStepRunContainsAll(t, resolveBase, "resolve rolling PR base ref", []string{
		`printf 'BASE_REF=%s\n' "${base_ref}"`,
		`printf 'BASE_SHA=%s\n' "${PR_BASE_SHA}"`,
		`printf 'PR_HEAD_SHA=%s\n' "${PR_HEAD_SHA}"`,
		`} >> "$GITHUB_ENV"`,
	})

	fetchBase := workflowStepByName(t, workflow.Jobs, "verify-rolling-checks", "Fetch PR base")
	assertWorkflowStepRunContainsAll(t, fetchBase, "fetch rolling PR base", []string{
		`resolve_act_merge_base() {`,
		`base_sha="${BASE_SHA:-}"`,
		`base_sha="$(resolve_act_merge_base "${base_ref}")"`,
		`git fetch --no-tags origin "${base_sha}"`,
		`git fetch --no-tags origin "${base_ref}"`,
		`git rev-parse --verify -q --end-of-options "${base_sha}^{commit}" >/dev/null`,
		`git merge-base --is-ancestor "${base_sha}" HEAD`,
		`printf 'MEMORY_BENCH_BASE=%s\n' "${base_sha}" >> "$GITHUB_ENV"`,
	})
	assertWorkflowStepRunOmitsAll(t, fetchBase, "fetch rolling PR base", []string{
		`git fetch --no-tags --depth=1 origin "${base_ref}"`,
	})

	runCI := workflowStepByName(t, workflow.Jobs, "verify-rolling-checks", "Run CI target with rolling defaults")
	assertWorkflowStepRunContainsAll(t, runCI, "run rolling CI target", []string{
		`export MEMORY_BENCH_BASE="${MEMORY_BENCH_BASE:?prepared PR memory benchmark base is required}"`,
		`export DUPLICATION_BASE="${MEMORY_BENCH_BASE}"`,
		`export MEMORY_BENCH_ENFORCE=0`,
		`make ci-checks BUILD_CHANNEL="${BUILD_CHANNEL}"`,
	})
	assertWorkflowStepRunOmitsAll(t, runCI, "run rolling CI target", []string{
		`export MEMORY_BENCH_BASE="origin/${base_ref}"`,
	})
}

func TestCIWorkflowVerifyUsesMergeBaseFallbackAndImmutableBaseWhenPRBaseRefDrifts(t *testing.T) {
	t.Parallel()
	exercisePRBaseWorkflowJob(t, prBaseWorkflowJobConfig{
		jobName:     "verify-checks",
		runStepName: "Run CI target",
		runLabel:    "verify-checks",
		checkLopper: true,
	})
}

func TestCIWorkflowVerifyRollingUsesMergeBaseFallbackWhenPRBaseRefDrifts(t *testing.T) {
	t.Parallel()
	exercisePRBaseWorkflowJob(t, prBaseWorkflowJobConfig{
		jobName:      "verify-rolling-checks",
		runStepName:  "Run CI target with rolling defaults",
		runLabel:     "verify-rolling-checks",
		buildChannel: "rolling",
	})
}

type prBaseScenario struct {
	baseSHA       string
	driftSHA      string
	headParentSHA string
	worktree      string
}

type prBaseWorkflowJobConfig struct {
	jobName      string
	runStepName  string
	runLabel     string
	buildChannel string
	checkLopper  bool
}

func exercisePRBaseWorkflowJob(t *testing.T, cfg prBaseWorkflowJobConfig) {
	t.Helper()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	fetchBase := workflowStepByName(t, workflow.Jobs, cfg.jobName, "Fetch PR base")
	runCI := workflowStepByName(t, workflow.Jobs, cfg.jobName, cfg.runStepName)

	scenario := newPRBaseScenario(t)
	assertScenarioUsesDistinctMergeBase(t, scenario)
	assertActFetchStepResolvesImmutableBase(t, scenario, fetchBase.Run, cfg.runLabel)
	assertRunStepUsesImmutableBase(t, scenario, runCI.Run, cfg)

	if cfg.checkLopper {
		lopperBase := workflowStepByName(t, workflow.Jobs, cfg.jobName, "Run lopper self-analysis (base branch)")
		assertLopperStepUsesImmutableBase(t, scenario, lopperBase.Run, cfg.runLabel)
	}
}

// newSeedRepoWithFirstFeatureCommit creates a bare "origin" remote and a seed
// working repo with a base commit on main and one commit on a "feature"
// branch checked out from it, returning the paths and SHAs callers need to
// build their own scenario-specific history on top.
func newSeedRepoWithFirstFeatureCommit(t *testing.T) (origin, seed, baseSHA, featureSHA string) {
	t.Helper()

	origin = filepath.Join(t.TempDir(), "origin.git")
	runGitCommand(t, t.TempDir(), "init", "--bare", origin)

	seed = filepath.Join(t.TempDir(), "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("create seed repo: %v", err)
	}
	runGitCommand(t, seed, "init", "-b", "main")
	runGitCommand(t, seed, "config", "user.name", "Ben Ranford")
	runGitCommand(t, seed, "config", "user.email", "84072202+ben-ranford@users.noreply.github.com")

	writeFile(t, filepath.Join(seed, "README.md"), "base\n")
	runGitCommand(t, seed, "add", "README.md")
	runGitCommand(t, seed, "commit", "-m", "base")
	baseSHA = strings.TrimSpace(runGitCommand(t, seed, "rev-parse", "HEAD"))

	runGitCommand(t, seed, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(seed, "feature.txt"), "feature-1\n")
	runGitCommand(t, seed, "add", "feature.txt")
	runGitCommand(t, seed, "commit", "-m", "feature commit one")
	featureSHA = strings.TrimSpace(runGitCommand(t, seed, "rev-parse", "HEAD"))

	return origin, seed, baseSHA, featureSHA
}

func newPRBaseScenario(t *testing.T) prBaseScenario {
	t.Helper()

	origin, seed, baseSHA, headParentSHA := newSeedRepoWithFirstFeatureCommit(t)

	writeFile(t, filepath.Join(seed, "feature.txt"), "feature-2\n")
	runGitCommand(t, seed, "add", "feature.txt")
	runGitCommand(t, seed, "commit", "-m", "feature commit two")

	runGitCommand(t, seed, "checkout", "main")
	writeFile(t, filepath.Join(seed, "main.txt"), "drift\n")
	runGitCommand(t, seed, "add", "main.txt")
	runGitCommand(t, seed, "commit", "-m", "main drift")
	driftSHA := strings.TrimSpace(runGitCommand(t, seed, "rev-parse", "HEAD"))

	runGitCommand(t, seed, "remote", "add", "origin", origin)
	runGitCommand(t, seed, "push", origin, "main", "feature")

	worktree := filepath.Join(t.TempDir(), "worktree")
	runGitCommand(t, t.TempDir(), "clone", origin, worktree)
	runGitCommand(t, worktree, "checkout", "feature")

	return prBaseScenario{
		baseSHA:       baseSHA,
		driftSHA:      driftSHA,
		headParentSHA: headParentSHA,
		worktree:      worktree,
	}
}

func readFileText(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func assertScenarioUsesDistinctMergeBase(t *testing.T, scenario prBaseScenario) {
	t.Helper()

	if scenario.baseSHA == scenario.headParentSHA {
		t.Fatal("test setup must keep merge base distinct from HEAD^ for multi-commit PRs")
	}
	if scenario.baseSHA == scenario.driftSHA {
		t.Fatal("test setup must drift the PR base ref")
	}
	if output, err := runShellCommand(scenario.worktree, `git merge-base --is-ancestor "$DRIFT_SHA" HEAD`, map[string]string{"DRIFT_SHA": scenario.driftSHA}); err == nil {
		t.Fatalf("drifted base ref unexpectedly remained an ancestor of the PR head:\n%s", output)
	}
}

func assertActFetchStepResolvesImmutableBase(t *testing.T, scenario prBaseScenario, script, runLabel string) {
	t.Helper()

	assertFetchStepResolvesImmutableBase(t, scenario, script, runLabel, defaultShellEnv())
}

func assertFetchStepResolvesImmutableBase(t *testing.T, scenario prBaseScenario, script, runLabel string, baseEnv []string) {
	t.Helper()

	githubEnv := filepath.Join(t.TempDir(), "github.env")
	output, err := runShellCommandWithBaseEnv(scenario.worktree, script, baseEnv, map[string]string{
		"ACT":        "1",
		"BASE_REF":   "main",
		"BASE_SHA":   "",
		"GITHUB_ENV": githubEnv,
	})
	if err != nil {
		t.Fatalf("run %s fetch step: %v\n%s", runLabel, err, output)
	}
	if !strings.Contains(output, "resolved immutable merge base "+scenario.baseSHA+" from main") {
		t.Fatalf("%s fetch step did not report resolved merge base %q:\n%s", runLabel, scenario.baseSHA, output)
	}

	envText := readFileText(t, githubEnv)
	assertImmutableBaseValue(t, envText, scenario.baseSHA, scenario.headParentSHA, scenario.driftSHA, runLabel+" exported env")
}

func TestCIWorkflowActFallbackIgnoresHostileInheritedBaseSHA(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	scenario := newPRBaseScenario(t)
	assertScenarioUsesDistinctMergeBase(t, scenario)
	hostileEnv := append(defaultShellEnv(), "BASE_SHA="+scenario.driftSHA)

	for _, cfg := range []struct {
		jobName  string
		runLabel string
	}{
		{jobName: "verify-checks", runLabel: "verify-checks"},
		{jobName: "verify-rolling-checks", runLabel: "verify-rolling-checks"},
	} {
		fetchBase := workflowStepByName(t, workflow.Jobs, cfg.jobName, "Fetch PR base")
		assertFetchStepResolvesImmutableBase(t, scenario, fetchBase.Run, cfg.runLabel, hostileEnv)
	}
}

func TestCIWorkflowFetchStepsHonorExplicitPRBaseSHA(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	scenario := newPRBaseScenario(t)
	assertScenarioUsesDistinctMergeBase(t, scenario)
	hostileEnv := append(defaultShellEnv(), "BASE_SHA="+scenario.driftSHA)

	for _, cfg := range []struct {
		jobName  string
		runLabel string
	}{
		{jobName: "verify-checks", runLabel: "verify-checks"},
		{jobName: "verify-rolling-checks", runLabel: "verify-rolling-checks"},
	} {
		fetchBase := workflowStepByName(t, workflow.Jobs, cfg.jobName, "Fetch PR base")
		githubEnv := filepath.Join(t.TempDir(), "github.env")
		output, err := runShellCommandWithBaseEnv(scenario.worktree, fetchBase.Run, hostileEnv, map[string]string{
			"ACT":        "1",
			"BASE_REF":   "main",
			"BASE_SHA":   scenario.baseSHA,
			"GITHUB_ENV": githubEnv,
		})
		if err != nil {
			t.Fatalf("run %s fetch step with explicit base SHA: %v\n%s", cfg.runLabel, err, output)
		}
		if strings.Contains(output, "resolved immutable merge base") {
			t.Fatalf("%s fetch step unexpectedly used ACT fallback despite explicit base SHA:\n%s", cfg.runLabel, output)
		}

		envText := readFileText(t, githubEnv)
		assertImmutableBaseValue(t, envText, scenario.baseSHA, scenario.headParentSHA, scenario.driftSHA, cfg.runLabel+" explicit base exported env")
	}
}

// TestCIWorkflowFetchStepDoesNotReinterpretOrdinaryPRBranchMergeAsCheckoutMerge
// proves the "Fetch PR base" step does not narrow the memory-benchmark base
// when the PR branch's own tip happens to be an ordinary merge commit (e.g.
// "Merge main into feature"), which git structures identically to GitHub's
// synthetic pull_request merge-ref checkout at the HEAD^1/HEAD^2 level
// (HEAD^1 as some ancestor of the true base, HEAD^2 as the other parent). A
// bare ancestor check on HEAD^1 alone cannot tell these apart; only PR_HEAD_SHA
// matching HEAD^2 while differing from HEAD itself is trustworthy evidence
// this is genuinely GitHub's synthetic merge, not the PR's own history.
func TestCIWorkflowFetchStepDoesNotReinterpretOrdinaryPRBranchMergeAsCheckoutMerge(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	origin, seed, baseSHA, featurePreMergeSHA := newSeedRepoWithFirstFeatureCommit(t)

	runGitCommand(t, seed, "checkout", "main")
	writeFile(t, filepath.Join(seed, "main.txt"), "drift\n")
	runGitCommand(t, seed, "add", "main.txt")
	runGitCommand(t, seed, "commit", "-m", "main drift")

	runGitCommand(t, seed, "checkout", "feature")
	runGitCommand(t, seed, "merge", "--no-ff", "-m", "Merge main into feature", "main")
	featureHeadSHA := strings.TrimSpace(runGitCommand(t, seed, "rev-parse", "HEAD"))

	runGitCommand(t, seed, "remote", "add", "origin", origin)
	runGitCommand(t, seed, "push", origin, "main", "feature")

	worktree := filepath.Join(t.TempDir(), "worktree")
	runGitCommand(t, t.TempDir(), "clone", origin, worktree)
	runGitCommand(t, worktree, "checkout", "feature")

	for _, cfg := range []struct {
		jobName  string
		runLabel string
	}{
		{jobName: "verify-checks", runLabel: "verify-checks"},
		{jobName: "verify-rolling-checks", runLabel: "verify-rolling-checks"},
	} {
		fetchBase := workflowStepByName(t, workflow.Jobs, cfg.jobName, "Fetch PR base")
		githubEnv := filepath.Join(t.TempDir(), "github.env")
		output, err := runShellCommand(worktree, fetchBase.Run, map[string]string{
			"BASE_REF":    "main",
			"BASE_SHA":    baseSHA,
			"PR_HEAD_SHA": featureHeadSHA,
			"GITHUB_ENV":  githubEnv,
		})
		if err != nil {
			t.Fatalf("run %s fetch step: %v\n%s", cfg.runLabel, err, output)
		}

		envText := readFileText(t, githubEnv)
		if !strings.Contains(envText, "MEMORY_BENCH_BASE="+baseSHA+"\n") {
			t.Fatalf("%s fetch step must keep the whole-PR base %q when HEAD is an ordinary merge on the PR's own branch, got:\n%s", cfg.runLabel, baseSHA, envText)
		}
		if strings.Contains(envText, featurePreMergeSHA) {
			t.Fatalf("%s fetch step must not narrow the base to the PR branch's own pre-merge tip %q:\n%s", cfg.runLabel, featurePreMergeSHA, envText)
		}
	}
}

func assertRunStepUsesImmutableBase(t *testing.T, scenario prBaseScenario, script string, cfg prBaseWorkflowJobConfig) {
	t.Helper()

	fixtureGOPATH := t.TempDir()
	fakeBin := filepath.Join(fixtureGOPATH, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatalf("create fake bin dir: %v", err)
	}
	makeLog := filepath.Join(t.TempDir(), "make-env.txt")
	writeExecutableFile(t, filepath.Join(fakeBin, "make"), buildFakeMakeScript(makeLog, cfg.buildChannel != ""))

	env := map[string]string{
		"GOPATH":            fixtureGOPATH,
		"GH_EVENT_NAME":     "pull_request",
		"LOPPER_CI_MAKE":    filepath.Join(fakeBin, "make"),
		"MEMORY_BENCH_BASE": scenario.baseSHA,
		"PATH":              fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	if cfg.buildChannel != "" {
		runnerTemp := filepath.Join(t.TempDir(), "runner-temp")
		if err := os.MkdirAll(runnerTemp, 0o755); err != nil {
			t.Fatalf("create runner temp: %v", err)
		}
		env["BUILD_CHANNEL"] = cfg.buildChannel
		env["RUNNER_TEMP"] = runnerTemp
	}

	if output, err := runShellCommand(scenario.worktree, script, env); err != nil {
		t.Fatalf("run %s CI step: %v\n%s", cfg.runLabel, err, output)
	}

	makeEnvText := readFileText(t, makeLog)
	for _, want := range []string{
		"MEMORY_BENCH_BASE=" + scenario.baseSHA,
		"MEMORY_BENCH_ENFORCE=0",
	} {
		if !strings.Contains(makeEnvText, want+"\n") {
			t.Fatalf("%s run step missing %q:\n%s", cfg.runLabel, want, makeEnvText)
		}
	}
	if cfg.buildChannel != "" && !strings.Contains(makeEnvText, "BUILD_CHANNEL="+cfg.buildChannel+"\n") {
		t.Fatalf("%s run step missing build channel %q:\n%s", cfg.runLabel, cfg.buildChannel, makeEnvText)
	}
	assertImmutableBaseValue(t, makeEnvText, scenario.baseSHA, scenario.headParentSHA, scenario.driftSHA, cfg.runLabel+" run step")
}

func assertLopperStepUsesImmutableBase(t *testing.T, scenario prBaseScenario, script, runLabel string) {
	t.Helper()

	lopperLog := filepath.Join(t.TempDir(), "lopper.log")
	if err := os.MkdirAll(filepath.Join(scenario.worktree, "bin"), 0o755); err != nil {
		t.Fatalf("create fake lopper bin dir: %v", err)
	}
	writeExecutableFile(t, filepath.Join(scenario.worktree, "bin", "lopper"), buildFakeLopperScript(lopperLog))

	if output, err := runShellCommand(scenario.worktree, script, map[string]string{"MEMORY_BENCH_BASE": scenario.baseSHA}); err != nil {
		t.Fatalf("run %s lopper base step: %v\n%s", runLabel, err, output)
	}

	lopperText := readFileText(t, lopperLog)
	if !strings.Contains(lopperText, "repo=.artifacts/base\n") {
		t.Fatalf("%s lopper step did not analyse the detached base worktree:\n%s", runLabel, lopperText)
	}
	assertImmutableBaseValue(t, lopperText, scenario.baseSHA, scenario.headParentSHA, scenario.driftSHA, runLabel+" lopper base step")
}

func buildFakeMakeScript(logPath string, includeBuildChannel bool) string {
	script := "#!/bin/sh\nset -eu\nprintf 'MEMORY_BENCH_BASE=%s\\n' \"$MEMORY_BENCH_BASE\" > " + shellQuote(logPath) + "\nprintf 'MEMORY_BENCH_ENFORCE=%s\\n' \"$MEMORY_BENCH_ENFORCE\" >> " + shellQuote(logPath) + "\n"
	if includeBuildChannel {
		script += "printf 'BUILD_CHANNEL=%s\\n' \"$BUILD_CHANNEL\" >> " + shellQuote(logPath) + "\n"
	}
	return script
}

func buildFakeLopperScript(logPath string) string {
	return "#!/bin/sh\nset -eu\nrepo=''\nwhile [ \"$#\" -gt 0 ]; do\n  case \"$1\" in\n    --repo)\n      repo=\"$2\"\n      shift 2\n      ;;\n    *)\n      shift\n      ;;\n  esac\ndone\nprintf 'repo=%s\\nsha=%s\\n' \"$repo\" \"$(git -C \"$repo\" rev-parse HEAD)\" >> " + shellQuote(logPath) + "\nprintf '{}\\n'\n"
}

func assertImmutableBaseValue(t *testing.T, text, wantBaseSHA, forbiddenHeadParentSHA, forbiddenDriftSHA, label string) {
	t.Helper()

	if !strings.Contains(text, wantBaseSHA) {
		t.Fatalf("%s missing immutable base SHA %q:\n%s", label, wantBaseSHA, text)
	}
	for _, forbidden := range []struct {
		label string
		sha   string
	}{
		{label: "HEAD^", sha: forbiddenHeadParentSHA},
		{label: "drifted base ref", sha: forbiddenDriftSHA},
	} {
		if strings.Contains(text, forbidden.sha) {
			t.Fatalf("%s must not contain %s SHA %q:\n%s", label, forbidden.label, forbidden.sha, text)
		}
	}
}

func runShellCommand(dir, script string, env map[string]string) (string, error) {
	return runShellCommandWithBaseEnv(dir, script, defaultShellEnv(), env)
}

func runShellCommandWithBaseEnv(dir, script string, baseEnv []string, env map[string]string) (string, error) {
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = dir
	cmd.Env = overlayShellEnv(baseEnv, env)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func defaultShellEnv() []string {
	return append(gitexec.SanitizedEnv(), "PATH="+os.Getenv("PATH"))
}

func overlayShellEnv(base []string, env map[string]string) []string {
	overrides := make(map[string]struct{}, len(env))
	for key := range env {
		overrides[key] = struct{}{}
	}

	result := make([]string, 0, len(base)+len(env))
	for _, entry := range base {
		key, _, hasValue := strings.Cut(entry, "=")
		if hasValue {
			if _, present := overrides[key]; present {
				continue
			}
		}
		result = append(result, entry)
	}
	for key, value := range env {
		result = append(result, key+"="+value)
	}
	return result
}

func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'"
}

// extractSuspectScanVarsAndLoop pulls the suspect-pattern variable setup and
// the per-file suspect scan loop body out of the real "verify" gate's run
// script, for tests that execute that body directly against a synthetic
// file_json fixture.
func extractSuspectScanVarsAndLoop(t *testing.T, gate workflowStepConfig) (varsBlock, loopBody string) {
	t.Helper()

	const varsStart = `no_prefix="no"`
	const varsEnd = "# GitHub's pull-files endpoint returns at most 3000 files"
	varsStartIdx := strings.Index(gate.Run, varsStart)
	if varsStartIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the suspect-pattern variable setup")
	}
	varsEndRelIdx := strings.Index(gate.Run[varsStartIdx:], varsEnd)
	if varsEndRelIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the suspect-pattern variable setup end marker")
	}
	varsBlock = gate.Run[varsStartIdx : varsStartIdx+varsEndRelIdx]
	if program := gate.Env["LOPPER_FALLBACK_AWK"]; program != "" {
		varsBlock = "LOPPER_FALLBACK_AWK=" + shellQuote(program) + "\n" + varsBlock
	}

	const loopHeader = "while IFS= read -r file_json; do\n"
	// The outer loop's output redirection identifies its end even when the
	// scan removes the temporary blob early inside a conditional.
	const loopBodyEnd = "\n" + `done > "${suspect_pairs_file}"`
	loopStartIdx := strings.Index(gate.Run, loopHeader)
	if loopStartIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the per-file suspect scan loop body")
	}
	loopStartIdx += len(loopHeader)
	loopEndRelIdx := strings.Index(gate.Run[loopStartIdx:], loopBodyEnd)
	if loopEndRelIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the per-file suspect scan loop body end marker")
	}
	loopBody = gate.Run[loopStartIdx : loopStartIdx+loopEndRelIdx+1]

	return varsBlock, loopBody
}

func TestCIWorkflowVerifiesVSCodePackageContractAfterInstallingDependencies(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	if _, ok := workflow.Jobs["extension-changes"]; ok {
		t.Fatal("ci workflow must not gate vscode-smoke on changed extension paths")
	}
	vscodeSmoke := workflowJobByName(t, workflow.Jobs, "vscode-smoke")
	if vscodeSmoke.If != "" {
		t.Fatalf("vscode-smoke if = %q, want unconditional pass/fail evidence", vscodeSmoke.If)
	}
	assertWorkflowJobNeeds(t, vscodeSmoke, "vscode-smoke", nil)
	assertWorkflowStepOrder(t, vscodeSmoke, "Install extension dependencies", "Verify VS Code extension package contract", "Run VS Code smoke tests")
	contract := workflowStepByName(t, workflow.Jobs, "vscode-smoke", "Verify VS Code extension package contract")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "VS Code extension package contract", got: contract.Run, want: "go test ./scripts -run '^(TestVSCodeExtensionIconPackageContract|TestVSCodeExtensionPackagingHonorsBraceGlobIgnore)$' -count=1"},
	})
	workflowText := readConfig(t, ".github/workflows/ci.yml")
	for _, forbidden := range []string{
		"needs.extension-changes.outputs.vscode_extension",
		"dorny/paths-filter",
	} {
		if strings.Contains(workflowText, forbidden) {
			t.Fatalf("ci workflow must not contain VS Code smoke skip fragment %q", forbidden)
		}
	}
}

func TestCISourceSizeReportUsesResolvedMemoryBenchmarkBase(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	reportStep := workflowStepByName(t, workflow.Jobs, "verify-checks", "Report repository size and advisory test clones")
	assertWorkflowStepRunContainsAll(t, reportStep, "repository size base resolution", []string{
		`size_base="${MEMORY_BENCH_BASE:-origin/main}"`,
		`DUPLICATION_BASE="${size_base}"`,
	})
	if strings.Contains(reportStep.Run, "github.event.pull_request.base.sha") {
		t.Fatal("repository size report must use the resolved memory benchmark base instead of the event base SHA")
	}
}

func TestPRMetadataWorkflowPassesMaintainerExemptionLabel(t *testing.T) {
	t.Parallel()
	assertPullRequestTriggerTypes(t, ".github/workflows/pr-metadata.yml")

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/pr-metadata.yml", &workflow)
	validation := workflowStepByName(t, workflow.Jobs, "validate", "Validate PR title and template")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "PR metadata exemption label env", got: validation.Env["PR_REGRESSION_EXEMPT_LABEL"], want: "${{ contains(github.event.pull_request.labels.*.name, 'regression-exempt') }}"},
	})
	assertWorkflowStepRunContainsAll(t, validation, "PR metadata validation", []string{
		`--regression-exempt-label "$PR_REGRESSION_EXEMPT_LABEL"`,
	})
}

func TestPRMetadataWorkflowValidatesHeadUsingBasePolicy(t *testing.T) {
	t.Parallel()

	const path = ".github/workflows/pr-metadata.yml"
	var workflow workflowConfig
	readYAMLConfig(t, path, &workflow)
	checkout := workflowStepByName(t, workflow.Jobs, "validate", "Checkout PR metadata policy from the base")
	validation := workflowStepByName(t, workflow.Jobs, "validate", "Validate PR title and template")
	assertWorkflowStringValues(t, []workflowStringValue{
		{label: "checkout repository", got: checkout.With["repository"], want: "${{ github.repository }}"},
		{label: "checkout base", got: checkout.With["ref"], want: "${{ github.event.pull_request.base.sha }}"},
		{label: "checkout credentials", got: checkout.With["persist-credentials"], want: "false"},
		{label: "declaration head", got: validation.Env["PR_HEAD_SHA"], want: "${{ github.event.pull_request.head.sha }}"},
	})
	assertWorkflowStepRunContainsAll(t, validation, "PR metadata validation", []string{
		`^[0-9a-f]{40}$`,
		`go run ./tools/prcheck`,
	})
	var settings struct {
		Concurrency struct {
			Group            string `yaml:"group"`
			CancelInProgress bool   `yaml:"cancel-in-progress"`
		} `yaml:"concurrency"`
	}
	readYAMLConfig(t, path, &settings)
	if settings.Concurrency.Group != "pr-metadata-${{ github.event.pull_request.number }}" || !settings.Concurrency.CancelInProgress {
		t.Fatalf("metadata concurrency must cancel superseded runs for the same PR, got %+v", settings.Concurrency)
	}
}

func assertPullRequestTriggerTypes(t *testing.T, workflowPath string) {
	t.Helper()

	var workflow pullRequestTriggerWorkflow
	readYAMLConfig(t, workflowPath, &workflow)
	want := []string{"opened", "edited", "synchronize", "reopened", "ready_for_review", "labeled", "unlabeled"}
	got := workflow.On.PullRequest.Types
	if len(got) != len(want) {
		t.Fatalf("%s pull_request types = %v, want %v", workflowPath, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s pull_request types = %v, want %v", workflowPath, got, want)
		}
	}
}

func assertManualDispatchTrigger(t *testing.T, workflowPath string) {
	t.Helper()

	workflowText := readConfig(t, workflowPath)
	if !strings.Contains(workflowText, "workflow_dispatch:\n  pull_request:") {
		t.Fatalf("%s must support manual dispatch without losing pull_request triggers", workflowPath)
	}
}
