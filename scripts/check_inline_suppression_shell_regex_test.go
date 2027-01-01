package scripts

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestInlineSuppressionCheckDistinguishesShellRegexOperands(t *testing.T) {
	repo := newInlineSuppressionRepo(t)
	const filename = "build.bash"
	mark := "#" + "no" + "lint"
	metadata := " rationale=classify fixture; owner=@test-fixture; remove-when=fixture ends"
	literal := `[[ "sun` + mark + `" =~ ((sun)|moon)` + mark + ` ]]`
	lines := []string{
		literal,
		literal + ";" + mark + metadata,
		`[[ "sun` + mark + `" =~ (sun)\`,
		mark + ` ]]`,
		`[[ "sun` + mark + `" =\`,
		`~ (sun)` + mark + ` ]]`,
		`[[ "sun` + mark + `" =~ ("sun")` + mark + " " + mark + metadata,
		`]]`,
		"(printf '%s' sun)" + mark + metadata,
		`printf '%s' '[[ =~ ]]' ` + mark + metadata,
		`[[ sun =~ ([) ]]; : ` + mark + metadata,
		`: ` + mark + metadata,
	}
	writeFile(t, filepath.Join(repo, filename), strings.Join(lines, "\n")+"\n")
	testutil.RunGit(t, repo, "add", filename)
	outputPath := filepath.Join(repo, ".artifacts", "shell-annotations.json")
	output, err := runSuppressionCheckWithEnv(repo, "SUPPRESSION_TRACKING_OUTPUT="+outputPath)
	if err != nil {
		t.Fatalf("local checker failed: %v\n%s", err, output)
	}
	records := readSuppressionRecords(t, outputPath).Suppressions
	want := []int{2, 7, 9, 10, 11, 12}
	if len(records) != len(want) {
		t.Fatalf("got %d annotations, want %d: %s", len(records), len(want), output)
	}
	for index, line := range want {
		record := records[index]
		content := lines[line-1]
		fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(filename+"\n"+content)))
		source := fmt.Sprintf("%s:%d", filename, line)
		if record.File != filename || record.Line != line || record.Content != content || record.Source != source || record.Fingerprint != fingerprint {
			t.Errorf("annotation at line %d has incorrect source evidence: %#v", line, record)
		}
		if record.Rationale != "classify fixture" || record.Owner != "@test-fixture" || record.RemoveWhen != "fixture ends" {
			t.Errorf("annotation at line %d has incorrect metadata: %#v", line, record)
		}
	}
}

func TestInlineSuppressionCheckCarriesShellRegexAcrossDiffHunks(t *testing.T) {
	repo := newInlineSuppressionRepo(t)
	const filename = "build.bash"
	path := filepath.Join(repo, filename)
	old := "[[ \"sun#example\" =~ (sun)\\\n#example ]]\n:\n:\n:\n:\n:\n"
	writeFile(t, path, old)
	testutil.RunGit(t, repo, "add", filename)
	testutil.RunGit(t, repo, "commit", "-m", "baseline shell file")
	marker := "#" + "no" + "lint"
	line := ": " + marker + " rationale=classify fixture; owner=@test-fixture; remove-when=fixture ends"
	writeFile(t, path, strings.Replace(old, "\n#example ]]", "\n"+marker+" ]]", 1)+line+"\n")
	testutil.RunGit(t, repo, "add", filename)
	outputPath := filepath.Join(repo, ".artifacts", "shell-annotations.json")
	output, err := runSuppressionCheckWithEnv(repo, "SUPPRESSION_TRACKING_OUTPUT="+outputPath)
	if err != nil {
		t.Fatalf("local checker failed: %v\n%s", err, output)
	}
	records := readSuppressionRecords(t, outputPath).Suppressions
	if len(records) != 1 || records[0].File != filename || records[0].Line != 8 || records[0].Content != line {
		t.Fatalf("expected only the regular comment after the regex, found %#v", records)
	}
}
