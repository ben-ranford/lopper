package scripts

import (
	"fmt"
	"strings"
	"testing"
)

func TestCIWorkflowSuspectScanDistinguishesShellRegexOperands(t *testing.T) {
	t.Parallel()
	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	vars, body := extractSuspectScanVarsAndLoop(t, gate)
	mark := "#" + "no" + "lint"
	metadata := " rationale=classify fixture; owner=@test-fixture; remove-when=fixture ends"
	tests := []struct {
		name, file, prefix, line, suffix string
		want                             bool
	}{
		{"grouped operand", "build.bash", "", `[[ "sun` + mark + `" =~ ((sun)|moon)` + mark + ` ]]`, "", false},
		{"literal across a hidden hunk boundary", "build.bash", "[[ \"sun#example\" =~ (sun)\\\n", mark + " ]]", "", false},
		{"continued group with comment after close", "build.bash", "[[ \"sun\n#example\" =~ (sun\n", mark + ") ]];" + mark + metadata, "", true},
		{"split operator and opener", "build.bash", "[\\\n[ 'sun#example' =\\\n", "~ (sun)" + mark + " ]]", "", false},
		{"logic and partial quoting", "build.bash", "", "[[ \"sun" + mark + "\" =~ (\"sun\")" + mark + " && ( moon != sun ) ]];" + mark + metadata, "", true},
		{"classes and bracket members", "build.bash", "", "[[ \")" + mark + "\" =~ []()[:alpha:]]+" + mark + " ]]", "", false},
		{"parameter and arithmetic expansion", "build.bash", "value=sun\n", "[[ \"sun2" + mark + "\" =~ (${value}$((1+1)))" + mark + " ]]", "", false},
		{"malformed class before terminal boundary", "build.bash", "", `[[ sun =~ ([) ]]; : ` + mark + metadata, "", true},
		{"comment in next command after malformed class", "build.bash", "[[ sun =~ ([) ]]\n", ": " + mark + metadata, "", true},
		{"genuine same line comment", "build.bash", "", `[[ "sun` + mark + `" =~ (sun)` + mark + ` ]];` + mark + metadata, "", true},
		{"real comment in command substitution", "build.bash", `[[ sun =~ ($(printf sun` + "\n", `: ` + mark + metadata, ")) ]]\n", true},
		{"string equality", "build.bash", "", "[[ ( sun == sun )" + mark + metadata, "]]\n", true},
		{"numeric comparison", "build.bash", "", "[[ ( 1 -eq 1 )" + mark + metadata, "]]\n", true},
		{"unary file comparison", "build.bash", "", "[[ ( -e . )" + mark + metadata, "]]\n", true},
		{"escaped opener and argument words", "build.bash", "", "printf '%s' \\[\\[ sun '=~' ']]'; (printf '%s' sun)" + mark + metadata, "", true},
		{"ksh class containing a hash", "build.ksh", "", "[[ '#' =~ [ " + mark + "] ]]", "", false},
		{"zsh comment before operand", "build.zsh", "", "[[ sun =~ " + mark + metadata, "(sun) ]]\n", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			line := strings.Count(tc.prefix, "\n") + 1
			patch := fmt.Sprintf("@@ -%d +%d @@\n-old\n+%s\n", line, line, tc.line)
			output, err := runSuspectScan(t, vars, body, tc.file, patch, tc.prefix+tc.line+"\n"+tc.suffix)
			want := ""
			if tc.want {
				want = fmt.Sprintf("%s\x01%d\x01%s\n", tc.file, line, tc.line)
			}
			if err != nil || output != want {
				t.Fatalf("hosted suspect scan = %q (%v), want %q", output, err, want)
			}
		})
	}
}
