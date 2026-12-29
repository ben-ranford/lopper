package scripts

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The aggregate consumes only its own producer artifact with read-only API access.
// Its pull_request workflow is PR-editable; these contracts do not establish
// trusted source provenance or prevent a malicious PR deleting its own gate.
func TestSuppressionVerifyWorkflowUsesReadOnlyCurrentRunArtifact(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	verify := workflowJobByName(t, workflow.Jobs, "verify")
	assertWorkflowJobOmitsCheckout(t, verify, "suppression verify")
	assertWorkflowJobStepRunsOmitAllFold(t, verify, "suppression verify", []string{
		"go run ./", "npm install", "npx ", "./extensions/",
		"checks.create", "checks.update", "listWorkflowRunArtifacts", "listWorkflowRuns",
	})
	if got, want := verify.Permissions, (map[string]string{
		"contents": "read", "actions": "read", "issues": "read", "pull-requests": "read",
	}); !maps.Equal(got, want) {
		t.Fatalf("suppression verify job permissions = %v, want %v", got, want)
	}
	assertWorkflowStepOrder(t, verify,
		"Record verification job start",
		"Require every verification job",
		"Initialize suppression verification",
		"Download PR report inputs",
		"Validate PR report inputs",
		"Require explicit suppression evidence",
		"Verify inline suppression tracking issues were published",
	)
	for _, name := range []string{
		"Record verification job start", "Initialize suppression verification", "Download PR report inputs",
		"Validate PR report inputs", "Require explicit suppression evidence", "Verify inline suppression tracking issues were published",
	} {
		step := workflowStepByName(t, workflow.Jobs, "verify", name)
		if step.If != "${{ github.event_name == 'pull_request' && !env.ACT }}" {
			t.Fatalf("%s must run on hosted PRs and skip manual/ACT runs, got %q", name, step.If)
		}
	}
	download := workflowStepByName(t, workflow.Jobs, "verify", "Download PR report inputs")
	if got, want := download.With["artifact-ids"], "${{ needs.verify-checks.outputs.pr_report_artifact_id }}"; got != want {
		t.Fatalf("download artifact-ids = %q, want %q", got, want)
	}
	if download.With["run-id"] != "" || download.With["name"] != "" || download.With["pattern"] != "" {
		t.Fatal("download must select the producer artifact in this run without a cross-run/name fallback")
	}
	if download.With["merge-multiple"] != "true" || download.With["path"] != "${{ runner.temp }}/pr-report-inputs" {
		t.Fatal("artifact files must be downloaded directly into the validated input directory")
	}
}

func TestSuppressionVerifyInitializationRejectsMissingArtifact(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	init := workflowStepByName(t, workflow.Jobs, "verify", "Initialize suppression verification")
	assertWorkflowStepEnv(t, init, "suppression initialization", map[string]string{
		"PR_REPORT_ARTIFACT_ID": "${{ needs.verify-checks.outputs.pr_report_artifact_id }}",
	})
	for _, artifactID := range []string{"", "0", "-1", "invalid", "12345"} {
		t.Run(artifactID, func(t *testing.T) {
			dir := t.TempDir()
			outputPath := filepath.Join(dir, "output")
			output, err := runShellCommand(dir, init.Run, map[string]string{
				"PR_REPORT_ARTIFACT_ID": artifactID, "GITHUB_OUTPUT": outputPath,
			})
			if artifactID != "12345" {
				if err == nil {
					t.Fatalf("invalid artifact ID %q passed: %s", artifactID, output)
				}
				return
			}
			if err != nil {
				t.Fatalf("valid artifact ID failed: %v: %s", err, output)
			}
		})
	}
}

