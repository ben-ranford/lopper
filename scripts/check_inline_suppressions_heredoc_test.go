package scripts

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestInlineSuppressionCheckTreatsCompleteHeredocBodyAsData(t *testing.T) {
	t.Parallel()

	const fixture = "cat <<'DATA'\ntext;#nolint\nother ' \"\nDATA\nprintf '%s\\n' after\n"
	repoDir := newInlineSuppressionRepo(t)
	writeFile(t, filepath.Join(repoDir, "build.sh"), fixture)
	output, err := hookCommand(repoDir, "bash", "build.sh")
	if err != nil || output != "text;#nolint\nother ' \"\nafter\n" {
		t.Fatalf("Bash here-document output = %q (%v)", output, err)
	}
	testutil.RunGit(t, repoDir, "add", "build.sh")
	testutil.RunGit(t, repoDir, "commit", "-m", "add ordinary shell fixture")
	changed := strings.Replace(fixture, "text;#nolint", "updated;#nolint", 1)
	writeFile(t, filepath.Join(repoDir, "build.sh"), changed)
	testutil.RunGit(t, repoDir, "add", "build.sh")
	if result, err := runSuppressionCheckWithEnv(repoDir); err != nil {
		t.Fatalf("local checker classified unchanged-opener payload as a comment: %v\n%s", err, result)
	}
}

func TestInlineSuppressionCheckRetainsExecutableHeredocComments(t *testing.T) {
	t.Parallel()

	const before = "cat <<END\ntext;#nolint\n$(\nprintf sub\n)\nEND\nprintf '%s\\n' after\n"
	const marker = "printf sub;#nolint rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	after := strings.Replace(before, "printf sub\n", marker+"\n", 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, marker)
}

func TestInlineSuppressionCheckRetainsContinuedHeredocComments(t *testing.T) {
	t.Parallel()

	const before = "cat <<END\n$\\\n(\nprintf sub\n)\nEND\n"
	const marker = "printf sub;#nolint rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	after := strings.Replace(before, "printf sub\n", marker+"\n", 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, marker)
}
