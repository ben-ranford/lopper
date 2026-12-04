package scripts

import "testing"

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
		{name: "argument comment with pending outer redirect", filename: "build.sh", status: "modified",
			source: ownedHeredocSource, diagnostic: "could not establish complete marker evidence"},
		{name: "only the outer body contains a marker", filename: "build.sh", status: "modified",
			source: outerHeredocSubstitution + outerHeredocBody + marker + "\nEND\n"},
		{name: "later comment", filename: "build.sh", status: "modified", source: literal + ": " + marker + "\n",
			diagnostic: "could not establish complete marker evidence"},
		{name: "missing terminator", filename: "build.sh", status: "modified", source: "cat <<END\n:; " + marker + "\n",
			diagnostic: "could not establish complete marker evidence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runPatchlessGateFixture(t, gate.Run, tc)
		})
	}
}