func TestCIWorkflowAggregatesSuppressionTrackingResult(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)

	verify := workflowJobByName(t, workflow.Jobs, "verify")
	assertWorkflowStepOrder(t, verify,
		"Initialize suppression verification",
		"Download PR report inputs",
		"Validate PR report inputs",
		"Verify inline suppression tracking issues were published",
	)

	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	if gate.If != "${{ github.event_name == 'pull_request' && !env.ACT }}" {
		t.Fatalf("suppression tracking gate must run on hosted pull requests, got if: %q", gate.If)
	}
	assertWorkflowStepEnv(t, gate, "suppression tracking gate", map[string]string{
		"GH_TOKEN":                  "${{ github.token }}",
		"GH_REPO":                   "${{ github.repository }}",
		"PR_NUMBER":                 "${{ github.event.pull_request.number }}",
		"PR_BASE_SHA":               "${{ github.event.pull_request.base.sha }}",
		"PR_BASE_REF":               "${{ github.event.pull_request.base.ref }}",
		"REPOSITORY_DEFAULT_BRANCH": "${{ github.event.repository.default_branch }}",
		"PR_HEAD_SHA":               "${{ github.event.pull_request.head.sha }}",
		"SUPPRESSIONS_FILE":         "${{ runner.temp }}/pr-report-inputs/inline-suppressions.json",
		"JOB_START_MS":              "${{ steps.verify_job_start.outputs.job-start-ms }}",
		"LOPPER_FALLBACK_AWK":       gate.Env["LOPPER_FALLBACK_AWK"],
	})
	assertWorkflowStepRunContainsAll(t, gate, "suppression tracking gate", []string{
		"jq -r '.suppressions[].fingerprint'",
		`author:github-actions[bot]`,
		`lopper-inline-suppression-pr:${PR_NUMBER}`,
		"sleep 15",
		"exit 1",
	})
	// The wait must share one deadline across every fingerprint (outer loop
	// polling all still-missing fingerprints per round), not an independent
	// wait nested inside a per-fingerprint loop -- otherwise a persistently
	// failed tracker could sleep for MAX_RECORDS x 10 minutes instead of
	// reporting promptly.
	assertWorkflowMarkerOrder(t, gate.Run, `while [ "${#missing[@]}" -gt 0 ]; do`, `for fingerprint in "${missing[@]}"; do`)
	assertWorkflowStepRunContainsAll(t, gate, "suppression tracking gate", []string{
		`missing=("${fingerprints[@]}")`,
		"still_missing=()",
		// Share the job start timestamp with a margin before the job timeout.
		"job_deadline_ms=$(( JOB_START_MS + (18 * 60 + 30) * 1000 ))",
		`now_ms="$(date +%s%3N)"`,
		`if [ "${now_ms}" -ge "${job_deadline_ms}" ]; then`,
	})
	// SUPPRESSIONS_FILE is produced by PR-controlled checked-out code (the
	// suppression detector and Makefile), so a PR could neuter it to
	// silently omit the artifact while still adding an untracked
	// suppression. The empty/missing-artifact early-outs must not be
	// trusted blindly; they must be corroborated against GitHub's own
	// (PR-uncontrollable) diff data first. This must be compared against
	// every run of the detector, not only when the artifact is fully
	// empty -- a PR could leave the detector partially working (already
	// has one published suppression, adds a second, tweaks the detector
	// to keep emitting only the first) so the artifact is nonempty but
	// under-reports.
	scanner := gate
	scanner.Run += "\n" + gate.Env["LOPPER_FALLBACK_AWK"]
	assertWorkflowStepRunContainsAll(t, scanner, "suppression tracking gate", []string{
		`https://api.github.com/repos/${GITHUB_REPOSITORY}/pulls/${PR_NUMBER}/files?per_page=100&page=${page}`,
		`curl --disable --fail --silent --show-error --proto '=https'`,
		`--header 'X-GitHub-Api-Version: 2022-11-28' --header @-`,
		`pr_files_json="$(fetch_pull_files)"`,
		"suspect_count",
		`recorded_count="${#fingerprints[@]}"`,
		// The trusted tracker's fileExtension() lowercases before matching
		// (main.GO, component.TSX), so this scope filter must too, or a
		// failed/pending trusted run on such a file wouldn't be waited for.
		`; "i")`,
		// GitHub's pull-files endpoint returns at most 3000 files -- the
		// same MAX_CHANGED_FILES limit the trusted tracker enforces -- so
		// a PR with more changed files than that can never have all of
		// them retrieved here; a suppression beyond the first 3000 would
		// be invisible to this scan while the trusted tracker correctly
		// refuses to publish anything for the oversized diff.
		`changed_files="$(gh api "repos/${GITHUB_REPOSITORY}/pulls/${PR_NUMBER}" --jq '.changed_files')"`,
		`if [ "${changed_files:-0}" -gt 3000 ]; then`,
		`pr_files_count="$(printf '%s\n' "${pr_files_json}" | jq 'length')"`,
		`if [ "${pr_files_count:-0}" -ne "${changed_files:-0}" ]; then`,
		// A tampered detector could repeat an already-tracked fingerprint
		// to pad recorded_count and mask a genuinely untracked one.
		`jq -r '.suppressions[].fingerprint' "${SUPPRESSIONS_FILE}"`,
		// GitHub omits `patch` for large/truncated files; treating that as
		// "no suspect lines" would let a PR pair an oversized file with a
		// tampered detector to make both counts read zero.
		"select(.patch == null)",
		"Refusing to trust an under-scanned diff",
		// A pure rename (status "renamed", zero additions/deletions) is also
		// patchless but genuinely has no suspect lines; the trusted tracker
		// exempts this exact shape, so the incomplete-patch scan must too or
		// every content-preserving rename fails this required check.
		`select(.status != \"renamed\" or .additions != 0 or .deletions != 0)`,
		// Comparing only cardinalities lets a PR swap a tracked suppression
		// for an untracked one of the same shape while the counts stay
		// equal; matching (file, exact line content) pairs instead ties the
		// independent scan to what was actually added.
		`suspect_pairs_file="$(mktemp)"`,
		`recorded_pairs_file="$(mktemp)"`,
		// comm requires sorted input, but deduplicating first (sort -u)
		// would collapse a PR that adds the same suspect line twice into
		// one suspect and let a tampered detector satisfy it by reporting
		// only one occurrence's record; plain `sort` preserves multiplicity
		// so comm computes a correct multiset difference instead.
		`comm -23 <(sort "${suspect_pairs_file}") <(sort "${recorded_pairs_file}")`,
		// jq's @tsv formatter escapes tab/newline/backslash/CR within a
		// field, but the suspect side reads content un-escaped straight
		// from the diff; comparing an escaped recorded pair against its
		// un-escaped suspect pair would never match a suppression whose
		// content contains one of those bytes. Emitting raw fields with an
		// explicit delimiter avoids introducing any escaping. Including
		// .line ties each record to the specific added-line position
		// the diff data from GitHub proves this pull request actually
		// added, not merely whatever line a tampered artifact claims.
		`jq -j '.suppressions[] | .file, "\u0001", (.line | tostring), "\u0001", .content, "\n"'`,
		// The trusted tracker never publishes more than MAX_RECORDS (100)
		// entries per PR; a larger recorded_count is necessarily tampered
		// and must be rejected before the polling loop issues one gh issue
		// list request per fingerprint, or a PR-controlled detector could
		// emit thousands of fingerprints and exhaust the API quota/timeout.
		`if [ "${recorded_count}" -gt 100 ]; then`,
		// Checking only the single character before a candidate comment
		// delimiter misses a marker preceded by ordinary text inside an
		// otherwise-open string literal (e.g. `"Use //nolint to
		// suppress"`); blanking out quoted-region interiors before
		// matching mirrors the trusted tracker's isInsideQuotedRegion.
		"function mask_quoted_regions(s, initial_quote,    result, i, c, quote, n, narrow_single_quote, past_comment_start, shell_language, no_escapes_in_this_quote, strict_hash_boundary_language)",
		`tolower(masked) ~ pat`,
		// Rust and C/C++ have no multi-character single-quoted strings, so
		// treating every apostrophe as a generic string delimiter would let
		// an unterminated Rust lifetime or C++ digit separator swallow the
		// rest of the line and hide a real suppression comment after it.
		`narrow_single_quote = (tolower(fname) ~ /\.(rs|c|cc|cpp|cxx|h|hh|hpp)$/)`,
		// Quote state resets per line by default; a multi-line string
		// (e.g. a JavaScript template literal) that closes partway
		// through a later added line must carry that state across, or the
		// closing delimiter looks like it opens a fresh quoted region and
		// masks a real suppression comment following it -- silently, since
		// the scan then reports no suspects rather than failing loudly.
		`shell_masked = shell_mask_expansion_closers(content, shell_state)`,
		`masked = mask_quoted_regions(shell_masked, quote_state)`,
		`quote_state = final_quote_state`,
		// GitHub's default 3-line patch context still cannot reveal a
		// construct opened further above a hunk than that window reaches;
		// seed each hunk's starting state from the complete blob fetched
		// above (bundled as the first ARGV file, read while FNR == NR)
		// instead of resetting to "no open quote" at the boundary.
		`gh api "repos/${GITHUB_REPOSITORY}/git/blobs/${file_sha}" --jq '.content' | base64 -d >"${content_tmp}"`,
		"FNR == NR {",
		"full_lines[FNR] = $0",
		"function seed_scan_states(",
		`quote_state = seeded_quote_state`,
		`scan_inputs=("${content_tmp}")`,
		`scan_inputs+=(-)`,
		`printf '%s' "${fallback_detector_source}" > "${fallback_detector_path}"`,
		`-f "${fallback_detector_path}" "${scan_inputs[@]}" <<< "${patch}"`,
		`rm -f "${content_tmp}"`,
		// An apostrophe inside a genuine line comment (e.g. "don't") is
		// comment prose, not code; a real, unquoted line-comment
		// delimiter marks that a quote left dangling from there to end
		// of line must not carry into the next line -- but does not by
		// itself change how the rest of the line is masked, since a
		// well-formed quoted span later in the same comment (e.g. a
		// backtick-quoted example) still needs its interior masked, or
		// example marker text becomes indistinguishable from a real one.
		`if ((c == "/" && substr(s, i + 1, 1) == "/") || c == "#") {`,
		`past_comment_start = 1`,
		`final_quote_state = (past_comment_start ? "" : quote)`,
		// Each record is a distinct occurrence and must have its own
		// distinct fingerprint; deduplicating with sort -u before counting
		// would let a tampered detector report two records with identical
		// (file, content) -- passing the exact-pair multiset comparison --
		// while reusing one already-tracked fingerprint for both.
		`unique_fingerprint_count="$(printf '%s\n' "${fingerprints[@]}" | sort -u | wc -l | tr -d ' ')"`,
		// Neither the exact-pair comparison (file, content) nor the
		// polling loop (fingerprint has an open issue) ties a record's own
		// fingerprint to its own file and content; PR-controlled code
		// could pair a genuinely-recorded (file, content) with an
		// unrelated, still-open fingerprint borrowed from a different
		// suppression. A fingerprint is a deterministic function of only
		// (file, content, occurrence), so it must be recomputed and
		// matched exactly.
		//
		// Searching for any occurrence for which the hash happens to
		// match (rather than deriving the one true occurrence from the
		// complete head file) would accept a fingerprint that was valid
		// on an earlier head but has since gone stale -- e.g. an
		// identical suppression published at occurrence 1 whose true
		// ordinal becomes 2 once an identical line lands in the base
		// branch ahead of it.
		"occurrence = sum(1 for candidate in lines[:line] if candidate == content)",
		"if occurrence < 1:",
		`suffix = (b"\noccurrence:%d" % occurrence) if occurrence > 1 else b""`,
		"expected = hashlib.sha256(base + suffix).hexdigest().encode()",
		"if expected != fingerprint:",
	})
	// The occurrence bundle must be built from each record's file, looked
	// up by the SHA GitHub's own pull-files response provides (not a
	// PR-controlled path), and fail closed if a record names a file
	// outside this pull request's changed files.
	assertWorkflowStepRunContainsAll(t, gate, "suppression tracking gate", []string{
		`mapfile -t occurrence_bundle_files < <(jq -r '.suppressions[].file' "${SUPPRESSIONS_FILE}" | sort -u)`,
		`occurrence_bundle_file_sha="$(printf '%s\n' "${pr_files_json}" | jq -r --arg f "${occurrence_bundle_file_name}" '[.[] | select(.filename == $f)][0].sha // empty')"`,
		`gh api "repos/${GITHUB_REPOSITORY}/git/blobs/${occurrence_bundle_file_sha}" --jq '.content' | base64 -d`,
	})
	assertWorkflowMarkerOrder(t, gate.Run, "suspect_count=", `recorded_count=0`)
	assertWorkflowMarkerOrder(t, gate.Run, `recorded_count=0`, `if [ "${recorded_count}" -gt 100 ]; then`)
	assertWorkflowMarkerOrder(t, gate.Run, `if [ "${recorded_count}" -gt 100 ]; then`, `missing_suspects="$(comm -23`)
	assertWorkflowMarkerOrder(t, gate.Run, `missing_suspects="$(comm -23`, `if [ "${missing_suspects:-0}" -gt 0 ]; then`)
	assertWorkflowMarkerOrder(t, gate.Run, `if [ "${missing_suspects:-0}" -gt 0 ]; then`, `missing=("${fingerprints[@]}")`)
	// Without a trailing marker-boundary check, a longer word like
	// "nolinter" or "nosection" would also match and could false-positive
	// this required check against an otherwise valid PR. And ".githooks/"
	// must be anchored to the repository root, matching isSourceFile()
	// and source_file_pattern exactly, or a nested .githooks/ directory
	// would similarly cause a false count mismatch.
	assertWorkflowStepRunContainsAll(t, gate, "suppression tracking gate", []string{
		`|${coverage_prefix}:[[:space:]]*ignore))"`,
		`test("^\\.githooks/|`,
	})
	// A comment delimiter needs no preceding whitespace -- it can follow
	// code directly -- so the leading boundary excludes only ":" (URL
	// schemes) rather than requiring whitespace or start-of-line; string
	// literals are handled separately by mask_quoted_regions.
	assertWorkflowStepRunContainsAll(t, gate, "suppression tracking gate", []string{
		`suspect_pattern_all="(^|[^:])`,
		`(//|/[*]+|#)`,
	})
	// Python/Ruby/YAML/shell only ever treat "#" as a comment delimiter, so
	// "//" there is not a comment start (e.g. Python floor division); the
	// active pattern must be chosen per file extension, mirroring
	// HASH_ONLY_EXTENSIONS/SLASH_STYLE_EXTENSIONS in the trusted JS tracker,
	// rather than always matching every comment style universally. Python
	// and Ruby further need the lenient "#" boundary while YAML/shell need
	// the strict one, mirroring STRICT_HASH_BOUNDARY_EXTENSIONS.
	assertWorkflowStepRunContainsAll(t, gate, "suppression tracking gate", []string{
		`suspect_pattern_hash_yaml="(^|[[:space:]])(#[[:space:]]*${marker_names})([^[:alnum:]_-]|$)"`,
		`suspect_pattern_hash_shell="(^|[[:space:];|&()])(#[[:space:]]*${marker_names})([^[:alnum:]_-]|$)"`,
		`suspect_pattern_hash_lenient="(^|[^:])(#[[:space:]]*${marker_names})([^[:alnum:]_-]|$)"`,
		`suspect_pattern_slash="(^|[^:])((//|/[*]+)[[:space:]]*${marker_names})([^[:alnum:]_-]|$)"`,
		`suspect_go_marker_pattern="^(//|/[*]+)`,
		`yaml_file_pattern=`,
		`shell_file_pattern=`,
		`lenient_hash_file_pattern=`,
		`slash_style_file_pattern=`,
		`active_suspect_pattern="${suspect_pattern_hash_yaml}"`,
		`active_suspect_pattern="${suspect_pattern_hash_shell}"`,
		`active_suspect_pattern="${suspect_pattern_hash_lenient}"`,
		`active_suspect_pattern="${suspect_pattern_slash}"`,
		`active_suspect_pattern="${suspect_pattern_all}"`,
		`awk -v pat="${active_suspect_pattern}" -v go_pat="${suspect_go_marker_pattern}" -v fname="${filename}"`,
		`contents/scripts/inline_suppression_tracker.js?ref=${PR_BASE_SHA}`,
		`scan_base_lexical_suspects`,
		`Source does not match the pull-files blob ID.`,
	})
	assertWorkflowStepRunContainsAll(t, gate, "patchless final snapshot", []string{
		"require_current_patchless_snapshot\n  echo \"No inline suppressions were recorded",
		"require_current_patchless_snapshot\necho \"Verified a trusted tracking issue",
	})
	// SUPPRESSIONS_FILE is PR-controlled, and each fingerprint from it is
	// later interpolated directly into a `gh issue list --jq` expression;
	// an unvalidated value containing jq syntax (e.g. `")))] | 1 #`) could
	// make an empty search result look like a match, defeating the whole
	// verification. Every fingerprint must be validated as a 64-character
	// hex digest before any of them are used, closing that injection path.
	assertWorkflowMarkerOrder(t, gate.Run, `recorded_count="${#fingerprints[@]}"`, `if [[ ! "${fingerprint}" =~ ^[0-9a-f]{64}$ ]]; then`)
	assertWorkflowMarkerOrder(t, gate.Run, `if [[ ! "${fingerprint}" =~ ^[0-9a-f]{64}$ ]]; then`, `if [ "${recorded_count}" -gt 100 ]; then`)
	// A substring `contains` check on the tracking issue body accepts the
	// marker text anywhere, including inside an attacker-controlled echoed
	// "Source line"; the poll must require it in the canonical first-two-
	// lines header position, matching issueBodyIncludesMarker's contract.
	assertWorkflowStepRunContainsAll(t, gate, "suppression tracking gate", []string{
		`test(\"^<!-- lopper-inline-suppression:${fingerprint} -->\\n<!-- lopper-inline-suppression-pr:${PR_NUMBER} -->\")`,
	})
}

