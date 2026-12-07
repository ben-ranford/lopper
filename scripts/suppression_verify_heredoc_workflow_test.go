package scripts

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCIWorkflowHereLayoutDefersArrayIndexShifts(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	const layoutProbe = `END {
		establish_here_layout()
		for (row in here_payload) payload_rows++
		print here_layout_valid + 0, payload_rows + 0
	}`
	for _, tc := range []struct{ name, source, want string }{
		{"index shift", "true=2\nvalues[1 << true ]=ready\nprintf ready\ntrue\n", "0 0\n"},
		{"multiline index shift", "true=2\nvalues[1\n << true ]+=ready\nprintf ready\ntrue\n", "0 0\n"},
		{"continued array name", "true=2\nvalues" + "\\" + "\n[1 << true ]=ready\nprintf ready\ntrue\n", "0 0\n"},
		{"document after glob", "values[4]=ready\ncat sample[0-9] <<END\ncaption\nEND\n", "1 2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := exec.Command("awk", "-v", "fname=build.sh", gate.Env["LOPPER_FALLBACK_AWK"]+"\n"+layoutProbe)
			command.Stdin = strings.NewReader(tc.source)
			output, err := command.CombinedOutput()
			if err != nil || string(output) != tc.want {
				t.Fatalf("here-document layout = %q (%v), want %q", output, err, tc.want)
			}
		})
	}
}

