package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestShellFramePendingWords(t *testing.T) {
	for _, scannerFile := range []string{"scripts/check-inline-suppressions.sh", ".github/workflows/ci.yml"} {
		t.Run(scannerFile, func(t *testing.T) {
			const awkDriver = `
BEGIN { file = fname = "fixture.zsh" }
{
	print shell_mask_expansion_closers($0, state)
	state = final_shell_state
	split(state, snapshot, SUBSEP)
	words = snapshot[5]
	# The array scanner also tracks the root assignment word.
	if (substr(snapshot[2], 1, 1) == "r" && length(snapshot[2]) > 1) {
		if (!sub(/^payload=\//, "", words)) exit 2
	}
	print words
}
`
			scanner := shellWordFrameAWK(t, scannerFile)
			program := filepath.Join(t.TempDir(), "frames.awk")
			if err := os.WriteFile(program, []byte(scanner+awkDriver), 0o600); err != nil {
				t.Fatal(err)
			}
			src := []string{
				"payload=$(printf '%s' prefix<(ca\\",
				"se x in",
				"x) printf '%s' child ;;",
				"esac))",
				"payload=$(printf '%s' left%2F/part<(printf '%s' child\\",
				")tail\\",
				")",
			}
			want := []string{
				src[0], "prefix/ca",
				src[1], "prefix/",
				src[2], "prefix/",
				"esacxx", "",
				src[4], "left%252F%2Fpart/child",
				"xtail\\", "left%252F%2Fparttail",
				"x", "",
			}
			awk := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", `exec awk -f "$1"`, "sh", program)
			awk.Env = append(os.Environ(), "LC_ALL=C")
			awk.Stdin = strings.NewReader(strings.Join(src, "\n") + "\n")
			output, err := awk.CombinedOutput()
			if err != nil {
				t.Fatalf("scan ordinary shell source: %v\n%s", err, output)
			}
			if got, expected := string(output), strings.Join(want, "\n")+"\n"; got != expected {
				t.Fatalf("scanner masks or pending word snapshots differ\ngot:  %q\nwant: %q", got, expected)
			}
		})
	}
}

func shellWordFrameAWK(t *testing.T, scannerFile string) string {
	t.Helper()
	source := readConfig(t, scannerFile)
	start := strings.Index(source, "function shell_word_boundary(")
	if start < 0 {
		t.Fatal("missing shell scanner")
	}
	scanner, _, ok := strings.Cut(source[start:], "function go_colon_match(")
	if !ok {
		t.Fatal("missing end of shell scanner")
	}
	return scanner
}