// fingerprintBindingInvocation extracts the fingerprint-binding script
// assignment plus its immediately following invocation line from the gate's
// run text, so callers can execute the real embedded script rather than
// asserting on its source text.
func fingerprintBindingInvocation(t *testing.T, run string) string {
	t.Helper()

	const startMarker = "fingerprint_binding_script='"
	const endMarker = `fingerprint_binding_dedented="$(printf '%s' "${fingerprint_binding_script}" | python3 -c 'import sys, textwrap; sys.stdout.write(textwrap.dedent(sys.stdin.read()))')"` + "\n"
	startIdx := strings.Index(run, startMarker)
	if startIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the fingerprint-binding script")
	}
	endIdx := strings.Index(run[startIdx:], endMarker)
	if endIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the fingerprint-binding dedent line")
	}
	invocationStart := startIdx + endIdx + len(endMarker)
	invocationEnd := strings.Index(run[invocationStart:], "\n")
	if invocationEnd == -1 {
		t.Fatalf("suppression tracking gate is missing the fingerprint-binding invocation line")
	}
	return run[startIdx : invocationStart+invocationEnd]
}

// TestCIWorkflowFingerprintBindingScriptExecutesCorrectly actually runs the
// embedded Python fingerprint-binding script (not just asserting on its
// source text): the script is indented to satisfy the YAML block scalar it
// lives in, and python3 -c rejects indented top-level code, so a purely
// textual assertion could never catch that mismatch -- it takes real
// execution, which is exactly how this bug first reached CI.
func TestCIWorkflowFingerprintBindingScriptExecutesCorrectly(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	invocation := fingerprintBindingInvocation(t, gate.Run)
	dir := t.TempDir()
	suppressionsPath := filepath.Join(dir, "inline-suppressions.json")
	bundlePath := filepath.Join(dir, "occurrence-bundle")
	writeFile(t, bundlePath, "\x01main.go\nline one\n")

	// The extracted invocation line itself sets OCCURRENCE_BUNDLE_FILE from
	// this bash variable (OCCURRENCE_BUNDLE_FILE="${occurrence_bundle_file}"
	// python3 ...), so it must be defined here rather than passed only via
	// the process environment.
	script := "set -euo pipefail\noccurrence_bundle_file=" + shellQuote(bundlePath) + "\n" + invocation

	valid := suppressionFingerprint("main.go", "line one", 1)
	writeFile(t, suppressionsPath, `{"suppressions":[{"file":"main.go","content":"line one","fingerprint":"`+valid+`","line":1}]}`)
	if output, err := runShellCommand(dir, script, map[string]string{"SUPPRESSIONS_FILE": suppressionsPath}); err != nil {
		t.Fatalf("expected a fingerprint bound to its own (file, content, true occurrence) to pass, output:\n%s", output)
	}

	reused := suppressionFingerprint("main.go", "different content", 1)
	writeFile(t, suppressionsPath, `{"suppressions":[{"file":"main.go","content":"line one","fingerprint":"`+reused+`","line":1}]}`)
	output, err := runShellCommand(dir, script, map[string]string{"SUPPRESSIONS_FILE": suppressionsPath})
	if err == nil {
		t.Fatalf("expected a fingerprint reused from different content to be rejected, output:\n%s", output)
	}
	if !strings.Contains(output, "does not match its own recorded file, content, and true occurrence") {
		t.Fatalf("expected a fingerprint-binding rejection message, got:\n%s", output)
	}
}

// TestCIWorkflowMissingSuspectsCheckRejectsARecordBoundToTheWrongLine
// actually runs the real recorded_pairs_file build and the missing_suspects
// comparison against a SUPPRESSIONS_FILE record whose (file, content) is
// genuinely a suspect but whose claimed line is not the one GitHub's own
// diff data shows was actually added -- reproducing the exact scenario the
// line-binding Codex finding described: a tampered artifact could
// previously bind a real (file, content) pair to an unrelated, unchanged
// line, letting the true occurrence at the real position drift undetected.
func TestCIWorkflowMissingSuspectsCheckRejectsARecordBoundToTheWrongLine(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	const recordedLine = `jq -j '.suppressions[] | .file, "\u0001", (.line | tostring), "\u0001", .content, "\n"' "${SUPPRESSIONS_FILE}" > "${recorded_pairs_file}"`
	if !strings.Contains(gate.Run, recordedLine) {
		t.Fatalf("suppression tracking gate is missing the recorded_pairs_file build")
	}

	const missingLine = `missing_suspects="$(comm -23 <(sort "${suspect_pairs_file}") <(sort "${recorded_pairs_file}") | wc -l | tr -d ' ')"`
	if !strings.Contains(gate.Run, missingLine) {
		t.Fatalf("suppression tracking gate is missing the missing_suspects comparison")
	}

	script := "set -euo pipefail\nrecorded_pairs_file=\"$(mktemp)\"\n" + recordedLine + "\n" + missingLine + "\nprintf '%s' \"${missing_suspects}\"\n"

	dir := t.TempDir()
	suppressionsPath := filepath.Join(dir, "inline-suppressions.json")
	suspectPairsPath := filepath.Join(dir, "suspect-pairs")
	// The real suspect scan would produce this for a genuine "// noqa"
	// added at line 7 of some_file.go.
	writeFile(t, suspectPairsPath, "some_file.go\x017\x01value := unsafe() //noqa\n")

	fingerprint := suppressionFingerprint("some_file.go", "value := unsafe() //noqa", 1)
	wrongLineJSON := `{"suppressions":[{"file":"some_file.go","content":"value := unsafe() //noqa","fingerprint":"` + fingerprint + `","line":3}]}`
	writeFile(t, suppressionsPath, wrongLineJSON)
	output, err := runShellCommand(dir, script, map[string]string{
		"SUPPRESSIONS_FILE":  suppressionsPath,
		"suspect_pairs_file": suspectPairsPath,
	})
	if err != nil {
		t.Fatalf("expected the comparison to run, output:\n%s", output)
	}
	if strings.TrimSpace(output) == "0" {
		t.Fatalf("expected a record bound to the wrong line to still count as a missing suspect, output:\n%q", output)
	}

	correctLineJSON := `{"suppressions":[{"file":"some_file.go","content":"value := unsafe() //noqa","fingerprint":"` + fingerprint + `","line":7}]}`
	writeFile(t, suppressionsPath, correctLineJSON)
	output, err = runShellCommand(dir, script, map[string]string{
		"SUPPRESSIONS_FILE":  suppressionsPath,
		"suspect_pairs_file": suspectPairsPath,
	})
	if err != nil {
		t.Fatalf("expected the comparison to run, output:\n%s", output)
	}
	if strings.TrimSpace(output) != "0" {
		t.Fatalf("expected a record bound to the correct line to satisfy the suspect, output:\n%q", output)
	}
}

