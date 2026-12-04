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

const nestedCaseHeredocArm = "b) printf hello; "
const nestedCaseHeredocMarker = "#no" + "lint"
const nestedCaseHeredocBody = "$(\ncase b in\na)\ncase b in\nb) :;;\nesac\n;;\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\n"

func TestInlineSuppressionCheckRetainsNestedCaseHeredocComment(t *testing.T) {
	t.Parallel()

	const literal = nestedCaseHeredocArm + nestedCaseHeredocMarker
	const comment = literal + " rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	const source = "cat <<END\n" + nestedCaseHeredocBody + "END\ncat <<'TEXT'\n" + nestedCaseHeredocBody + "TEXT\n"
	before := strings.ReplaceAll(source, literal, "b) printf before;")
	after := strings.Replace(source, literal, comment, 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, comment)
}

const outerHeredocSubstitution = "cat <<END \"$(\nprintf /dev/null; "
const outerHeredocBody = "\n)\"\ndata; "
const ownedHeredocSource = outerHeredocSubstitution + nestedCaseHeredocMarker +
	outerHeredocBody + nestedCaseHeredocMarker + "\nEND\n"

func TestInlineSuppressionCheckDoesNotConsumeOuterHeredocAtInnerNewline(t *testing.T) {
	t.Parallel()

	const sourceComment = "printf /dev/null; " + nestedCaseHeredocMarker
	const comment = sourceComment + " rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	const before = outerHeredocSubstitution + outerHeredocBody + "old data\nEND\n"
	after := strings.Replace(ownedHeredocSource, sourceComment, comment, 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, comment)
}
