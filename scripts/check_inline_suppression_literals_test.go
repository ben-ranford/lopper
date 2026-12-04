package scripts

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

type inlineSuppressionLexicalFixture struct {
	file    string
	content string
	lines   []int
}

func inlineSuppressionLexicalFixtures() []inlineSuppressionLexicalFixture {
	metadata := " rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	slash := "//" + "no" + "lint" + metadata
	hash := "# " + "no" + "qa" + metadata
	js := "// " + "eslint" + "-disable-line" + metadata
	ts := "// @" + "ts" + "-ignore" + metadata
	sonar := "NO" + "SONAR" + metadata + ";"
	clang := "NO" + "LINT"
	return []inlineSuppressionLexicalFixture{
		{"block.go", "package sample\n/* recorded example: " + slash + " */\nvar n = 0 /* regular comment */ " + slash + "\n", []int{3}},
		{"block-sonar.go", "package sample\n/* explanation owner=@example; // " + sonar + " */\n" +
			"/* opening prose\n * explanation rationale=example; " + sonar + "\n * ordinary NOSONARISH text\n */\n" +
			"const sample = \"/* string data // " + sonar + " */\"\n", []int{2, 4}},
		{"block-clang.cpp", "int fixture() { return 0; } /* explanation owner=@before; // " + clang + metadata + "; */\n" +
			"/* opening prose\n * explanation rationale=before; " + clang + "NEXTLINE(readability-identifier-length)" + metadata + ";\n" +
			" * ordinary " + clang + "ISH prose\n */\nconst auto raw = R\"(/* string data " + clang + metadata + " */)\";\n", []int{1, 3}},
		{"template.js", "const value = 1;\nconst text = `literal " + js + "\n${({value: (value " + ts + "\n)}).value}`;\n", []int{3}},
		{"template.ts", "const amount: number = 4;\nconst label = `outer ${`inner ${(\namount " + ts + "\n)}`}`;\n", []int{3}},
		{"binding.ts", "function await() { return 24; }\nObject.defineProperty(await, \"valueOf\", { value: await });\nconst perItem: number = +await / 3; " + ts + "\n", []int{3}},
		{"regex.js", "const text = /[//" + "no" + "lint:]/;\nconst re = /['\"]+/; " + js + "\nconst ratio = 1 / 2; " + js + "\n", []int{2, 3}},
		{"function-regex.js", "function fixture() {}\n/[/*]/.test('text'); " + js + "\nconst end = \"*/\";\n", []int{2}},
		{"raw.go", "package sample\nconst a = `data " + slash + "`\nconst b = `trailing\\` " + slash + "\n", []int{3}},
		{"percent.rb", "bits = 2\nshifted = 1 <<bits\nshifted = shifted<<bits\n@shifted = shifted << bits\nshifted = @shifted <<bits\n" +
			"text = %q{marker " + hash + " {nested}}\nother = %q[ordinary] " + hash + "\n", []int{7}},
		{"raw.cpp", "const auto s = R\"tag(quote \" " + slash + ")other\" still raw)tag\";\nconst auto t = R\"(data)\"; " + slash + "\n", []int{2}},
		{"raw.rs", "const S: &str = r##\"quote \" " + slash + " \"# still raw\"##;\nconst T: &str = r#\"ordinary\"#; " + slash + "\n", []int{2}},
		{"carry.js", "class Example {\n #value = 1;\n display() {\n this.#value; const text = `\n " + js + "\n`; " + js + "\n return text;\n }\n}\n", []int{6}},
		{"metadata.js", "const text = 'literal //" + "no" + "lint rationale=example text; owner=@sample; remove-when=example ends'; " + js + "\n", []int{1}},
	}
}

func TestInlineSuppressionCheckDistinguishesLanguageCommentsFromData(t *testing.T) {
	checkInlineSuppressionLexicalFixtures(t, inlineSuppressionLexicalFixtures())
}

func TestInlineSuppressionCheckPreservesRubyPatternRemainders(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"case.rb", "q = 3\ncase [4]\nin [n]\n  ratio = n %q; " + annotation + "\n" +
			"  text = %q{\n" + annotation + "\n  }\nend\nraise unless ratio == 1\n", []int{4}},
		{"rightward.rb", "[4] => [n]\nq = 3\nratio = n %q; " + annotation + "\n" +
			"text = %q{\n" + annotation + "\n}\nraise unless ratio == 1\n", []int{3}},
		{"command.rb", "def text_of(value = nil); value; end\nq = 3\ncase [4]\nin [n]\n  ratio = n %q; " + annotation + "\n" +
			"  text = text_of %q!ordinary opening words\n" + annotation + "\n  ordinary closing words\n  !; " + annotation + "\n" +
			"end\nraise unless ratio == 1\n", []int{5, 9}},
	})
}

func TestInlineSuppressionCheckResumesAfterRubyPatternLiterals(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	preamble := "def decoy(text = nil); text; end\n"
	remainder := "text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"quoted.rb", preamble + "case \"yes\"\nin \"yes\"\n  decoy\nend\n" + remainder, []int{8}},
		{"backtick.rb", preamble + "if false\n  case \"decoy\"; in `decoy`; end\nend\n" + remainder, []int{7}},
		{"percent-pattern.rb", preamble + "case \"yes\"\nin %q{yes}\n  decoy\nend\n" + remainder, []int{8}},
	})
}