// TestCIWorkflowFingerprintBindingRejectsAStaleOccurrenceAfterBaseDrift
// reproduces the exact scenario the occurrence-ordinal Codex finding
// described: an identical suppression published at occurrence 1 on an
// earlier head, where the base branch has since gained an identical line
// ahead of this pull request's own, making the true occurrence 2. A
// fingerprint that is merely valid for *some* ordinal (the old occurrence-1
// shape) must not satisfy the gate; only the one true occurrence -- derived
// from the complete head file, not searched for -- may.
func TestCIWorkflowFingerprintBindingRejectsAStaleOccurrenceAfterBaseDrift(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	invocation := fingerprintBindingInvocation(t, gate.Run)
	dir := t.TempDir()
	suppressionsPath := filepath.Join(dir, "inline-suppressions.json")
	bundlePath := filepath.Join(dir, "occurrence-bundle")
	// An identical line now appears at both line 1 and line 4: the pull
	// request's own added line (line 4) is now the *second* occurrence,
	// even though it was the first (and only) one when originally
	// published.
	writeFile(t, bundlePath, "\x01main.go\ntarget line\nother\ncode\ntarget line\n")

	script := "set -euo pipefail\noccurrence_bundle_file=" + shellQuote(bundlePath) + "\n" + invocation

	stale := suppressionFingerprint("main.go", "target line", 1)
	writeFile(t, suppressionsPath, `{"suppressions":[{"file":"main.go","content":"target line","fingerprint":"`+stale+`","line":4}]}`)
	output, err := runShellCommand(dir, script, map[string]string{"SUPPRESSIONS_FILE": suppressionsPath})
	if err == nil {
		t.Fatalf("expected a stale occurrence-1 fingerprint to be rejected once the true occurrence became 2, output:\n%s", output)
	}
	if !strings.Contains(output, "true occurrence 2") {
		t.Fatalf("expected a true-occurrence-2 rejection message, got:\n%s", output)
	}

	correct := suppressionFingerprint("main.go", "target line", 2)
	writeFile(t, suppressionsPath, `{"suppressions":[{"file":"main.go","content":"target line","fingerprint":"`+correct+`","line":4}]}`)
	if output, err := runShellCommand(dir, script, map[string]string{"SUPPRESSIONS_FILE": suppressionsPath}); err != nil {
		t.Fatalf("expected the true occurrence-2 fingerprint to pass, output:\n%s", output)
	}

	forged := suppressionFingerprint("main.go", "never appears in the file", 1)
	writeFile(t, suppressionsPath, `{"suppressions":[{"file":"main.go","content":"never appears in the file","fingerprint":"`+forged+`","line":1}]}`)
	output, err = runShellCommand(dir, script, map[string]string{"SUPPRESSIONS_FILE": suppressionsPath})
	if err == nil {
		t.Fatalf("expected a record whose content never appears in the head file to be rejected, output:\n%s", output)
	}
	if !strings.Contains(output, "does not actually appear at its claimed line") {
		t.Fatalf("expected a does-not-appear rejection message, got:\n%s", output)
	}
}

func TestCIWorkflowFlattensPaginatedPullFilesResponse(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	start := strings.Index(gate.Run, "pull_files_pages() {")
	end := strings.Index(gate.Run, "# Missing patches require")
	if start < 0 || end <= start {
		t.Fatal("cannot locate the pull-files transport and count check")
	}
	script := "set -euo pipefail\nchanged_files=101\n" + gate.Run[start:end] + "\nprintf '%s' \"${pr_files_json}\"\n"

	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	writeFileMode(t, filepath.Join(binDir, "curl"), `#!/usr/bin/env bash
set -eu
IFS= read -r auth
test "$auth" = "Authorization: Bearer fixture"
case "${!#}" in
  "https://api.github.com/repos/octo/lopper/pulls/1/files?per_page=100&page=1")
    jq -nc '[range(0;100) | {filename: (tostring + ".go")}]';;
  "https://api.github.com/repos/octo/lopper/pulls/1/files?per_page=100&page=2")
    test "${FAIL_PAGE:-}" != 2
    printf '%s\n' "$SECOND_PAGE";;
  *) exit 1;;
esac
`, 0o755)
	const patch = `literal \u0001`
	page, err := json.Marshal([]map[string]string{{"filename": "last.js", "patch": patch}})
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"PATH":              binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GITHUB_REPOSITORY": "octo/lopper",
		"PR_NUMBER":         "1",
		"GH_TOKEN":          "fixture",
		"SECOND_PAGE":       string(page),
	}
	output, err := runShellCommand(dir, script, env)
	if err != nil {
		t.Fatalf("expected the pr_files_json fetch to run, output:\n%s", output)
	}
	var entries []map[string]string
	if err := json.Unmarshal([]byte(output), &entries); err != nil {
		t.Fatalf("decode flattened pages: %v", err)
	}
	if len(entries) != 101 || entries[100]["patch"] != patch {
		t.Fatalf("expected a flat 101-element array and exact second-page patch, got %q", output)
	}
	for _, tc := range []struct {
		name, key, value string
	}{
		{"second request fails", "FAIL_PAGE", "2"},
		{"malformed response", "SECOND_PAGE", "{"},
		{"non-array response", "SECOND_PAGE", "{}"},
		{"incomplete file list", "SECOND_PAGE", "[]"},
		{"invalid repository path", "GITHUB_REPOSITORY", "octo/.."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caseEnv := maps.Clone(env)
			caseEnv[tc.key] = tc.value
			if output, err := runShellCommand(dir, script, caseEnv); err == nil {
				t.Fatalf("expected pull-files fetch or count check to fail, got %q", output)
			}
		})
	}
}

// TestCIWorkflowSuspectScanSeedsQuoteStateFromBlobContent actually runs the
// embedded per-file suspect scan (not just asserting on its source text)
// against a synthetic file whose closing template-literal backtick sits
// further above a hunk than the patch's own context window reaches -- the
// exact gap a purely textual assertion could never catch, since the awk
// program is syntactically identical whether or not the seeding logic is
// wired up correctly to the blob it just fetched.
// runSuspectScan executes the real per-file suspect scan loop body from the
// "verify" gate against a synthetic file_json fixture, stubbing `gh` to
// serve the given blob content for any `gh api` call.
func runSuspectScan(t *testing.T, varsBlock, loopBody, filename, patch, blob string) (string, error) {
	t.Helper()
	file := suspectScanFile{filename: filename, patch: patch, blob: blob}
	return runSuspectScanWithEnv(t, varsBlock, loopBody, file, nil)
}

type suspectScanFile struct {
	filename string
	patch    string
	blob     string
}

func runSuspectScanWithEnv(t *testing.T, varsBlock, loopBody string, file suspectScanFile, overrides map[string]string) (string, error) {
	t.Helper()

	cmd := exec.Command("git", "hash-object", "--stdin")
	cmd.Stdin = strings.NewReader(file.blob)
	objectID, err := cmd.Output()
	if err != nil {
		t.Fatalf("hash source fixture: %v", err)
	}
	fileSHA := strings.TrimSpace(string(objectID))
	fileJSON, err := json.Marshal(map[string]string{"filename": file.filename, "sha": fileSHA, "patch": file.patch})
	if err != nil {
		t.Fatalf("marshal file_json fixture: %v", err)
	}

	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	const fakeGH = `#!/usr/bin/env bash
if [ "$1" != api ]; then exit 1; fi
case "$2" in
  "repos/octo/lopper/git/blobs/$BLOB_SHA") printf '%s' "$BLOB_CONTENT_B64" ;;
  "repos/octo/lopper/contents/scripts/inline_suppression_tracker.js?ref=$PR_BASE_SHA") cat "$DETECTOR_RESPONSE" ;;
  *) exit 1 ;;
esac
`
	writeFileMode(t, filepath.Join(binDir, "gh"), fakeGH, 0o755)
	responsePath := filepath.Join(dir, "detector.json")
	writeFile(t, responsePath, baseClassifierContents(t, readFile(t, "inline_suppression_tracker.js")))

	script := "set -euo pipefail\n" + varsBlock + "\nfile_json=" + shellQuote(string(fileJSON)) + "\n" + loopBody
	env := map[string]string{
		"PATH":                      binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"BLOB_CONTENT_B64":          base64.StdEncoding.EncodeToString([]byte(file.blob)),
		"BLOB_SHA":                  fileSHA,
		"DETECTOR_RESPONSE":         responsePath,
		"GITHUB_REPOSITORY":         "octo/lopper",
		"PR_BASE_SHA":               strings.Repeat("b", 40),
		"PR_BASE_REF":               "main",
		"REPOSITORY_DEFAULT_BRANCH": "main",
	}
	maps.Copy(env, overrides)
	return runShellCommand(dir, script, env)
}

func baseClassifierContents(t *testing.T, detector string) string {
	t.Helper()
	hash := exec.Command("git", "hash-object", "--stdin", "--no-filters")
	hash.Stdin = strings.NewReader(detector)
	oid, err := hash.Output()
	if err != nil {
		t.Fatalf("hash classifier fixture: %v", err)
	}
	sourceJSON, err := json.Marshal(map[string]any{
		"type": "file", "path": "scripts/inline_suppression_tracker.js", "encoding": "base64",
		"content": base64.StdEncoding.EncodeToString([]byte(detector)),
		"sha":     strings.TrimSpace(string(oid)), "size": len(detector),
	})
	if err != nil {
		t.Fatalf("marshal classifier fixture: %v", err)
	}
	return string(sourceJSON)
}

