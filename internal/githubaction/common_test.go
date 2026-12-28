package githubaction_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCommonActionFunctions(t *testing.T) {
	t.Parallel()
	helper := filepath.ToSlash(filepath.Join(repoRoot(t), "scripts", "github-action", "common.sh"))
	for _, tt := range []struct {
		name, function, input string
		stdout, stderr, file  string
		outputDisabled        bool
	}{
		{name: "empty trim", function: "trim", input: " \r\n\t"},
		{name: "internal whitespace", function: "trim", input: "\t a  b \n", stdout: "a  b"},
		{name: "lowercase", function: "lower", input: "WiNDows-42", stdout: "windows-42"},
		{name: "error stream", function: "error", input: "runner error", stderr: "::error::runner error\n"},
		{name: "empty value", function: "write_output", file: "report=\n"},
		{name: "single line", function: "write_output", input: "a b=c", file: "report=a b=c\n"},
		{name: "carriage return", function: "write_output", input: "a\rb", file: "report<<lopper_report_EOF\na\rb\nlopper_report_EOF\n"},
		{name: "delimiter collision", function: "write_output", input: "lopper_report_EOF_x\nx=y", file: "report<<lopper_report_EOF_x_x\nlopper_report_EOF_x\nx=y\nlopper_report_EOF_x_x\n"},
		{name: "unconfigured output", function: "write_output", input: "a\nb", outputDisabled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			output := filepath.Join(work, "action output")
			args := []string{"-euc", `source "$1"; shift; "$@"`, "test", helper, tt.function}
			if tt.function == "write_output" {
				args = append(args, "report")
			}
			cmd := exec.CommandContext(t.Context(), "bash", append(args, tt.input)...)
			cmd.Dir = work
			destination := output
			if tt.outputDisabled {
				destination = ""
			}
			cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+destination)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			if err != nil || string(stdout) != tt.stdout || stderr.String() != tt.stderr {
				t.Fatalf("stdout = %q, stderr = %q, err = %v", stdout, stderr.String(), err)
			}
			assertActionOutputFile(t, output, tt.file)
		})
	}
}

func assertActionOutputFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if want == "" && os.IsNotExist(err) {
		return
	}
	if want == "" || err != nil || string(got) != want {
		t.Fatalf("output file = %q, want %q, err = %v", got, want, err)
	}
}