func TestInlineSuppressionCheckKeepsRubyMethodBindingsLocal(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	preamble := "def decoy(text = nil); text; end\n"
	command := "text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"endless.rb", preamble + "def probe = ([4] in [decoy])\n" + command, []int{5}},
		{"alias.rb", preamble + "alias in decoy\n" + command, []int{5}},
	})
}

func TestInlineSuppressionCheckPreservesRubyReceiverContext(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\ndef probe; [4] in [decoy]; Object . class; end\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"receiver.rb", source, []int{5}},
	})
}

func TestInlineSuppressionCheckKeepsRubyLoopAndCommandContext(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	preamble := "def decoy(text = nil); text; end\n"
	command := "text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"loop.rb", preamble + "def probe; [4] in [decoy]; result = while false do; end; end\n" + command, []int{5}},
		{"command-string.rb", preamble + "if false; payload = `literal in decoy`; end\n" + command, []int{5}},
	})
}

func TestInlineSuppressionCheckPreservesRubyDivisionBoundary(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\n" +
		"def probe; [4] in [decoy]; value = 8 / 2; end; other = 4 / 2\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"division.rb", source, []int{5}},
	})
}

func TestInlineSuppressionCheckEndsRubyPatternBeforeRescue(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\n4 => n rescue decoy\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\nq = 3; ratio = n %q; " + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"rescue.rb", source, []int{5, 6}},
	})
}

func TestInlineSuppressionCheckKeepsRubyBranchBindingsLocal(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\n" +
		"def probe; if true then if true; end; end; [4] in [decoy]; end\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"branch.rb", source, []int{5}},
	})
}

func TestInlineSuppressionCheckPreservesRubyBacktickTokens(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"global.rb", "prefix = $`\n" + annotation + "\nother = $`\n", []int{2}},
		{"character.rb", "value = ?`\n" + annotation + "\nother = ?`\n", []int{2}},
	})
}

func TestInlineSuppressionCheckKeepsRubyBooleanBindingsLocal(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\n" +
		"def probe; true && if true; end; [4] in [decoy]; end\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"boolean.rb", source, []int{5}},
	})
}

func TestInlineSuppressionCheckPreservesRubyCharacterPatterns(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def d(text = nil); text; end\ncase \"d\"; in ?d; end\ntext = d %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"character-pattern.rb", source, []int{5}},
	})
}

func TestInlineSuppressionCheckKeepsRubySafeNavigationBindingsLocal(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\ndef probe = 4\n  &.+(([4] in [decoy]) && decoy)\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"safe-navigation.rb", source, []int{6}},
	})
}

func TestInlineSuppressionCheckKeepsRubyTernaryBindingsLocal(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\ndef probe; true ? if true; end : nil; [4] in [decoy]; end\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"ternary.rb", source, []int{5}},
	})
}

func TestInlineSuppressionCheckKeepsRubyCharacterBindingsLocal(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\ndef probe; [4] in [decoy]; char = ?{; end\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"ordinary-character.rb", source, []int{5}},
	})
}

func TestInlineSuppressionCheckPreservesRubyControlArgumentKeys(t *testing.T) {
	annotation := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	source := "def decoy(text = nil); text; end\ndef accept(value); value; end\naccept begin; 1; end => decoy\n" +
		"text = decoy %q!'\n!;\n" + annotation + "\n"
	checkInlineSuppressionLexicalFixtures(t, []inlineSuppressionLexicalFixture{
		{"control-key.rb", source, []int{6}},
	})
}

func checkInlineSuppressionLexicalFixtures(t *testing.T, fixtures []inlineSuppressionLexicalFixture) {
	t.Helper()
	repo := newInlineSuppressionRepo(t)
	for _, fixture := range fixtures {
		writeFile(t, filepath.Join(repo, fixture.file), fixture.content)
		testutil.RunGit(t, repo, "add", fixture.file)
	}
	outputPath := filepath.Join(repo, ".artifacts", "source-annotations.json")
	output, err := runSuppressionCheckWithEnv(repo, "SUPPRESSION_TRACKING_OUTPUT="+outputPath)
	if err != nil {
		t.Fatalf("local checker failed: %v\n%s", err, output)
	}
	lines := make(map[string][]int)
	for _, entry := range readSuppressionRecords(t, outputPath).Suppressions {
		lines[entry.File] = append(lines[entry.File], entry.Line)
		if entry.Rationale != "verify fixture classification" || entry.Owner != "@test-fixture" ||
			entry.RemoveWhen != "fixture ends" {
			t.Errorf("%s:%d annotation metadata came from the wrong source region", entry.File, entry.Line)
		}
	}
	for _, fixture := range fixtures {
		if !slices.Equal(lines[fixture.file], fixture.lines) {
			t.Errorf("%s annotation lines = %v, want %v", fixture.file, lines[fixture.file], fixture.lines)
		}
	}
}