func TestCIWorkflowSuspectScanRejectsUnverifiedBaseClassifier(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	damagedResponse := filepath.Join(t.TempDir(), "classifier.json")
	writeFile(t, damagedResponse, `{"type":"file","path":"scripts/inline_suppression_tracker.js","encoding":"base64","content":"IA==","sha":"0000000000000000000000000000000000000000","size":1}`)
	source := "package fixture //" + "no" + "lint\n"
	for _, tc := range []struct {
		name      string
		overrides map[string]string
	}{
		{"mutable base", map[string]string{"PR_BASE_SHA": "main"}},
		{"missing classifier", map[string]string{"DETECTOR_RESPONSE": filepath.Join(t.TempDir(), "missing")}},
		{"incorrect source bytes", map[string]string{"BLOB_CONTENT_B64": "YQ=="}},
		{"incorrect Git object identity", map[string]string{"DETECTOR_RESPONSE": damagedResponse}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := suspectScanFile{filename: "fixture.go", patch: "@@ -0,0 +1 @@\n+" + source, blob: source}
			output, err := runSuspectScanWithEnv(t, varsBlock, loopBody, file, tc.overrides)
			if err == nil || strings.Contains(output, "fixture.go\x01") {
				t.Fatalf("expected a hard failure before emitting suspect evidence, got %v: %q", err, output)
			}
		})
	}
}

func TestCIWorkflowSuspectScanAuthenticatesDefaultSnapshot(t *testing.T) {
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	start := strings.Index(gate.Run, "assert_lexical_snapshot() {")
	end := strings.Index(gate.Run, "  require_current_lexical_snapshot\n  refreshed_files=")
	if start < 0 || end <= start {
		t.Fatal("missing lexical snapshot guard")
	}
	dir := t.TempDir()
	writeFileMode(t, filepath.Join(dir, "gh"), `#!/usr/bin/env bash
case "$2" in
  repos/octo/lopper/pulls/7) printf 'open	main	%s	%s	1' "$PR_BASE_SHA" "${LIVE_HEAD:-$PR_HEAD_SHA}" ;;
  repos/octo/lopper) printf 'octo/lopper	%s' "${LIVE_DEFAULT:-main}" ;;
  repos/octo/lopper/git/ref/heads/main) printf 'refs/heads/main	commit	%s' "${LIVE_POLICY:-$PR_BASE_SHA}" ;;
  *) exit 1 ;;
esac
`, 0o755)
	env := map[string]string{
		"PATH":              dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GITHUB_REPOSITORY": "octo/lopper", "PR_NUMBER": "7", "PR_BASE_REF": "main",
		"PR_HEAD_SHA": strings.Repeat("a", 40), "PR_BASE_SHA": strings.Repeat("b", 40),
	}
	guard := strings.TrimSuffix(gate.Run[start:end], `if [ "${use_protected_lexical}" = true ]; then`+"\n")
	script := "set -euo pipefail\nuse_protected_lexical=true\nchanged_files=1\n" + guard +
		"require_current_lexical_snapshot\n" + `export LIVE_HEAD="${SECOND_HEAD:-$PR_HEAD_SHA}"` + "\nrequire_current_lexical_snapshot"
	for _, changed := range []string{"", "LIVE_DEFAULT", "LIVE_POLICY", "LIVE_HEAD", "SECOND_HEAD"} {
		checkEnv := maps.Clone(env)
		if changed != "" {
			checkEnv[changed] = "different"
		}
		output, err := runShellCommand(dir, script, checkEnv)
		if (err != nil) != (changed != "") {
			t.Errorf("snapshot fixture %q returned %v: %s", changed, err, output)
		}
	}
}

func TestCIWorkflowSuspectScanMatchesBoundedLexicalCases(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	for _, fixture := range inlineSuppressionLexicalFixtures() {
		t.Run(fixture.file, func(t *testing.T) {
			lines := strings.Split(strings.TrimSuffix(fixture.content, "\n"), "\n")
			patch := fmt.Sprintf("@@ -0,0 +1,%d @@\n+%s", len(lines), strings.Join(lines, "\n+"))
			output, err := runSuspectScan(t, varsBlock, loopBody, fixture.file, patch, fixture.content)
			if err != nil {
				t.Fatalf("verifier failed: %v: %s", err, output)
			}
			var expected strings.Builder
			for _, line := range fixture.lines {
				fmt.Fprintf(&expected, "%s\x01%d\x01%s\n", fixture.file, line, strings.TrimSuffix(lines[line-1], "\r"))
			}
			if output != expected.String() {
				t.Errorf("verifier output = %q, want %q", output, expected.String())
			}
		})
	}
}

// TestCIWorkflowSuspectScanDetectsMarkersAcrossLanguageQuotingRules actually
// runs the embedded per-file suspect scan (not just asserting on its source
// text) against synthetic files covering three independent Codex-described
// scenarios: a template-literal backtick opening further above a hunk than
// the patch's own context window reveals, a hash marker immediately after
// code with no space in a language that needs no free-standing rule, and a
// single-quoted shell string whose trailing backslash is a literal
// character, not an escape. Table-driven so the shared scan-and-assert
// shape exists exactly once.
func TestCIWorkflowSuspectScanDetectsMarkersAcrossLanguageQuotingRules(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)

	type scanCase struct {
		name     string
		filename string
		blob     string
		patch    string
		want     string
	}
	cases := []scanCase{
		{
			// The opening backtick sits 3 lines above the hunk -- further
			// back than the patch's own 3-line context window reveals (the
			// hunk below starts at "line2", one line after the opener).
			name:     "seeds quote state from blob content beyond the patch context window",
			filename: "tpl.js",
			blob: "package main\n\nvar tpl = `line1\nline2\nline3\nline4\ntail`; //" +
				"eslint-disable-line rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
			patch: "@@ -4,4 +4,4 @@\n line2\n line3\n line4\n-tail`;\n+tail`; //" +
				"eslint-disable-line rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
			want: "tpl.js\x017\x01tail`; //eslint-disable-line",
		},
		{
			name:     "does not require a free-standing hash in Python",
			filename: "calc.py",
			blob:     "value = safe()\n",
			patch:    "@@ -1 +1 @@\n-value = safe()\n+value = unsafe()#noqa rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
			want:     "calc.py\x011\x01value = unsafe()#noqa",
		},
		{
			// POSIX shell single-quoted strings have no escape character:
			// the backslash before the closing quote is literal, so the
			// string closes there and the real marker after it is a
			// suspect, not masked as still-quoted content.
			name:     "honors shell single-quote escaping rules",
			filename: "build.sh",
			blob:     "echo foo\n",
			patch:    "@@ -1 +1 @@\n-echo foo\n+echo 'foo\\' #noqa rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
			want:     "build.sh\x011\x01echo 'foo\\' #noqa",
		},
		{
			// A CRLF-encoded file preserves a trailing "\r" as part of
			// each diff line's content; the suspect record built from it
			// must strip that CR, matching what the trusted tracker
			// computes for the same line, or the two never agree on the
			// exact content that was actually added.
			name:     "strips a trailing CR from a CRLF-encoded file",
			filename: "main.go",
			blob:     "package main //nolint:staticcheck // rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\r\n",
			patch:    "@@ -1 +1 @@\r\n-package main\r\n+package main //nolint:staticcheck // rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\r\n",
			want:     "main.go\x011\x01package main //nolint:staticcheck",
		},
	}

	// Each adjacency case adds one line; derive its matching blob, patch,
	// and record prefix so those representations cannot drift apart.
	for _, adjacent := range []struct {
		name     string
		filename string
		content  string
	}{
		{"detects a slash marker after a Go label", "retry.go", "retry://nolint:staticcheck"},
		{"detects a block marker after a Go label", "retry.go", "retry:/*nolint"},
	} {
		line := adjacent.content + " rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n"
		cases = append(cases, scanCase{
			name:     adjacent.name,
			filename: adjacent.filename,
			blob:     line,
			patch:    "@@ -0,0 +1 @@\n+" + line,
			want:     adjacent.filename + "\x011\x01" + adjacent.content,
		})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			output, err := runSuspectScan(t, varsBlock, loopBody, tc.filename, tc.patch, tc.blob)
			if err != nil {
				t.Fatalf("expected the suspect scan to run, output:\n%s", output)
			}
			if !strings.Contains(output, tc.want) {
				t.Fatalf("expected %q in the suspect scan output, got:\n%q", tc.want, output)
			}
			if strings.Contains(output, "\r") {
				t.Fatalf("expected no bare CR in the suspect scan output, got:\n%q", output)
			}
		})
	}
}

func TestCIWorkflowSuspectScanDetectsShellOperatorComment(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	line := "echo hi;#nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n"
	out, err := runSuspectScan(t, varsBlock, loopBody, "build.sh", "@@ -0,0 +1 @@\n+"+line, line)
	if err != nil || !strings.Contains(out, "build.sh\x011\x01echo hi;#nolint") {
		t.Fatalf("expected shell comment suspect, output=%q err=%v", out, err)
	}
}