func TestCIWorkflowSuspectScanUsesCompleteHereDocument(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	vars, body := extractSuspectScanVarsAndLoop(t, gate)
	const marker = "#nolint"
	tests := []struct {
		name, patch, blob, want string
	}{
		{
			name:  "quoted data and independent later comment",
			patch: "@@ -2 +2 @@\n-old\n+updated;" + marker + "\n@@ -5 +5 @@\n-old\n+: " + marker + "\n",
			blob:  "cat <<'END'\nupdated;" + marker + "\nraw ' \"\nEND\n: " + marker + "\n",
			want:  "build.sh\x015\x01: " + marker + "\n",
		},
		{
			name:  "unquoted data and command substitution comment",
			patch: "@@ -2 +2 @@\n-old\n+updated;" + marker + "\n@@ -4 +4 @@\n-old\n+printf sub; " + marker + "\n",
			blob:  "cat <<END\nupdated;" + marker + "\n$(\nprintf sub; " + marker + "\n)\nEND\n",
			want:  "build.sh\x014\x01printf sub; " + marker + "\n",
		},
		{
			name: "nested outer case comment and quoted control",
			patch: "@@ -9 +9 @@\n-old command\n+" + nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n" +
				"@@ -22 +22 @@\n-old data\n+" + nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n",
			blob: "cat <<END\n" + nestedCaseHeredocBody + "END\ncat <<'TEXT'\n" + nestedCaseHeredocBody + "TEXT\n",
			want: "build.sh\x019\x01" + nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n",
		},
		{
			name:  "case fall-through retains the next arm",
			patch: "@@ -5 +5 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  fallThroughHeredocCase,
			want:  "build.sh\x015\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "case test-next retains the next arm",
			patch: "@@ -5 +5 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  testNextHeredocCase,
			want:  "build.sh\x015\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "extended pattern retains the later arm through the fallback",
			patch: "@@ -6 +6 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  extendedPatternHeredocCase,
			want:  "build.sh\x016\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "timed case retains the later arm through the fallback",
			patch: "@@ -5 +5 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  timedHeredocCase,
			want:  "build.sh\x015\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "continued timing option retains the physical row",
			patch: "@@ -6 +6 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  portableTimedHeredocCase,
			want:  "build.sh\x016\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "input process case retains the physical row",
			patch: "@@ -6 +6 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  inputProcessHeredocCase,
			want:  "build.sh\x016\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "output process case retains the physical row",
			patch: "@@ -6 +6 @@\n-old\n+" + outputProcessHeredocArm + marker + "\n",
			blob:  outputProcessHeredocCase,
			want:  "build.sh\x016\x01" + outputProcessHeredocArm + marker + "\n",
		},
		{
			name:  "function case retains the later arm",
			patch: "@@ -5 +5 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  functionHeredocCase,
			want:  "build.sh\x015\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "keyword function case retains the later arm",
			patch: "@@ -5 +5 @@\n-old\n+" + nestedCaseHeredocArm + marker + "\n",
			blob:  keywordFunctionHeredocCase,
			want:  "build.sh\x015\x01" + nestedCaseHeredocArm + marker + "\n",
		},
		{
			name:  "split here operator retains the following source row",
			patch: "@@ -5 +5 @@\n-old\n+" + splitHereOperatorComment + "\n",
			blob:  splitHereOperatorSource,
			want:  "build.sh\x015\x01" + splitHereOperatorComment + "\n",
		},
		{
			name:  "legacy arithmetic shift retains the next comment",
			patch: "@@ -2 +2 @@\n-old\n+" + legacyShiftComment + "\n",
			blob:  legacyShiftSource,
			want:  "build.sh\x012\x01" + legacyShiftComment + "\n",
		},
		{
			name: "outer redirect waits for the command substitution to close",
			patch: "@@ -2 +2 @@\n-old command\n+printf /dev/null; " + marker + "\n" +
				"@@ -4 +4 @@\n-old body\n+data; " + marker + "\n",
			blob: ownedHeredocSource,
			want: "build.sh\x012\x01printf /dev/null; " + marker + "\n",
		},
		{
			name: "inner redirect consumes its own body while outer redirect remains pending",
			patch: "@@ -2 +2 @@\n-old inner body\n+inner; " + marker + "\n" +
				"@@ -4 +4 @@\n-old command\n+printf /dev/null; " + marker + "\n" +
				"@@ -6 +6 @@\n-old outer body\n+outer; " + marker + "\n",
			blob: "cat <<OUTER \"$(cat <<'INNER' >/dev/null\ninner; " + marker +
				"\nINNER\nprintf /dev/null; " + marker + "\n)\"\nouter; " + marker + "\nOUTER\n",
			want: "build.sh\x014\x01printf /dev/null; " + marker + "\n",
		},
		{
			name:  "joined comment retains a marker on a later physical row",
			patch: "@@ -4 +4 @@\n-old comment\n+" + marker + "\n",
			blob:  joinedHeredocComment,
			want:  "build.sh\x014\x01" + marker + "\n",
		},
		{
			name:  "unsupported outer delimiter prevents trusting a fake inner opener",
			patch: "@@ -4 +4 @@\n-old command\n+printf hello; " + marker + "\n",
			blob:  unsupportedHeredocDelimiter,
			want:  "build.sh\x014\x01printf hello; " + marker + "\n",
		},
		{
			name:  "continued opener retains exact executable comment row",
			patch: "@@ -4 +4 @@\n-old\n+printf sub; " + marker + "\n",
			blob:  "cat <<END\n$\\\n(\nprintf sub; " + marker + "\n)\nEND\n",
			want:  "build.sh\x014\x01printf sub; " + marker + "\n",
		},
		{
			name:  "continued literal data remains exempt",
			patch: "@@ -3 +3 @@\n-old\n+world; " + marker + "\n",
			blob:  "cat <<END\nhello\\\nworld; " + marker + "\nEND\n",
		},
		{
			name:  "nested command maps a comment on the second fragment",
			patch: "@@ -6 +6 @@\n-old\n+right; " + marker + "\n@@ -9 +9 @@\n-old\n+lo; " + marker + "\n",
			blob:  "cat <<OUTER\n$\\\n(\ncat <<'INNER'\nleft\\\nright; " + marker + "\nINNER\nprintf hel\\\nlo; " + marker + "\n)\nOUTER\n",
			want:  "build.sh\x019\x01lo; " + marker + "\n",
		},
		{
			name:  "continued delimiter does not mask later source",
			patch: "@@ -2 +2 @@\n-old\n+updated; " + marker + "\n@@ -5 +5 @@\n-old\n+: " + marker + "\n",
			blob:  "cat <<END\nupdated; " + marker + "\nE\\\nND\n: " + marker + "\n",
			want:  "build.sh\x015\x01: " + marker + "\n",
		},
		{
			name:  "queued delimiters and tab stripping",
			patch: "@@ -2 +2 @@\n-old\n+first;" + marker + "\n@@ -4 +4 @@\n-old\n+\tlast;" + marker + "\n",
			blob:  "cat <<E'N'D <<-NEXT\nfirst;" + marker + "\nEND\n\tlast;" + marker + "\n\tNEXT\n",
		},
		{
			name:  "unterminated input preserves conservative behavior",
			patch: "@@ -2 +2 @@\n-old\n+:;" + marker + "\n",
			blob:  "cat <<''\n:;" + marker + "\n",
			want:  "build.sh\x012\x01:;" + marker + "\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, err := runSuspectScan(t, vars, body, "build.sh", tc.patch, tc.blob)
			if err != nil || output != tc.want {
				t.Fatalf("hosted suspect scan = %q (%v), want %q", output, err, tc.want)
			}
		})
	}
}

