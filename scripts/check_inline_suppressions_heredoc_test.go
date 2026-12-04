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

const fallThroughHeredocCase = "cat <<END\n$(\ncase a in\na) : ;&\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\nEND\n"
const testNextHeredocCase = "cat <<END\n$(\ncase b in\nb) : ;;&\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\nEND\n"
const extendedPatternHeredocCase = "shopt -s extglob\ncat <<END\n$(\ncase b in\n@(a|c)) :;;\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\nEND\n"
const timedHeredocCase = "cat <<END\n$(\ntime case b in\na) :;;\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\nEND\n"
const portableTimedHeredocCase = "cat <<END\n$(\ntime " + "\\" + "\n -p case b in\na) :;;\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\nEND\n"
const inputProcessHeredocCase = "cat <<END\n$(\ncat <(\ncase b in\na) :;;\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\n)\nEND\n"
const outputProcessHeredocArm = "b) cat; "
const outputProcessHeredocCase = "cat <<END\n$(\nprintf hello > >(\ncase b in\na) :;;\n" +
	outputProcessHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac\n)\nwait\n)\nEND\n"

const functionHeredocCase = "cat <<END\n$(\nchoose() { case b in\na) :;;\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac; }\nchoose\n)\nEND\n"

const splitHereOperatorComment = "printf ready; " + nestedCaseHeredocMarker
const splitHereOperatorSource = "cat <" + "\\" + "\n<OUT\ncat <<':'\nOUT\n" +
	splitHereOperatorComment + "\n:\n"

func TestInlineSuppressionCheckRetainsCommentAfterSplitHereOperator(t *testing.T) {
	t.Parallel()
	const tracked = splitHereOperatorComment + " rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	before := strings.Replace(splitHereOperatorSource, splitHereOperatorComment, "printf before;", 1)
	after := strings.Replace(splitHereOperatorSource, splitHereOperatorComment, tracked, 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, tracked)
}

const keywordFunctionHeredocCase = "cat <<END\n$(\nfunction render { case b in\na) :;;\n" +
	nestedCaseHeredocArm + nestedCaseHeredocMarker + "\n;;\nesac; }; render\n)\nEND\n"

const legacyShiftComment = "printf ready; " + nestedCaseHeredocMarker
const legacyShiftSource = ": $[3 << true ]\n" + legacyShiftComment + "\ntrue\n"

func TestInlineSuppressionCheckRetainsCommentAfterLegacyShift(t *testing.T) {
	t.Parallel()
	const tracked = legacyShiftComment + " rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	before := strings.Replace(legacyShiftSource, legacyShiftComment, "printf waiting;", 1)
	after := strings.Replace(legacyShiftSource, legacyShiftComment, tracked, 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, tracked)
}

func TestInlineSuppressionCheckRetainsCaseHeredocComments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source, arm string }{
		{"fall through", fallThroughHeredocCase, nestedCaseHeredocArm},
		{"test the next pattern", testNextHeredocCase, nestedCaseHeredocArm},
		{"extended pattern", extendedPatternHeredocCase, nestedCaseHeredocArm},
		{"timed case", timedHeredocCase, nestedCaseHeredocArm},
		{"timed case with continued option", portableTimedHeredocCase, nestedCaseHeredocArm},
		{"input process case", inputProcessHeredocCase, nestedCaseHeredocArm},
		{"output process case", outputProcessHeredocCase, outputProcessHeredocArm},
		{"function case", functionHeredocCase, nestedCaseHeredocArm},
		{"keyword function case", keywordFunctionHeredocCase, nestedCaseHeredocArm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			marker := tc.arm + nestedCaseHeredocMarker
			tracked := marker + " rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
			before := strings.Replace(tc.source, marker, tc.arm, 1)
			after := strings.Replace(tc.source, marker, tracked, 1)
			assertSuppressionDetectedWithContext(t, "build.sh", before, after, tracked)
		})
	}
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

const joinedHeredocComment = "cat <<END\n$(\nprintf hello; # explanation " + "\\" + "\n" +
	nestedCaseHeredocMarker + "\n)\nEND\n"
const unsupportedHeredocDelimiter = "cat <<$'OUT'\ncat <<':'\nOUT\nprintf hello; " +
	nestedCaseHeredocMarker + "\n:\n"

func TestInlineSuppressionCheckPreservesJoinedHeredocComment(t *testing.T) {
	t.Parallel()

	const comment = nestedCaseHeredocMarker + " rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	before := strings.Replace(joinedHeredocComment, nestedCaseHeredocMarker, "old explanation", 1)
	after := strings.Replace(joinedHeredocComment, nestedCaseHeredocMarker, comment, 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, comment)
}

func TestInlineSuppressionCheckFallsBackForUnsupportedHeredocDelimiter(t *testing.T) {
	t.Parallel()

	const comment = "printf hello; " + nestedCaseHeredocMarker + " rationale=temporary shell parser mismatch; owner=@security; remove-when=parser fixed"
	before := strings.Replace(unsupportedHeredocDelimiter, "printf hello; "+nestedCaseHeredocMarker, "printf previous", 1)
	after := strings.Replace(unsupportedHeredocDelimiter, "printf hello; "+nestedCaseHeredocMarker, comment, 1)
	assertSuppressionDetectedWithContext(t, "build.sh", before, after, comment)
}

func TestInlineSuppressionCheckProjectsExecutableHeredocSpans(t *testing.T) {
	t.Parallel()

	const fixture = "cat <<PAYLOAD\nleft ' $(printf first) ' right\nouter \" $(prin\\\n" +
		"tf second) \" end\n$(\nprintf third\n) outer '\nPAYLOAD\n"
	path := filepath.Join(t.TempDir(), "source.sh")
	writeFile(t, path, fixture)
	output, err := hookCommand(filepath.Dir(path), "bash", path)
	if err != nil || output != "left ' first ' right\nouter \" second \" end\nthird outer '\n" {
		t.Fatalf("Bash here-document output = %q (%v)", output, err)
	}

	const checkProjection = `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const tracker = require('./inline_suppression_tracker.js').testables;
const lines = tracker.splitPhysicalLines(fs.readFileSync(process.argv[1], 'utf8'));
const layout = tracker.scanShellHereDocuments(lines);
assert.equal(layout.incomplete, false);
const executable = layout.executable ?? new Map(
  [...layout.payload].filter(([, kind]) => kind === 'executable').map(([line]) => [line, lines[line]])
);
assert.deepEqual(executable, new Map([
  [1, ' '.repeat(7) + '$(printf first)' + ' '.repeat(8)],
  [2, ' '.repeat(8) + '$(prin' + '\\'],
  [3, 'tf second)' + ' '.repeat(6)],
  [4, '$('],
  [5, 'printf third'],
  [6, ')' + ' '.repeat(8)],
]), 'inert here-document fragments must stay out of the executable projection');
`
	output, err = hookCommand(repoPath(t, "scripts"), "node", "-e", checkProjection, path)
	if err != nil {
		t.Fatalf("here-document projection failed: %v\n%s", err, output)
	}
}