// TestCIWorkflowSuspectScanRequiresAFreeStandingHashInAHashOnlyLanguage
// actually runs the embedded per-file suspect scan against a YAML file
// whose added line contains "#" only as part of a URL fragment identifier,
// not a comment, proving the independent scan agrees with the trusted
// tracker and the shell detector that a hash-only language's "#" must be
// free-standing to count.
func TestCIWorkflowSuspectScanRequiresAFreeStandingHashInAHashOnlyLanguage(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)

	fragmentBlob := "url: https://example.test/#noqa\n"
	fragmentPatch := "@@ -0,0 +1 @@\n+url: https://example.test/#noqa\n"
	output, err := runSuspectScan(t, varsBlock, loopBody, "deploy.yaml", fragmentPatch, fragmentBlob)
	if err != nil {
		t.Fatalf("expected the suspect scan to run for the URL fragment case, output:\n%s", output)
	}
	if strings.Contains(output, "deploy.yaml\x01") {
		t.Fatalf("expected no suspect for a \"#\" embedded in a URL fragment, output:\n%q", output)
	}

	genuineBlob := "url: https://example.test/path # noqa\n"
	genuinePatch := "@@ -0,0 +1 @@\n+url: https://example.test/path # noqa\n"
	output, err = runSuspectScan(t, varsBlock, loopBody, "deploy.yaml", genuinePatch, genuineBlob)
	if err != nil {
		t.Fatalf("expected the suspect scan to run for the free-standing hash case, output:\n%s", output)
	}
	if !strings.Contains(output, "deploy.yaml\x01") {
		t.Fatalf("expected a suspect for a genuine free-standing \"#\" marker, output:\n%q", output)
	}
}

func TestCIWorkflowSuspectScanRespectsShellOperatorEscapes(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)

	escaped := "echo hi\\;#nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n"
	output, err := runSuspectScan(t, varsBlock, loopBody, "build.sh", "@@ -0,0 +1 @@\n+"+escaped, escaped)
	if err != nil {
		t.Fatalf("expected the escaped shell operator scan to run, output:\n%s", output)
	}
	if strings.Contains(output, "build.sh\x01") {
		t.Fatalf("expected no suspect after an escaped shell operator, output:\n%q", output)
	}

	doubleEscaped := "echo hi\\\\;#nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n"
	output, err = runSuspectScan(t, varsBlock, loopBody, "build.sh", "@@ -0,0 +1 @@\n+"+doubleEscaped, doubleEscaped)
	if err != nil {
		t.Fatalf("expected the double-escaped shell operator scan to run, output:\n%s", output)
	}
	if !strings.Contains(output, "build.sh\x01") {
		t.Fatalf("expected a suspect after an unescaped shell operator, output:\n%q", output)
	}
}

func TestCIWorkflowSuspectScanDistinguishesShellSubstitutionClosers(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	for _, tc := range shellFileBoundaryCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			line := tc.target + "nolint rationale=temporary parser false positive; owner=@security; remove-when=parser fixed"
			linePos := strings.Count(tc.prefix, "\n") + 1
			patch := fmt.Sprintf("@@ -%d +%d @@\n-old\n+%s\n", linePos, linePos, line)
			out, err := runSuspectScan(t, varsBlock, loopBody, tc.file, patch, tc.prefix+line+"\n"+tc.suffix)
			if err != nil {
				t.Fatalf("suspect scan failed: %v\n%s", err, out)
			}
			want := fmt.Sprintf("%s\x01%d\x01%s", tc.file, linePos, line)
			if got := strings.Contains(out, want); got != tc.wantComment {
				t.Fatalf("comment detected=%v, want %v: %q", got, tc.wantComment, out)
			}
			if !tc.wantComment && strings.Contains(out, tc.file+"\x01") {
				t.Fatalf("unexpected suspect record: %q", out)
			}
		})
	}
}

func TestCIWorkflowSuspectScanDetectsGoColonCommentBoundaries(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)

	for _, line := range []string{
		"réessayer://nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
		"goto retry; retry://nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
		"case 1://nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
		"default:/*nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n",
	} {
		output, err := runSuspectScan(t, varsBlock, loopBody, "retry.go", "@@ -0,0 +1 @@\n+"+line, line)
		if err != nil {
			t.Fatalf("expected the Go colon-comment scan to run, output:\n%s", output)
		}
		if !strings.Contains(output, "retry.go\x01") {
			t.Fatalf("expected a suspect for a Go colon-comment boundary, output:\n%q", output)
		}
	}
}

func TestCIWorkflowSuspectScanDetectsCaseVariantGoColonMarkers(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	for _, line := range goColonCaseVariantLines() {
		out, err := runSuspectScan(t, varsBlock, loopBody, "retry.go", "@@ -0,0 +1 @@\n+"+line+"\n", line+"\n")
		if err != nil || !strings.Contains(out, "retry.go\x011\x01"+line) {
			t.Fatalf("expected original case-variant suspect, got %v: %q", err, out)
		}
	}
}

func TestCIWorkflowSuspectScanDetectsQuotedShellMarkerCaseVariants(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	for _, line := range quotedShellMarkerCaseVariants() {
		content := "v=\"$(\n" + line + "\n)\"\n"
		out, err := runSuspectScan(t, varsBlock, loopBody, "build.sh", "@@ -2 +2 @@\n-old\n+"+line+"\n", content)
		if err != nil || !strings.Contains(out, "build.sh\x012\x01"+line) {
			t.Fatalf("expected original shell suspect, got %v: %q", err, out)
		}
	}
}

func TestCIWorkflowSuspectScanCarriesGoColonLineComments(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)

	lineComment := "retry:// don't use this path\nvalue := unsafe() //nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n"
	patch := "@@ -0,0 +1,2 @@\n+retry:// don't use this path\n+value := unsafe() //nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard\n"
	output, err := runSuspectScan(t, varsBlock, loopBody, "retry.go", patch, lineComment)
	if err != nil {
		t.Fatalf("expected the Go colon line-comment scan to run, output:\n%s", output)
	}
	if !strings.Contains(output, "retry.go\x012\x01") {
		t.Fatalf("expected the second-line suspect after a Go colon line comment, output:\n%q", output)
	}

	prose := "retry:// docs http://nolint.example.test\n"
	output, err = runSuspectScan(t, varsBlock, loopBody, "retry.go", "@@ -0,0 +1 @@\n+"+prose, prose)
	if err != nil {
		t.Fatalf("expected the Go colon comment-prose scan to run, output:\n%s", output)
	}
	if strings.Contains(output, "retry.go\x01") {
		t.Fatalf("expected no suspect for a URL in Go colon comment prose, output:\n%q", output)
	}

	for _, prose := range []string{
		"/* docs http://nolint.example.test */ _ = 1\n",
		"retry:/* docs http://nolint.example.test */ _ = 1\n",
	} {
		output, err = runSuspectScan(t, varsBlock, loopBody, "retry.go", "@@ -0,0 +1 @@\n+"+prose, prose)
		if err != nil {
			t.Fatalf("expected the Go block-comment prose scan to run, output:\n%s", output)
		}
		if strings.Contains(output, "retry.go\x01") {
			t.Fatalf("expected no suspect for a URL in Go block-comment prose, output:\n%q", output)
		}
	}

	marker := "nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard"
	blockBlob := "/* docs begin\nhttp://" + marker + "\n*/\nretry://" + marker + "\n"
	output, err = runSuspectScan(t, varsBlock, loopBody, "retry.go", "@@ -2 +2 @@\n+http://"+marker+"\n", blockBlob)
	if err != nil {
		t.Fatalf("expected the seeded Go block-comment scan to run, output:\n%s", output)
	}
	if strings.Contains(output, "retry.go\x01") {
		t.Fatalf("expected no suspect inside a Go block comment opened before the hunk, output:\n%q", output)
	}

	output, err = runSuspectScan(t, varsBlock, loopBody, "retry.go", "@@ -4 +4 @@\n+retry://"+marker+"\n", blockBlob)
	if err != nil {
		t.Fatalf("expected the post-block Go colon scan to run, output:\n%s", output)
	}
	if !strings.Contains(output, "retry.go\x014\x01") {
		t.Fatalf("expected a suspect after a seeded Go block comment closes, output:\n%q", output)
	}
}

func TestCIWorkflowSuspectScanKeepsIndependentGoLexicalState(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	marker := "nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard"

	cases := []struct {
		name  string
		patch string
		blob  string
		line  int
	}{
		{
			name:  "line-comment block delimiter does not open a block",
			patch: "@@ -0,0 +1,2 @@\n+// docs /*\n+retry://" + marker + "\n",
			blob:  "// docs /*\nretry://" + marker + "\n",
			line:  2,
		},
		{
			name:  "context line-comment delimiter does not seed a block",
			patch: "@@ -1,2 +1,2 @@\n // docs /*\n-old\n+retry://" + marker + "\n",
			blob:  "// docs /*\nretry://" + marker + "\n",
			line:  2,
		},
		{
			name:  "apostrophe in block prose does not keep state open",
			patch: "@@ -0,0 +1,3 @@\n+/* don't treat this as a quote\n+*/\n+retry://" + marker + "\n",
			blob:  "/* don't treat this as a quote\n*/\nretry://" + marker + "\n",
			line:  3,
		},
		{
			name:  "seeded raw backslash closes at its backtick",
			patch: "@@ -5 +5 @@\n-old\n+retry://" + marker + "\n",
			blob:  "package retry\nfunc f() {\n_ = `multiline raw string\nends with a backslash\\`\nretry://" + marker + "\nreturn\n}\n",
			line:  5,
		},
	}

	scans := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "verified default branch"},
		{name: "independent stacked fallback", overrides: map[string]string{
			"PR_BASE_REF": "feature/parent", "DETECTOR_RESPONSE": filepath.Join(t.TempDir(), "unexpected-detector.json"),
		}},
	}
	for _, scan := range scans {
		t.Run(scan.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					file := suspectScanFile{filename: "retry.go", patch: tc.patch, blob: tc.blob}
					output, err := runSuspectScanWithEnv(t, varsBlock, loopBody, file, scan.overrides)
					if err != nil {
						t.Fatalf("expected the Go-state scan to run: %v\n%s", err, output)
					}
					if want := fmt.Sprintf("retry.go\x01%d\x01retry://%s\n", tc.line, marker); output != want {
						t.Fatalf("workflow suspect output = %q, want %q", output, want)
					}
				})
			}
		})
	}
}

