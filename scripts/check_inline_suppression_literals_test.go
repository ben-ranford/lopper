package scripts

import (
	"path/filepath"
	"slices"
	"strings"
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
		{"class-regex.js", "class Fixture {}\n/[/*]/.test('text'); " + js + "\nconst end = \"*/\";\n", []int{2}},
		{"operand-regex.js", "async function fixture() {\nawait /[/*]/.test('text'); " + js + "\nconst end = \"*/\";\n}\n", []int{2}},
		{"member-division.js", "const ratio = obj.return / 2; // note `\nconst keep = true; " + js + "\nconst text = `fixture`;\n", []int{2}},
		{"assertion-division.ts", "const value: number | undefined = 4; const ratio = value! / 2; // note `\nconst keep = true; " + js + "\nconst text = `fixture`;\n", []int{2}},
		{"hashbang.js", "#!/usr/bin/env node /*\nconst keep = true; " + js + "\nconst end = \"*/\";\n", []int{2}},
		{"html-like-comment.js", "<!-- /*\nconst keep = true; " + js + "\nconst end = \"*/\";\n", []int{2}},
		{"html-close-comment.js", "--> /*\nconst keep = true; " + js + "\nconst end = \"*/\";\n", []int{2}},
		{"html-close-indented.js", "const prior = 0;\n \t--> /*\nconst keep = true; " + js + "\nconst end = \"*/\";\n", []int{3}},
		{"html-close-block-prefix.js", "/* first */ /* second */ --> /*\nconst keep = true; " + js + "\nconst end = \"*/\";\n", []int{2}},
		{"html-close-multiline-prefix.js", "const prior = 0; /* first\n */ --> /*\nconst keep = true; " + js + "\nconst end = \"*/\";\n", []int{3}},
		{"postfix-greater-than.js", "let x = 1; const positive = x-->0;\nconst text = `literal\n" + js + "\n`;\nconst keep = true; " + js + "\n", []int{5}},
		{"raw.go", "package sample\nconst a = `data " + slash + "`\nconst b = `trailing\\` " + slash + "\n", []int{3}},
		{"percent.rb", "bits = 2\nshifted = 1 <<bits\nshifted = shifted<<bits\n@shifted = shifted << bits\nshifted = @shifted <<bits\n" +
			"text = %q{marker " + hash + " {nested}}\nother = %q[ordinary] " + hash + "\n", []int{7}},
		{"ruby-command-percent-with-text.rb", "def accept(text); text; end\npayload = accept %q!ordinary opening words\n" +
			hash + "\nordinary closing words\n!; " + hash + "\n", []int{5}},
		{"raw.cpp", "const auto s = R\"tag(quote \" " + slash + ")other\" still raw)tag\";\nconst auto t = R\"(data)\"; " + slash + "\n", []int{2}},
		{"raw-header.h", "const char *s = R\"(quoted \" /* explanation " + sonar + " */ )\";\n" +
			"const char *t = u8R\"tag(quoted \" /* explanation " + sonar + " */ )tag\";\n" +
			"int real; /* explanation " + sonar + " */\n", []int{3}},
		{"c-header.h", "#define R\nconst char *s = R\"(prefix \" /* " + clang + metadata + "; */ \"suffix)\";\n", []int{2}},
		{"c-prose-header.h", "#define R\nconst char *s = R\"(prefix \" /* explanation \" // " + clang + metadata + "; */ \"suffix)\";\n", []int{2}},
		{"dual-header.h", "#define R\nconst char *s = R\"(prefix \" // " + clang + metadata + "; )\";\n;\n", []int{2}},
		{"multiline-header.h", "const char *s = R\"tag(first\n/* explanation " + sonar + " */\n)tag\";\n" +
			"int real; /* explanation " + sonar + " */\n", []int{4}},
		{"spliced-header.h", "#define R\r\nconst char *s = R\"(prefix \" /* explanation " + clang + metadata + "; */ \"su\\\r\nffix)\" \"extra\";\r\n", []int{2}},
		{"trigraph-header.h", "#define R\nconst char *s = R\"(prefix \" /* explanation " + clang + metadata + "; */ \"escaped ??/\" still text)\";\n", []int{2}},
		{"gnu-splice-header.h", "#define R\nconst char *s = R\"(prefix \" /* explanation " + clang + metadata + "; */ \"su\\ \t\nffix)\";\n", []int{2}},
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
		{"hash-remainder.rb", "def decoy(text = nil); text; end\nq = 3\ncase {decoy: 4}\nin {decoy:\n  n}\nend\n" +
			"text = decoy %q!\"!\n" + annotation + "\nratio = n %q; " + annotation + "\n;\n", []int{8, 9}},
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

func TestInlineSuppressionCheckPreservesRubyOpaqueBacktick(t *testing.T) {
	repo := newInlineSuppressionRepo(t)
	const file = "command.rb"
	contents := []string{
		"run = false", "if run", "  payload=`ordinary text", "  more text",
		"  more text", "  more text", "  more text", "  replace text", "  literal end`",
		"end", "# replace outside", "",
	}
	target := filepath.Join(repo, file)
	writeFile(t, target, strings.Join(contents, "\n"))
	testutil.RunGit(t, repo, "add", file)
	testutil.RunGit(t, repo, "commit", "-m", "seed multiline command")

	marker := "# " + "no" + "qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	contents[7], contents[10] = "  "+marker, marker
	writeFile(t, target, strings.Join(contents, "\n"))
	testutil.RunGit(t, repo, "add", file)

	// The staged checker reads a zero-context patch. Only the two marker
	// rows changed, so the literal opener must come from the index blob.
	outputPath := filepath.Join(repo, ".artifacts", "source-annotations.json")
	output, err := runSuppressionCheckWithEnv(repo, "SUPPRESSION_TRACKING_OUTPUT="+outputPath)
	if err != nil {
		t.Fatalf("local checker failed: %v\n%s", err, output)
	}
	var lines []int
	for _, entry := range readSuppressionRecords(t, outputPath).Suppressions {
		lines = append(lines, entry.Line)
	}
	if !slices.Equal(lines, []int{11}) {
		t.Fatalf("%s annotation lines = %v, want [11]", file, lines)
	}
}
