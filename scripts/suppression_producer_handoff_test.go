package scripts

import (
	"strings"
	"testing"
)

func TestSuppressionTrackingDeadlineLeavesPublicationMargin(t *testing.T) {
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	start := strings.Index(gate.Run, "job_deadline_ms=")
	if start < 0 {
		t.Fatal("missing shared suppression deadline")
	}
	guardStart := strings.Index(gate.Run, "\nassert_patchless_snapshot() {")
	guardEnd := strings.Index(gate.Run, `if [ "${patchless_count}" -gt 0 ] && {`)
	if guardStart < 0 || guardEnd <= guardStart {
		t.Fatal("missing exact snapshot guard")
	}
	lexicalGuardStart := strings.Index(gate.Run, "\nassert_lexical_snapshot() {")
	lexicalGuardEnd := strings.Index(gate.Run, "\nif [ \"${use_protected_lexical}\" = true ]; then\n  require_current_lexical_snapshot\n")
	if lexicalGuardStart < 0 || lexicalGuardEnd <= lexicalGuardStart {
		t.Fatal("missing lexical snapshot guard")
	}
	script := `set -e
fingerprints=(first second)
patchless_count=1
changed_files=2
use_protected_lexical=false
PR_BASE_SHA=base
PR_HEAD_SHA=expected
date() { printf '%s\n' "$FIXTURE_NOW"; }
gh() {
  case "$1" in
    issue) printf '%s\n' 42;;
    api) printf '%s\t%s\t%s\n' "$PR_BASE_SHA" "$FIXTURE_HEAD" "$changed_files";;
    *) return 1;;
  esac
}
sleep() { echo 'unexpected polling sleep' >&2; exit 97; }
trap 'printf "deadline=%s\n" "$job_deadline_ms"' EXIT
` + gate.Run[guardStart:guardEnd] + gate.Run[lexicalGuardStart:lexicalGuardEnd] + "\n" + gate.Run[start:]
	for _, fixture := range []struct {
		name, now, head, message string
		success                  bool
	}{
		{"published-before-deadline", "1109999", "expected", "Verified a trusted tracking issue", true},
		{"deadline-with-missing-records", "1110000", "expected", "No trusted inline suppression tracking issue", false},
		{"snapshot-changed-during-poll", "1109999", "changed", "changed during missing patch verification", false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			output, err := runShellCommand(t.TempDir(), script, map[string]string{
				"JOB_START_MS": "0", "FIXTURE_NOW": fixture.now, "FIXTURE_HEAD": fixture.head,
				"GITHUB_REPOSITORY": "octo/lopper", "PR_NUMBER": "1749",
			})
			if (err == nil) != fixture.success || !strings.Contains(output, fixture.message) || !strings.Contains(output, "deadline=1110000") {
				t.Fatalf("unexpected deadline outcome: %v\n%s", err, output)
			}
		})
	}
	// The margin below is only meaningful if the deadline origin is the job's
	// first step; otherwise earlier steps consume it unaccounted.
	first := workflow.Jobs["verify"].Steps[0]
	if first.ID != "verify_job_start" || first.Run != `echo "job-start-ms=$(date +%s%3N)" >> "${GITHUB_OUTPUT}"` {
		t.Fatalf("verify job must record its start in its first step, got %q: %q", first.Name, first.Run)
	}
	if got, want := gate.Env["JOB_START_MS"], "${{ steps.verify_job_start.outputs.job-start-ms }}"; got != want {
		t.Fatalf("suppression deadline origin = %q, want %q", got, want)
	}
	var timeout struct {
		Jobs map[string]struct {
			Minutes int `yaml:"timeout-minutes"`
		} `yaml:"jobs"`
	}
	readYAMLConfig(t, ".github/workflows/ci.yml", &timeout)
	if margin := timeout.Jobs["verify"].Minutes*60 - 1110; margin < 90 {
		t.Fatalf("suppression deadline leaves only %d seconds to publish the result", margin)
	}
}