// TestCIWorkflowSuspectScanSkipsBlobFetchForMarkerlessPatches actually runs
// the embedded per-file suspect scan against a patch containing no
// marker-shaped text at all, proving the blob fetch (a `gh api` call) is
// skipped entirely rather than paid for on every scanned file -- a PR with
// many changed source files but no suppressions could otherwise force up to
// 3,000 sequential authenticated requests in this required check.
func TestCIWorkflowSuspectScanSkipsBlobFetchForMarkerlessPatches(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)

	patch := "@@ -1 +1 @@\n-value = safe()\n+value = still_safe()\n"
	fileJSON, err := json.Marshal(map[string]string{"filename": "calc.py", "sha": "deadbeef", "patch": patch})
	if err != nil {
		t.Fatalf("marshal file_json fixture: %v", err)
	}

	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	ghCallsPath := filepath.Join(dir, "gh-calls")
	// Records each invocation instead of just succeeding, so the test can
	// assert on whether it was called at all.
	fakeGH := "#!/usr/bin/env bash\necho called >> " + shellQuote(ghCallsPath) + "\nexit 1\n"
	writeFileMode(t, filepath.Join(binDir, "gh"), fakeGH, 0o755)

	script := "set -euo pipefail\n" + varsBlock + "\nfile_json=" + shellQuote(string(fileJSON)) + "\n" + loopBody

	output, err := runShellCommand(dir, script, map[string]string{
		"PATH":              binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GITHUB_REPOSITORY": "octo/lopper",
	})
	if err != nil {
		t.Fatalf("expected the suspect scan to run without needing gh at all, output:\n%s", output)
	}
	if _, statErr := os.Stat(ghCallsPath); statErr == nil {
		t.Fatalf("expected no gh invocation for a patch with no marker-shaped text, output:\n%q", output)
	}
}

// sourceFileTestLine extracts the "source_file_test=" line from the gate's
// run text, so callers can prefix a real patch-completeness check script
// with the same source-file predicate the workflow itself uses.
func sourceFileTestLine(t *testing.T, run string) string {
	t.Helper()

	const varsStart = `source_file_test=`
	varsStartIdx := strings.Index(run, varsStart)
	if varsStartIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the source-file test")
	}
	varsLineEnd := strings.Index(run[varsStartIdx:], "\n")
	if varsLineEnd == -1 {
		t.Fatalf("suppression tracking gate source-file test is unterminated")
	}
	return run[varsStartIdx : varsStartIdx+varsLineEnd]
}

func TestCIWorkflowVerifiesCompleteMarkerFreeHeadForMissingPatch(t *testing.T) {
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	const clean = "package main\nconst answer = 42\n"
	const marker = "package main\nconst answer = 42 //nolint\n"
	// The prefix update is ordinary JavaScript. Its following template
	// literal contains text that resembles diff metadata and a comment.
	const rawLines = "let count = 0;\n++ count; const message = `example\r\n\n@@ details\n// @" + "ts" + "-ignore is plain text\n`;\nvoid message;"
	const shellRecords = "message='example\r\n\n++ content\n@@ details\n'; printf '%s\\n' \"$message\""
	const requireLexical = "Missing patch requires a protected classifier with lexical support for this file."
	for _, tc := range []patchlessGateCase{
		{name: "complete marker-free source", status: "modified", source: clean},
		{name: "default base marker-free with unavailable classifier", status: "modified", source: clean, protectedClassifier: true, classifierUnavailable: true},
		{name: "stacked marker-like source is held", status: "modified", filename: "main.js", source: rawLines, diagnostic: requireLexical},
		{name: "older protected classifier holds marker-like source", status: "modified", filename: "main.js", source: rawLines, protectedClassifier: true, legacyClassifier: true, diagnostic: requireLexical},
		{name: "protected scan preserves template state", status: "modified", filename: "main.js", source: rawLines, protectedClassifier: true},
		{name: "protected scan requires classifier", status: "modified", filename: "main.js", source: rawLines, protectedClassifier: true, classifierUnavailable: true, diagnostic: "could not establish complete marker evidence"},
		{name: "shell source records arrive once in order", status: "modified", filename: "build.sh", source: shellRecords, traceSource: true},
		{name: "removed file exempt", status: "removed"},
		{name: "pure rename exempt", status: "renamed"},
		{name: "complete file contains a marker", status: "modified", source: marker, protectedClassifier: true, diagnostic: "Missing patch contains a suppression marker."},
		{name: "wrong blob bytes of equal size", status: "modified", source: clean, alterContent: true, diagnostic: "complete exact-head file content could not be verified"},
		{name: "changed head before scanning", status: "modified", source: clean, headChangesOnRead: "1", diagnostic: "exact pull request snapshot could not be verified"},
		{name: "changed head before reporting success", status: "modified", source: clean, headChangesOnRead: "4", diagnostic: "changed during missing patch verification"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runPatchlessGateFixture(t, gate, tc)
		})
	}
}

func TestCIWorkflowPatchlessScanMatchesBoundedLexicalCases(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	for _, fixture := range inlineSuppressionLexicalFixtures() {
		t.Run(fixture.file, func(t *testing.T) {
			runPatchlessGateFixture(t, gate, patchlessGateCase{
				status: "modified", filename: fixture.file, source: fixture.content,
				protectedClassifier: true, diagnostic: "Missing patch contains a suppression marker.",
			})
		})
	}
}

func TestCIWorkflowPatchlessScanChecksUnclassifiedSuffix(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	const typeMarker = "// @" + "ts" + "-ignore"
	const rubyMarker = "# " + "no" + "qa"
	for _, fixture := range []struct {
		file, prefix, suffix, marker string
	}{
		{"card.tsx", "const sample = `" + typeMarker + "`;\r\n", "const view = <Card title=\"%s\" />;\r\n", typeMarker},
		{"notice.rb", "sample = %q{" + rubyMarker + "}\n", "message = <<~TEXT\n  '%s'\nTEXT\n", rubyMarker},
	} {
		t.Run(fixture.file, func(t *testing.T) {
			for _, after := range []struct {
				name, content, diagnostic string
			}{
				{"clean suffix", "ordinary text", ""},
				{"marker-like suffix", fixture.marker, "Missing patch contains marker-like text beyond the protected lexical scan."},
			} {
				t.Run(after.name, func(t *testing.T) {
					source := fixture.prefix + fmt.Sprintf(fixture.suffix, after.content)
					lines := strings.Split(strings.TrimSuffix(source, "\n"), "\n")
					patch := fmt.Sprintf("@@ -0,0 +1,%d @@\n+%s", len(lines), strings.Join(lines, "\n+"))
					output, err := runSuspectScan(t, varsBlock, loopBody, fixture.file, patch, source)
					if err != nil || output != "" {
						t.Fatalf("expected no suspect line with a present patch, got %v: %q", err, output)
					}
					runPatchlessGateFixture(t, gate, patchlessGateCase{
						status: "modified", filename: fixture.file, source: source,
						protectedClassifier: true, diagnostic: after.diagnostic,
					})
				})
			}
		})
	}
}

type patchlessGateCase struct {
	name, status, filename, source, diagnostic                   string
	headChangesOnRead, patch                                     string
	alterContent, traceSource                                    bool
	protectedClassifier, classifierUnavailable, legacyClassifier bool
}

func TestCIWorkflowPreservesEscapedPullFilesPatchBytes(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	// The example marker is in a string. Its presence still selects the
	// independent scanner and requires the patch line to match the exact blob.
	source := `const sample = "//` + "no" + `sonar \u0001";` + "\n"
	patch := "@@ -0,0 +1 @@\n+" + source
	fixture := patchlessGateCase{
		status: "modified", filename: "sample.js", source: source, patch: patch, protectedClassifier: true,
	}
	t.Run("escaped Unicode matches the blob", func(t *testing.T) {
		runPatchlessGateFixture(t, gate, fixture)
	})
	t.Run("a rewritten control character is rejected", func(t *testing.T) {
		damaged := fixture
		damaged.patch = strings.ReplaceAll(patch, "u0001", "\x01")
		damaged.diagnostic = "Pull-files patch differs from the verified blob."
		runPatchlessGateFixture(t, gate, damaged)
	})
}

func configurePatchlessFixtureClassifier(t *testing.T, env map[string]string, dir string, tc patchlessGateCase) {
	t.Helper()
	if !tc.protectedClassifier {
		return
	}
	env["PR_BASE_REF"] = "main"
	responsePath := filepath.Join(dir, "classifier.json")
	env["DETECTOR_RESPONSE"] = responsePath
	if tc.classifierUnavailable {
		return
	}
	detector := readFile(t, "inline_suppression_tracker.js")
	if tc.legacyClassifier {
		detector = "module.exports.testables = {usesLexicalCommentScan() { return true; }, scanFullFileMarkers() { return []; }};"
	}
	writeFile(t, responsePath, baseClassifierContents(t, detector))
}