func TestCIWorkflowPatchlessScanUsesCompleteHereDocument(t *testing.T) {
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")

	const marker = "#no" + "lint"
	const literal = "cat <<'END'\ntext; " + marker + "\nEND\n"
	for _, tc := range []patchlessGateCase{
		{name: "quoted data", filename: "build.sh", status: "modified", source: literal},
		{name: "quoted nested cases", filename: "build.sh", status: "modified",
			source: "cat <<'END'\n" + nestedCaseHeredocBody + "END\n"},
		{name: "executable nested case arm", filename: "build.sh", status: "modified",
			source:     "cat <<END\n" + nestedCaseHeredocBody + "END\n",
			diagnostic: "could not establish complete marker evidence"},
		{name: "case fall-through", filename: "build.sh", status: "modified",
			source: fallThroughHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "case test-next", filename: "build.sh", status: "modified",
			source: testNextHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "extended case pattern", filename: "build.sh", status: "modified",
			source: extendedPatternHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "timed case", filename: "build.sh", status: "modified",
			source: timedHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "continued timing option", filename: "build.sh", status: "modified",
			source: portableTimedHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "input process case", filename: "build.sh", status: "modified",
			source: inputProcessHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "output process case", filename: "build.sh", status: "modified",
			source: outputProcessHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "function case", filename: "build.sh", status: "modified",
			source: functionHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "keyword function case", filename: "build.sh", status: "modified",
			source: keywordFunctionHeredocCase, diagnostic: "could not establish complete marker evidence"},
		{name: "split here operator", filename: "build.sh", status: "modified",
			source: splitHereOperatorSource, diagnostic: "could not establish complete marker evidence"},
		{name: "legacy arithmetic shift", filename: "build.sh", status: "modified",
			source: legacyShiftSource, diagnostic: "could not establish complete marker evidence"},
		{name: "argument comment with pending outer redirect", filename: "build.sh", status: "modified",
			source: ownedHeredocSource, diagnostic: "could not establish complete marker evidence"},
		{name: "only the outer body contains a marker", filename: "build.sh", status: "modified",
			source: outerHeredocSubstitution + outerHeredocBody + marker + "\nEND\n"},
		{name: "joined comment on a later physical row", filename: "build.sh", status: "modified",
			source: joinedHeredocComment, diagnostic: "could not establish complete marker evidence"},
		{name: "unsupported outer delimiter", filename: "build.sh", status: "modified",
			source: unsupportedHeredocDelimiter, diagnostic: "could not establish complete marker evidence"},
		{name: "later comment", filename: "build.sh", status: "modified", source: literal + ": " + marker + "\n",
			diagnostic: "could not establish complete marker evidence"},
		{name: "missing terminator", filename: "build.sh", status: "modified", source: "cat <<END\n:; " + marker + "\n",
			diagnostic: "could not establish complete marker evidence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runPatchlessGateFixture(t, gate, tc)
		})
	}
}

func TestCIWorkflowFallbackClassifierWriteFailureHolds(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	vars, body := extractSuspectScanVarsAndLoop(t, gate)
	vars += `fallback_detector_path="${detector_dir}/missing/fallback.awk"` + "\n"
	const marker = "#no" + "lint"
	const blob = ":; " + marker + "\n"
	const patch = "@@ -1 +1 @@\n-old\n+" + blob
	output, err := runSuspectScan(t, vars, body, "build.sh", patch, blob)
	if err == nil || !strings.Contains(output, "could not prepare the fallback classifier") {
		t.Fatalf("fallback classifier write failure should hold: %q (%v)", output, err)
	}
}