func runPatchlessGateFixture(t *testing.T, gate workflowStepConfig, tc patchlessGateCase) {
	t.Helper()
	dir := t.TempDir()
	filename := tc.filename
	if filename == "" {
		filename = "main.go"
	}
	source := tc.source
	tracePath := filepath.Join(dir, "scanned-lines")
	if tc.traceSource {
		gate = tracePatchlessSourceRecords(t, gate)
	}
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	hash := exec.Command("git", "hash-object", "--stdin", "--no-filters")
	hash.Dir = dir
	hash.Stdin = strings.NewReader(source)
	identity, err := hash.Output()
	if err != nil {
		t.Fatalf("hash fixture: %v", err)
	}
	sha := strings.TrimSpace(string(identity))
	additions, deletions := 0, 0
	switch tc.status {
	case "modified":
		additions = 1
	case "removed":
		deletions = 5000
	}
	file := map[string]any{
		"filename": filename, "sha": sha, "status": tc.status, "additions": additions, "deletions": deletions,
	}
	if tc.patch != "" {
		file["patch"] = tc.patch
	}
	files, err := json.Marshal([]map[string]any{file})
	if err != nil {
		t.Fatal(err)
	}
	if tc.alterContent {
		source = strings.Replace(source, "42", "41", 1)
	}
	contents, err := json.Marshal(map[string]any{
		"type": "file", "path": filename, "sha": sha, "size": len(source),
		"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(source)) + "\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, filepath.Join(bin, "curl"), `#!/usr/bin/env bash
set -eu
IFS= read -r auth
test "$auth" = "Authorization: Bearer fixture"
test "${!#}" = 'https://api.github.com/repos/octo/lopper/pulls/1/files?per_page=100&page=1'
printf '%s\n' "$FILES"
`, 0o755)
	writeFileMode(t, filepath.Join(bin, "gh"), `#!/usr/bin/env bash
set -eu
case "$*" in
  "api repos/octo/lopper/pulls/1 --jq .changed_files") printf '1\n';;
  "api repos/octo/lopper/pulls/1 --jq [.base.sha, .head.sha, .changed_files] | @tsv")
    reads=0
    if [ -f "$SNAPSHOT_READS" ]; then read -r reads < "$SNAPSHOT_READS"; fi
    reads=$(( reads + 1 ))
    printf '%s\n' "$reads" > "$SNAPSHOT_READS"
    reported_head="$PR_HEAD_SHA"
    if [ "$reads" = "$HEAD_CHANGES_ON_READ" ]; then reported_head="$CHANGED_HEAD"; fi
    printf '%s\t%s\t1\n' "$PR_BASE_SHA" "$reported_head";;
  "api repos/octo/lopper/pulls/1 --jq [.state, .base.ref, .base.sha, .head.sha, .changed_files] | @tsv")
    printf 'open\tmain\t%s\t%s\t1\n' "$PR_BASE_SHA" "$PR_HEAD_SHA";;
  "api repos/octo/lopper --jq [.full_name, .default_branch] | @tsv") printf 'octo/lopper\tmain\n';;
  "api repos/octo/lopper/git/ref/heads/main --jq [.ref, .object.type, .object.sha] | @tsv")
    printf 'refs/heads/main\tcommit\t%s\n' "$PR_BASE_SHA";;
  "api repos/octo/lopper/contents/scripts/inline_suppression_tracker.js?ref=$PR_BASE_SHA")
    cat "$DETECTOR_RESPONSE";;
  "api --method GET repos/octo/lopper/contents/$FILENAME -f ref=$PR_HEAD_SHA")
    printf '%s\n' "$CONTENTS";;
  "api repos/octo/lopper/git/blobs/$BLOB_ID --jq .content")
    printf '%s\n' "$BLOB_CONTENT_B64";;
  *) exit 1;;
esac
`, 0o755)
	env := map[string]string{
		"PATH": bin + string(os.PathListSeparator) + os.Getenv("PATH"), "TMPDIR": dir,
		"GITHUB_REPOSITORY": "octo/lopper", "PR_NUMBER": "1", "PR_BASE_SHA": base, "PR_HEAD_SHA": head,
		"GH_TOKEN": "fixture", "BLOB_ID": sha, "BLOB_CONTENT_B64": base64.StdEncoding.EncodeToString([]byte(source)),
		"PR_BASE_REF": "topic", "REPOSITORY_DEFAULT_BRANCH": "main",
		"FILES": string(files), "CONTENTS": string(contents),
		"FILENAME": filename, "SCANNED_LINES": tracePath, "HEAD_CHANGES_ON_READ": tc.headChangesOnRead,
		"SNAPSHOT_READS": filepath.Join(dir, "snapshot-reads"), "CHANGED_HEAD": strings.Repeat("c", 40),
		"SUPPRESSIONS_FILE":   filepath.Join(dir, "absent.json"),
		"LOPPER_FALLBACK_AWK": gate.Env["LOPPER_FALLBACK_AWK"],
	}
	configurePatchlessFixtureClassifier(t, env, dir, tc)
	output, err := runShellCommand(dir, "set -euo pipefail\n"+gate.Run, env)
	if tc.diagnostic != "" {
		if err == nil || !strings.Contains(output, tc.diagnostic) {
			t.Fatalf("expected rejection with %q, got %v:\n%s", tc.diagnostic, err, output)
		}
	} else if err != nil || !strings.Contains(output, "No inline suppressions were recorded") {
		t.Fatalf("expected complete marker-free evidence to pass, got %v:\n%s", err, output)
	}
	if tc.traceSource {
		scanned, err := os.ReadFile(tracePath)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := string(scanned), tc.source+"\n"; got != want {
			t.Fatalf("scanner records = %q, want each original record in order: %q", got, want)
		}
	}
}

func tracePatchlessSourceRecords(t *testing.T, gate workflowStepConfig) workflowStepConfig {
	t.Helper()
	const programKey = "LOPPER_FALLBACK_AWK"
	program := gate.Env[programKey]
	source := gate.Run
	if program != "" {
		source = program
	}
	const scanStart = `function scan_source_line(content,    go_match, shell_masked, shell_match, masked) {`
	if strings.Count(source, scanStart) != 1 {
		t.Fatal("cannot locate the production source-line scanner")
	}
	source = strings.Replace(source, scanStart, scanStart+"\n  "+`print content > ENVIRON["SCANNED_LINES"]`, 1)
	if program == "" {
		gate.Run = source
		return gate
	}
	gate.Env = maps.Clone(gate.Env)
	gate.Env[programKey] = source
	return gate
}

// TestCIWorkflowRejectsANonNullButTruncatedPatch actually runs the real
// truncated-patch gate against a synthetic pull-files response where a
// file's patch is present but its parsed hunks account for fewer
// additions/deletions than the file's own reported totals -- the exact
// scenario the Codex finding described: GitHub can truncate a patch
// without setting it to null, and a suppression beyond the truncated
// portion would otherwise escape the independent scan entirely while the
// trusted tracker's own patchLineStats/assertCompletePatch already refuses
// to trust the same input.
func TestCIWorkflowRejectsANonNullButTruncatedPatch(t *testing.T) {
	t.Parallel()

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	varsLine := sourceFileTestLine(t, gate.Run)

	const checkStart = "truncated_patch_count=0"
	const checkEnd = `if [ "${truncated_patch_count}" -gt 0 ]; then` + "\n  exit 1\nfi\n"
	checkStartIdx := strings.Index(gate.Run, checkStart)
	if checkStartIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the truncated-patch check")
	}
	checkEndRelIdx := strings.Index(gate.Run[checkStartIdx:], checkEnd)
	if checkEndRelIdx == -1 {
		t.Fatalf("suppression tracking gate is missing the truncated-patch check end marker")
	}
	checkBlock := gate.Run[checkStartIdx : checkStartIdx+checkEndRelIdx+len(checkEnd)]

	dir := t.TempDir()

	// The file reports 5 additions, but the patch itself shows only 1 --
	// GitHub truncated it without setting patch to null.
	truncatedJSON, err := json.Marshal([]map[string]any{
		{
			"filename":  "big.go",
			"status":    "modified",
			"additions": 5,
			"deletions": 0,
			"patch":     "@@ -1,1 +1,1 @@\n-old line\n+new line",
		},
	})
	if err != nil {
		t.Fatalf("marshal truncated-patch fixture: %v", err)
	}
	script := "set -euo pipefail\n" + varsLine + "\npr_files_json=" + shellQuote(string(truncatedJSON)) + "\n" + checkBlock
	output, err := runShellCommand(dir, script, nil)
	if err == nil {
		t.Fatalf("expected a non-null but truncated patch to fail closed, output:\n%s", output)
	}
	if !strings.Contains(output, "truncated patch") {
		t.Fatalf("expected a truncated-patch rejection message, got:\n%s", output)
	}

	// The complete, matching patch for the same file must still pass.
	completeJSON, err := json.Marshal([]map[string]any{
		{
			"filename":  "big.go",
			"status":    "modified",
			"additions": 1,
			"deletions": 1,
			"patch":     "@@ -1,1 +1,1 @@\n-old line\n+new line",
		},
	})
	if err != nil {
		t.Fatalf("marshal complete-patch fixture: %v", err)
	}
	script = "set -euo pipefail\n" + varsLine + "\npr_files_json=" + shellQuote(string(completeJSON)) + "\n" + checkBlock
	if output, err := runShellCommand(dir, script, nil); err != nil {
		t.Fatalf("expected a complete, matching patch to pass, output:\n%s", output)
	}
}
