package scripts

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/testutil"
)

func TestInlineSuppressionCheckDistinguishesLanguageCommentsFromData(t *testing.T) {
	repo := newInlineSuppressionRepo(t)
	metadata := " rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends"
	slash := "//" + "no" + "lint" + metadata
	hash := "# " + "no" + "qa" + metadata
	js := "// " + "eslint" + "-disable-line" + metadata
	ts := "// @" + "ts" + "-ignore" + metadata
	fixtures := []struct {
		file    string
		content string
		lines   []int
	}{
		{"block.go", "package sample\n/* recorded example: " + slash + " */\nvar n = 0 /* regular comment */ " + slash + "\n", []int{3}},
		{"template.js", "const value = 1;\nconst text = `literal " + js + "\n${({value: (value " + ts + "\n)}).value}`;\n", []int{3}},
		{"regex.js", "const text = /[//" + "no" + "lint:]/;\nconst re = /['\"]+/; " + js + "\nconst ratio = 1 / 2; " + js + "\n", []int{2, 3}},
		{"raw.go", "package sample\nconst a = `data " + slash + "`\nconst b = `trailing\\` " + slash + "\n", []int{3}},
		{"percent.rb", "text = %q{marker " + hash + " {nested}}\nother = %q[ordinary] " + hash + "\n", []int{2}},
		{"percent-operands.rb", "q = 2; result = 10 %q; " + hash + "\nleft = 10\nr = [2]\nresult = left %r[0]; " + hash + "\nresult = (10)%q; " + hash + "\nresult = receiver.emit() %r[0]; " + hash + "\nresult = __LINE__ %q; " + hash + "\n", []int{1, 4, 5, 6, 7}},
		{"percent-arguments.rb", "emit %q{literal " + hash + "} " + hash + "\nreceiver.emit %q/literal " + hash + "/ " + hash + "\ndef label\n  return %q{literal " + hash + "} " + hash + "\nend\nvalue = 10 + %q{literal " + hash + "} " + hash + "\n", []int{1, 2, 4, 6}},
		{"percent-method-parameters.rb", "def ratio(n, q)\n  value = n %q; " + hash + "\n  if n\n    value = n %q; " + hash + "\n  end\n  n %q; " + hash + "\nend\nn %q{literal " + hash + "} " + hash + "\n", []int{2, 4, 6, 8}},
		{"percent-method-bare-parameters.rb", "def ratio n, q # parameters\n  n %q; " + hash + "\nend\ndef without_arguments\n  n %q{literal " + hash + "} " + hash + "\nend\ndef empty_arguments()\n  n %q{literal " + hash + "} " + hash + "\nend\n", []int{2, 5, 8}},
		{"destructured-block.rb", "q = 3\n[[7]].map { |(n)| n %q; " + hash + "\n}\n" +
			"[[[8, 11], 2]].map do |\n  ((left, *others), divisor); scratch|\n  scratch = left /divisor; " + hash +
			"\n  others.first + scratch\nend\nn %q{outside " + hash + "} " + hash + "\n", []int{2, 6, 9}},
		{"percent-block-parameters.rb", "q = 2\n[10].each do |n|\n  n %q; " + hash + "\nend\nn %q{literal " + hash + "} " + hash + "\n[10].each { |m|\n  m %q; " + hash + "\n}\nm %q{literal " + hash + "} " + hash + "\n", []int{3, 5, 7, 9}},
		{"backticks.rb", "text = `printf %s don\\'t` " + hash + "\nexample = `printf %s\\`\n" + hash + "\n` " + hash + "\nnested = `printf %s #{`printf inner`} #{%Q(#{ { key: \"}\" }[:key] })}` " + hash + "\n", []int{1, 4, 5}},
		{"backtick-names.rb", "symbol = :` " + hash + "\nreceiver&.`('literal') " + hash + "\ndef `(arg) " + hash + "\n  arg\nend\nalias name ` " + hash + "\nchar = ?` " + hash + "\nputs :` " + hash + "\n", []int{1, 2, 3, 6, 7, 8}},
		{"backtick-arguments.rb", "text = true ? true.nil?() :`printf data\n" + hash + "\n` " + hash + "\noptions = {label:`printf data\n" + hash + "\n`} " + hash + "\n", []int{3, 6}},
		{"quoted-ruby.rb", "text = \"inert \\#{\n" + hash + "\n}\" " + hash + "\ntext = \"#{ { key: \"#{1}\" }[:key] }\" " + hash + "\ntext = 'inert #{\n" + hash + "\n}' " + hash + "\n", []int{3, 4, 7}},
		{"ruby-character-literals.rb", "text = ?'; " + hash + "\ntext = ?\"; " + hash +
			"\nescaped = ?\\'; " + hash + "\ncontrol = ?\\M-\\C-\"; " + hash +
			"\np ?#; " + hash + "\nunicode = ?\\u{ 41 }; " + hash + "\n", []int{1, 2, 3, 4, 5, 6}},
		{"ruby-character-ternary.rb", "choose = true\nresult = choose ?'data\n" + hash +
			"\n' : 'fallback'; " + hash + "\nresult = false ?\"left\" : \"right\"; " + hash +
			"\nresult = ?a ?'left' : \"right\"; " + hash + "\nresult = 2?'left' : 'right'; " + hash + "\n", []int{4, 5, 6, 7}},
		{"ruby-punctuation-globals.rb", "word = $'; " + hash + "\nloaded = $\"; " + hash + "\nprefix = $\x60; " + hash +
			"\nq = 2\nratio = $/ /q; " + hash + "\noption = $-a /q; " + hash +
			"\ntext = $! ?'left' : 'right'; " + hash + "\n", []int{1, 2, 3, 5, 6, 7}},
		{"ruby-punctuation-globals-interpolation.rb", "data = \"#$\"\n" + hash + "\n\"; " + hash +
			"\ndata = \"#{ $' }\"; " + hash + "\ndata = %Q!#$! literal\n" + hash + "\n!; " + hash +
			"\ndata = <<TEXT\n#$\\\nTEXT\n1 " + hash + "\n", []int{3, 4, 7, 11}},
		{"ruby-embedded-documentation.rb", "\uFEFF=begin notes\ndon't treat prose as code\n" + hash +
			"\n=endlessly\n" + hash + "\n  =end\n=end tail\n1 " + hash +
			"\ntext = <<~DOC\n=begin\n" + hash + "\nDOC\ntext = \"literal\n=begin\n" + hash +
			"\n=end\n\" " + hash + "\nvalue =begin\n  1 " + hash + "\nend\n", []int{8, 17, 19}},
		{"ruby-implicit-percent.rb", "text = %!don't!; " + hash + "\ntext = %\"don't\"; " + hash +
			"\ntext = %\\don't\\; " + hash + "\ntext = %!don't \\! text!; " + hash +
			"\nemit %/don't/; " + hash + "\ntext = % don't ; " + hash +
			"\nq = 4\nvalue = q %!true; " + hash + "\nvalue = unknown % divisor; " + hash +
			"\ntext = %#don't#; " + hash + "\n", []int{1, 2, 3, 4, 5, 6, 8, 9, 10}},
		{"ruby-pattern-bindings.rb", "case {value: [4, 3]}\n" +
			"in {value: [n, q]}\n" +
			"  ratio = n %q; " + hash + "\n" +
			"end\n" +
			"[5, 3] => [n, q]\n" +
			"ratio = n %q; " + hash + "\n", []int{3, 6}},
		{"ruby-pattern-hash-rocket.rb", "def decoy(argument = nil); argument; end\n" +
			"data = {:name => decoy, :message => (decoy %q!\n" +
			hash + "\n" +
			"!)}; " + hash + "\n", []int{4}},
		{"ruby-keyword-parameters.rb", "def keyword(n: 4)" + "\n" +
			"  q = 2" + "\n" +
			"  n %q; " + hash + "\n" +
			"end" + "\n" +
			"def bare n: 4" + "\n" +
			"  q = 3" + "\n" +
			"  n %q; " + hash + "\n" +
			"end" + "\n" +
			"def decoy(value = nil); value; end" + "\n" +
			"def mixed(*rest, n: 4, text: 'some, decoy, text', opts: {name: String('a,b')}, **kw, &fn)" + "\n" +
			"  q = 3" + "\n" +
			"  value = n %q; " + hash + "\n" +
			"  rest.define_singleton_method(:%) { |divisor| length % divisor }" + "\n" +
			"  kw.define_singleton_method(:%) { |divisor| length % divisor }" + "\n" +
			"  count = rest %q; " + hash + "\n" +
			"  labels = kw %q; " + hash + "\n" +
			"  raise unless count == 1 && labels == 1" + "\n" +
			"  payload = decoy %q!" + "\n" +
			hash + "\n" +
			"!; " + hash + "\n" +
			"  [value, rest, kw, fn.call, opts, payload]" + "\n" +
			"end" + "\n" +
			"def isolated(value = nil); value; end" + "\n" +
			"[[]].each do |*rows, isolated: 7, **kv|" + "\n" +
			"  q = 3" + "\n" +
			"  result = isolated %q; " + hash + "\n" +
			"  raise unless result == 1 && rows == [[]] && kv.empty?" + "\n" +
			"end" + "\n" +
			"payload = isolated %q!" + "\n" +
			hash + "\n" +
			"!; " + hash + "\n", []int{3, 7, 12, 15, 16, 20, 26, 31}},
		{"ruby-rescue-bindings.rb", "class ValueError < StandardError" + "\n" +
			"  def %(operand)" + "\n" +
			"    10 % operand" + "\n" +
			"  end" + "\n" +
			"end" + "\n" +
			"begin" + "\n" +
			"  raise ValueError" + "\n" +
			"rescue => err" + "\n" +
			"  q = 2" + "\n" +
			"  value = err %q; " + hash + "\n" +
			"end" + "\n" +
			"after = err %q; " + hash + "\n" +
			"begin" + "\n" +
			"  raise ValueError" + "\n" +
			"rescue ::IOError," + "\n" +
			"       ValueError => typed" + "\n" +
			"  q = 3" + "\n" +
			"  typed_value = typed %q; " + hash + "\n" +
			"end" + "\n" +
			"def isolated(input = nil); input; end" + "\n" +
			"1.times do" + "\n" +
			"  begin" + "\n" +
			"    raise ValueError" + "\n" +
			"  rescue => isolated" + "\n" +
			"    q = 4" + "\n" +
			"    discarded = isolated %q; " + hash + "\n" +
			"    raise unless discarded == 2" + "\n" +
			"  end" + "\n" +
			"end" + "\n" +
			"literal = isolated %q!" + "\n" +
			hash + "\n" +
			"!; " + hash + "\n", []int{10, 12, 18, 26, 32}},
		{"ruby-for-bindings.rb", "for n in [10]" + "\n" +
			"  q = 2" + "\n" +
			"  value = n %q; " + hash + "\n" +
			"end" + "\n" +
			"value = n %q; " + hash + "\n" +
			"for outer, (inner, @other), *rest in [[13, [3, nil], 2]] do" + "\n" +
			"  last = rest.fetch(0)" + "\n" +
			"  value = outer %inner + inner %last; " + hash + "\n" +
			"end" + "\n" +
			"2.times do" + "\n" +
			"  for outer, dropped in [[9, 2]]" + "\n" +
			"    value = outer %dropped; " + hash + "\n" +
			"  end" + "\n" +
			"end" + "\n" +
			"def dropped(value = nil); value; end" + "\n" +
			"closed = dropped %q!" + "\n" +
			"" + hash + "\n" +
			"!; " + hash + "\n", []int{3, 5, 8, 12, 18}},
		{"ruby-parallel-assignment.rb", "a, q = 4, 2; value = a %q; " + hash + "\ndef scoped\n  n, p,\n    r = 13, 2, 3\n  n %p + p %r; " + hash +
			"\nend\ndef consume(value = 0, other = 0); value; end\nconsume(0, q = 2)\nvalues = [\n  consume, q = 2\n]\nclosed = consume %q!\n" + hash + "\n!; " + hash + "\n", []int{1, 5, 14}},
		{"ruby-regex-and-division.rb", "text = /don't/; " + hash + "\ntext = /[a\\/b'] " + hash + "/x; " + hash + "\nconsume /don't/; " + hash + "\nq = 3\namount = 24\nvalue = amount /q; " + hash + "\nvalue = quantity / divisor; " + hash + "\nvalue = /one\\/two/i /q; " + hash + "\n", []int{1, 2, 3, 6, 7, 8}},
		{"ruby-regex-captures.rb", "/(?<n>4)/ =~ '4'; q = 2; n %q; " + hash + "\n" +
			"'4' =~ /(?<right>4)/; right %q{" + hash + "}\n", []int{1}},
		{"ruby-singleton-methods.rb", "obj = Object.new\ndef obj.value(n)\n  q = 2; n %q; " + hash + "\nend\n" +
			"def ([\")\", obj].last).[](n)\n  q = 2; n %q; " + hash + "\nend\n", []int{3, 6}},
		{"ruby-singleton-class.rb", "n = '%s'; q = 'hello'; class << n %q; " + hash + "\n" +
			"  def self.n(value); value; end\n  n %q{literal " + hash + "}\nend\nn %q; " + hash + "\n", []int{1, 5}},
		{"ruby-bare-defaults.rb", "def ratio n, q = n / 2, pattern: /[,#]/ " + hash + "\n" +
			"  n %q; " + hash + "\nend\ndef optional n,\n    q=2, text=%q{literal " + hash + "}\n  n %q; " + hash + "\nend\n", []int{1, 2, 6}},
		{"ruby-endless-method.rb", "n = 4\ndef identity(value) = value\nq = 2; n %q; " + hash + "\n", []int{3}},
		{"ruby-superclass-scope.rb", "n = 4; q = 2\nclass Shape < (n %q; " + hash + "\n  Object)\n" +
			"  def self.n(value); value; end\n  n %q{literal " + hash + "}\nend\nn %q; " + hash + "\n", []int{2, 7}},
		{"ruby-nested-assignment.rb", "(a, b), c = [4, 3], 2; q = 2; a %q; " + hash + "\n" +
			"(left, " + hash + "\n (_, right), *), rest = [4, [3, 2], 1], 8\nq = 2; right %q; " + hash + "\n", []int{1, 2, 4}},
		{"typescript-async-arrow-returns.ts", "const direct = async (): Promise<boolean> => await /['\"]/.test('x'); " + js + "\n" +
			"const nested = async (): Promise<(value: string) => boolean> => {\n  const match = await /['\"]/.test('x'); " + js + "\n" +
			"  return value => match || value === \"chosen\";\n};\n", []int{1, 3}},
		{"typescript-generic-arrows.tsx", "const direct = async <T,>() => await /['\"]/.test('x'); " + js + "\n" +
			"const annotated = async <T extends { input: string }, U = Array<T>,>(value: T): Promise<boolean> => {\n" +
			"  return await /['\"]/.test(value.input); " + js + "\n};\n", []int{1, 3}},
		{"private-callable-methods.cjs", "class PrivateMethods {\n  async #check() { return await /['\"]/.test('x'); " + js + "\n  }\n" +
			"  *#generate() { yield /['\"]/.test('x'); " + js + "\n  }\n}\n", []int{2, 4}},
		{"typescript-generic-methods.tsx", "class GenericMethods {\n  async check<T extends { async<U>(value: U): U },>(value: T): Promise<boolean> {\n" +
			"    return await /['\"]/.test(value.async('x')); " + js + "\n  }\n}\n", []int{3}},
		{"ruby-nested-conditionals.rb", "def ratio(n)\n  if true then if true; 1; end; end\n  q = 2; n %q; " + hash + "\n" +
			"  if true then 1 if n > 0; end\n  n %q; " + hash + "\nend\n", []int{3, 5}},
		{"ambient-script.js", "globalThis.await = 4;\nconst ratio = await / 2; " + js + "\n" +
			"async function active() { return await /[// " + "NO" + "SONAR]/.test(\"N\"); }\n", []int{2}},
		{"class-field-context.cjs", "const await = 4;\nasync function main() {\n  class Box {\n    width = await / 2; " + js + "\n" +
			"    [await /[// " + "NO" + "SONAR]/.test(\"N\") ? \"small\" : \"large\"] = await / 2; " + js + "\n" +
			"  }\n  return new Box();\n}\n", []int{4, 5}},
		{"ruby-heredocs.rb", "first = <<TEXT " + hash + "\ndon't\n" + hash + "\nTEXT trailing\nTEXT\nvalue = 1 " + hash + "\nsecond = <<-'END LABEL'\ndon't\n" + hash + "\n  END LABEL\nthird = <<~\"MORE\"\ndon't\n  MORE\nvalue = 2 " + hash + "\n", []int{1, 6, 14}},
		{"ruby-heredoc-files.rb", "consume <<A, <<-B " + hash + "\nfirst don't\nA\nsecond don't\n  B\nvalue = 3 " + hash + "\nwidth = 10\namount = 2\nvalue = width <<amount; " + hash + "\n", []int{1, 6, 9}},
		{"raw.cpp", "const auto s = R\"tag(quote \" " + slash + ")other\" still raw)tag\";\nconst auto t = R\"(data)\"; " + slash + "\n", []int{2}},
		{"continued-comment.cpp", "// begins \\ \ntext continues \\\nR\"foo(\nint helper() { return 0; } " + slash +
			"\n// begins \\\nR\"tag(\nint main() { return helper(); } " + slash + "\n", []int{4, 7}},
		{"continued-comment.c", "// continues \\\nR\"ignored(\nint main(void) { return 0; } " + slash + "\n", []int{3}},
		{"character-literals.cpp", "int multi = 'a\"'; " + slash + "\nint decimal = 1'000 + 'b\"'; " + slash +
			"\nint hex = 0xF'0 + 'c\"'; " + slash + "\nchar8_t quote = u8'\"'; " + slash + "\n", []int{1, 2, 3, 4}},
		{"character-literals.c", "int multi = 'a\"'; " + slash + "\n", []int{1}},
		{"raw.rs", "const S: &str = r##\"quote \" " + slash + " \"# still raw\"##;\nconst T: &str = r#\"ordinary\"#; " + slash + "\n", []int{2}},
		{"carry.js", "class Example {\n #value = 1;\n display() {\n this.#value; const text = `\n " + js + "\n`; " + js + "\n return text;\n }\n}\n", []int{6}},
		{"metadata.js", "const text = 'literal //" + "no" + "lint rationale=example text; owner=@sample; remove-when=example ends'; " + js + "\n", []int{1}},
		{"literal-type-arguments.ts", "declare const f: (<T>() => T) & number;" + "\n" +
			"const ratio = f<'x'> / 2; " + js + "\n" +
			"const negative = f<-0x2n> / 2; " + js + "\n" +
			"const tuple = f<readonly [name: \"named\", count?: 2]> / 2; " + js + "\n" +
			"const parenthesized = f<(\"named\" | 2)> / 2; " + js + "\n" +
			"const record = f<{ name: \"named\"; count?: 2 }> / 2; " + js + "\n" +
			"const template = f<`tag-${string}`> / 2; " + js + "\n" +
			"const compare = 8 < (2 + 3) > /['\"]/.test(\"x\") as any; " + js + "\n" +
			"const text = f<\"" + js + "\"> / 2; // ordinary comment" + "\n", []int{2, 3, 4, 5, 6, 7, 8}},
		{"generic.ts", "type N<T> = number; const ratio = value as N<string> / 2; " + js + "\n", []int{1}},
		{"instantiation.ts", "declare const f: (<T>() => T) & number;\ndeclare const pair: (<T, U>() => T) & number;\ntype Box<T> = { item: T };\nconst ratio = f<string> / 2; " + js +
			"\nconst nested = pair<Box<string[]>, number> /* ordinary */ / 2; " + js + "\nconst member = ({ f }).f /* ordinary */ <unknown> / 2; " + js +
			"\nconst denominator = f<string> / Number(/['\"]/.test(\"x\")); " + js + "\nconst left = 1, right = 2;\nconst relational = left < right + 3 > /['\"]/.test(\"x\") as any; " + js +
			"\nconst shift = 8 >> (Number(/['\"]/.test(\"x\")) + 1); " + js + "\n", []int{4, 5, 6, 7, 9, 10}},
		{"optional-catch.js", "try {} catch {} /['\"]/.test(text); " + js + "\n", []int{1}},
		{"debugger.js", "debugger\n/['\"]/.test(text); " + js + "\n", []int{2}},
		{"jump.js", "while (false) { break\n/['\"]/.test(text); " + js + "\n}\n", []int{2}},
		{"return-asi.js", "function direct() { return\n{} /['\"]/.test(\"text\"); " + js +
			"\n}\nfunction commented() { return /* line\nends here */ {} /['\"]/.test(\"text\"); " + js +
			"\n}\nfunction division() { return {value: 4} / 2; " + js + "\n}\nfunction member(object) { return object.return\n/ 2; " + js +
			"\n}\nfunction beforeDivision() { return value\n/ 2; " + js + "\n}\n", []int{2, 5, 7, 10, 13}},
		{"bare-declaration-asi.js", "let value\n/['\"]/.test(\"text\"); " + js +
			"\nvar first, second /* line\nends here */ /['\"]/.test(\"text\"); " + js +
			"\nfunction nested() { if (true) var local\n/['\"]/.test(\"text\"); " + js +
			"\n}\nlet initialized = 8\n/ 2; " + js + "\nlet delayed\n= 8\n/ 2; " + js +
			"\nconst object = {let: 4}; const ratio = object.let\n/ 2; " + js + "\n", []int{2, 4, 6, 9, 12, 14}},
		{"visible-arrow-bindings.cjs", "const await = 4;" + "\n" +
			"const yield = 8;" + "\n" +
			"const ordinary = () => await / 2; " + js + "\n" +
			"const one = n => await / n; " + js + "\n" +
			"const block = () => {" + "\n" +
			"  return await / 2; " + js + "\n" +
			"};" + "\n" +
			"const asyncParens = async /* same line */ () => await /[// " + "NO" + "SONAR" + "]/.test('N');" + "\n" +
			"const asyncBare = async n => await /[// " + "NO" + "SONAR" + "]/.test(n);" + "\n" +
			"const asyncBlock = async () => {" + "\n" +
			"  const passed = await /[// " + "NO" + "SONAR" + "]/.test('N');" + "\n" +
			"  return yield / 2; " + js + "\n" +
			"};" + "\n" +
			"const mixed = async () => {" + "\n" +
			"  const ordinaryInside = () => await / 2; " + js + "\n" +
			"  return 'N' + (await /[// " + "NO" + "SONAR" + "]/.test('N')) + ordinaryInside();" + "\n" +
			"};" + "\n" +
			"const after = await / 2; " + js + "\n", []int{3, 4, 6, 12, 15, 18}},
		{"arrow-boundaries.cjs", "const await = 4; const yield = 8;\nconst block = () => {}\nconst first = await / 2; " + js +
			"\nconst lazy = async () => await /['\"]/.test(\"text\")\nconst later = yield / 2; " + js +
			"\nconst parenthesized = (async () => await /['\"]/.test(\"text\"))\nconst next = await / 2; " + js +
			"\nconst comma = async () => await /['\"]/.test(\"text\"), ratio = await / 2; " + js +
			"\nconst nested = async () => (async () => await /['\"]/.test(\"text\")) && await /['\"]/.test(\"text\"); " + js + "\n", []int{3, 5, 7, 8, 9}},
		{"typescript-declarations.ts", "interface Example {} /['\"]/.test(\"text\"); " + js +
			"\nenum Choice { One = 1 } /['\"]/.test(\"text\"); " + js +
			"\nexport const enum Flag { Active = 1 } /['\"]/.test(\"text\"); " + js +
			"\ninterface Parent<T> { member?: T }\ninterface Nested<T extends { call: (x: number) => { item: number } }> extends Parent<T> {} /['\"]/.test(\"text\"); " + js +
			"\nconst fields = {interface: 4, enum: 2}; const ratio = fields.interface / 2; " + js + "\n", []int{1, 2, 3, 5, 6}},
		{"typescript-namespaces.ts", "namespace Simple {} /['\"]/.test(\"text\"); " + js +
			"\nnamespace Outer.Inner { export const value = 1 } /['\"]/.test(\"text\"); " + js +
			"\nmodule Legacy {} /['\"]/.test(\"text\"); " + js +
			"\nconst fields = {namespace: 4, module: 2}; const ratio = fields.namespace / 2; " + js + "\n", []int{1, 2, 3, 4}},
		{"hashbang.js", "#!/usr/bin/env node " + js + "\n/['\"]/.test(\"text\"); " + js +
			"\nconst command = \"#!/usr/bin/env node\"; " + js + "\n", []int{2, 3}},
		{"static-imports.mjs", "import \"node:path\"\n/['\"]/.test(\"text\"); " + js +
			"\nimport { basename } from \"node:path\"\n/['\"]/.test(basename(\"/tmp/example\")); " + js +
			"\nimport values from \"data:application/json,%7B%22count%22%3A8%7D\" with { type: \"json\" }\n/['\"]/.test(String(values.count)); " + js +
			"\nconst dynamic = (await import(\"data:text/javascript,export%20default%208\")).default\n/ 2; " + js +
			"\nconst location = import.meta.url.length\n/ 2; " + js + "\n", []int{2, 4, 6, 8, 10}},
		{"static-reexports.mjs", "export * from \"node:path\"\n/['\"]/.test(\"text\"); " + js +
			"\nexport { readFile as read } from \"node:fs\"\n/['\"]/.test(\"text\"); " + js +
			"\nexport { default as values } from \"data:application/json,%7B%22count%22%3A8%7D\" with { type: \"json\" }\n/['\"]/.test(\"text\"); " + js +
			"\nconst local = 8;\nexport { local }\n/['\"]/.test(String(local)); " + js +
			"\nexport default local\n/ 2; " + js + "\nconst object = {export: 4}; const ratio = object.export\n/ 2; " + js + "\n", []int{2, 4, 6, 9, 11, 13}},
		{"typescript-type-aliases.ts", "type Count = number\n/['\"]/.test(\"text\"); " + js +
			"\ntype Label = \"value\"\n/['\"]/.test(\"text\"); " + js +
			"\ntype Wrapper<T extends {count: number}> = { value: T }\n/['\"]/.test(\"text\"); " + js +
			"\ntype Union =\n  | string\n  | number\n/['\"]/.test(\"text\"); " + js +
			"\ntype Key = keyof\n  { value: number }\n/['\"]/.test(\"text\"); " + js +
			"\ntype Prior = Array<number>\nconst value = 8\n/ 2; " + js + "\nconst object = {type: 4}; const ratio = object.type\n/ 2; " + js +
			"\nconst type = 4; let ordinary = 8;\ntype\nordinary = 8\n/ 2; " + js + "\n", []int{2, 4, 6, 10, 13, 16, 18, 22}},
		{"html-script-comments.js", "<!-- ordinary text\n/['\"]/.test(\"text\"); " + js +
			"\nlet value = 4; const positive = value-->0; " + js +
			"\n/* prefix\n   text */ --> trailing text\n/['\"]/.test(\"text\"); " + js +
			"\nconst literal = \"<!-- ordinary data\"; " + js + "\n", []int{2, 3, 6, 7}},
		{"labeled.js", "label: {} /['\"]/.test(text); " + js + "\nswitch (i) { case 0: {} /['\"]/.test(text); } " + js + "\n", []int{1, 2}},
		{"classes.js", "class Plain {} /['\"]/.test(text); " + js + "\nconst ratio = class Named {} / 2; " + js + "\n", []int{1, 2}},
		{"functions.js", "function f() {} /['\"]/.test('text'); " + js + "\nconst ratio = function f() {} / 2; " + js + "\n", []int{1, 2}},
		{"keywords.cjs", "const await = 4; const a = await / 2; " + js + "\nfunction scale(yield) { const b = yield / 2; " + js + "\n}\n", []int{1, 2}},
		{"captured-functions.cjs", "function outer() {" + "\n" +
			"  const await = 4;" + "\n" +
			"  if (true) { var yield = 8; }" + "\n" +
			"  function ordinary() {" + "\n" +
			"    const first = await / 2; " + js + "\n" +
			"    return yield / first; " + js + "\n" +
			"  }" + "\n" +
			"  async /* comment keeps the async prefix */ function asyncWorker() {" + "\n" +
			"    const match = await /[// " + "NO" + "SONAR" + "]/.test(\"N\");" + "\n" +
			"    const restored = yield / 2; " + js + "\n" +
			"    function nested() {" + "\n" +
			"      return await / 2; " + js + "\n" +
			"    }" + "\n" +
			"    return [match, restored, nested()];" + "\n" +
			"  }" + "\n" +
			"  function /* comment before star */ *generator() {" + "\n" +
			"    yield /[// " + "NO" + "SONAR" + "]/.test(\"N\");" + "\n" +
			"    yield await / 2; " + js + "\n" +
			"  }" + "\n" +
			"  async function* both() {" + "\n" +
			"    yield await /[// " + "NO" + "SONAR" + "]/.test(\"N\");" + "\n" +
			"  }" + "\n" +
			"  const async = 4;" + "\n" +
			"  async /* A line terminator cancels the async prefix." + "\n" +
			"  */ function afterLineBreak() {" + "\n" +
			"    return await / 2 + yield / 2; " + js + "\n" +
			"  }" + "\n" +
			"  return { ordinary, asyncWorker, generator, both, afterLineBreak };" + "\n}\n", []int{5, 6, 10, 12, 18, 26}},
		{"contextual-locals.cjs", "function scale() {\nconst await = 4; const direct = await / 2; " + js +
			"\nif (direct) {\nconst nested = await / 2; " + js + "\nconst yield = 8; { const other = yield / 2; " + js +
			"\n}\n}\nasync function active() {\nconst data = await /[// " + "NO" + "SONAR]/.test(\"x\");" +
			"\nconst value = await /['\"]/.test(\"x\"); " + js + "\n}\nconst arrow = async () => await /['\"]/.test(\"x\"); " + js +
			"\n}\nfunction cost() {\nif (true) { var yield = 12; }\nconst total = yield / 2; " + js +
			"\nfunction* active() {\nyield /[// " + "NO" + "SONAR]/.test(\"x\");\nyield /['\"]/.test(\"x\"); " + js +
			"\n}\n}\n", []int{2, 4, 5, 10, 12, 16, 19}},
		{"contextual-parameter-patterns.cjs", "function defaults(await = [4, 5][0], {yield = 8} = {}) {\n" +
			"return await / 2 + yield / 2; " + js + "\n}\n" +
			"function nested({item: [await], yield: renamed}) {\nreturn await / 2 + renamed; " + js + "\n}\n", []int{2, 5}},
		{"nested-callable-parameters.cjs", "const await = 4; async function outer() {\n" +
			"function divide(value = await / 2 " + js + "\n) { return value; }\n" +
			"const object = { ['halve'](value = await / 2 " + js + "\n) { return value; } };\n" +
			"return await /[// " + "NO" + "SONAR]/.test('N') && divide() === object.halve();\n}\n", []int{2, 4}},
		{"annotated-returns.ts", "function ratio(await: number): Readonly<{ value: number }> {\n" +
			"const value = await / 2; " + js + "\nreturn { value };\n}\n" +
			"class Value { divide(await: number): number {\nreturn await / 2; " + js + "\n} }\n", []int{2, 6}},
		{"hoisted-contextual-names.cjs", "function read() {\nconst first = await / 2; " + js +
			"\n{ var await = 4; }\nreturn first;\n}\n" +
			"const object = { read() {\nconst result = yield / 2; " + js +
			"\nvar yield = 8; return result; } };\n" +
			"const later = () => {\nconst inner = () => yield / 2; " + js +
			"\nvar yield = 12; return inner(); };\n", []int{2, 7, 10}},
		{"contextual-method-captures.cjs", "const await = 4; var yield = 8;\nconst object = {\n" +
			"scale() { return await / 2 + yield / 2; " + js + "\n},\n" +
			"async active() { return await /[// " + "NO" + "SONAR]/.test(\"N\") && yield / 2; " + js + "\n},\n" +
			"*generator() { yield /[// " + "NO" + "SONAR]/.test(\"N\"); return await / 2; " + js + "\n},\n};\n", []int{3, 5, 7}},
		{"of.js", "const of = 4; const ratio = of / 2; " + js + "\nfor (const of of /['\"]/.exec(text)) {} " + js + "\n", []int{1, 2}},
		{"nonnull.ts", "const ratio = obj! / 2; " + js + "\nconst negated = !/['\"]/.test('value'); " + js + "\n", []int{1, 2}},
		{"nonnull.tsx", "const ratio = (<div/>)! / 2; " + js + "\n", []int{1}},
		{"property.js", "obj.return / 2; " + js + "\nobj?.if(true) / 2; " + js + "\n", []int{1, 2}},
		{"elements.jsx", "const element = <div>child</div>; " + js + "\nconst fragment = <>child</>; " + js + "\n", []int{1, 2}},
		{"elements.tsx", "const element: JSX.Element = <div>child</div>; " + js + "\nconst fragment: JSX.Element = <>child</>; " + js + "\n", []int{1, 2}},
		{"jsx-child-text.jsx", "const value = <div>don't</div>; " + js + "\nconst fragment = <>\n  " + js + "\n  /* ordinary JSX child text */\n  <span>it's nested</span>\n  <Box label=\"don't " + js + "\"/>\n  {<em>he said \"hi\"</em>}\n</ >; " + js + "\n", []int{1, 8}},
		{"jsx-opening-tag.tsx", "const value = < Box " + js + "\n title=\"don't " + js + "\"\n>don't</ Box>; " + js + "\n", []int{1, 3}},
		{"jsx-type-arguments.tsx", "const identity = <T extends Wrap<Kind>>(value: T) => value; " + js + "\nconst inferred = <const T,>(value: T) => value; " + js + "\nconst typed = <Box<() => string>>don't</Box>; " + js + "\nconst fromGeneric = <T extends Wrap<Kind>>(value: T) => <Box<T>>don't {value}</Box>; " + js + "\nconst prop = <Box extends={name}>don't</Box>; " + js + "\n", []int{1, 2, 3, 4, 5}},
	}
	for _, fixture := range fixtures {
		writeFile(t, filepath.Join(repo, fixture.file), fixture.content)
		testutil.RunGit(t, repo, "add", fixture.file)
	}
	outputPath := filepath.Join(repo, ".artifacts", "source-annotations.json")
	output, err := runSuppressionCheckWithEnv(repo, "SUPPRESSION_TRACKING_OUTPUT="+outputPath)
	if err != nil {
		t.Fatalf("local checker failed: %v\n%s", err, output)
	}
	lines, pairs := classifiedSuppressionFixtureRecords(t, outputPath)

	var workflow workflowConfig
	readYAMLConfig(t, ".github/workflows/ci.yml", &workflow)
	gate := workflowStepByName(t, workflow.Jobs, "verify", "Verify inline suppression tracking issues were published")
	varsBlock, loopBody := extractSuspectScanVarsAndLoop(t, gate)
	for _, fixture := range fixtures {
		t.Run(fixture.file, func(t *testing.T) {
			if !slices.Equal(lines[fixture.file], fixture.lines) {
				t.Errorf("annotation lines = %v, want %v", lines[fixture.file], fixture.lines)
			}
			patch := stagedSuppressionFixturePatch(t, repo, fixture.file)
			suspects, err := runSuspectScan(t, varsBlock, loopBody, fixture.file, "deadbeef", patch, fixture.content)
			if err != nil {
				t.Fatalf("run actual CI verifier: %v\n%s", err, suspects)
			}
			if want := strings.Join(pairs[fixture.file], ""); suspects != want {
				t.Errorf("workflow verifier pairs = %q, want %q", suspects, want)
			}
		})
	}
}

func classifiedSuppressionFixtureRecords(t *testing.T, outputPath string) (map[string][]int, map[string][]string) {
	t.Helper()
	lines := make(map[string][]int)
	pairs := make(map[string][]string)
	for _, entry := range readSuppressionRecords(t, outputPath).Suppressions {
		lines[entry.File] = append(lines[entry.File], entry.Line)
		pairs[entry.File] = append(pairs[entry.File], fmt.Sprintf("%s\x01%d\x01%s\n", entry.File, entry.Line, entry.Content))
		if entry.Rationale != "verify fixture classification" || entry.Owner != "@test-fixture" {
			t.Errorf("%s:%d annotation metadata came from the wrong source region", entry.File, entry.Line)
		}
	}
	return lines, pairs
}

func stagedSuppressionFixturePatch(t *testing.T, repo, filename string) string {
	t.Helper()
	diff, err := runShellCommand(repo, "git diff --cached --no-ext-diff --no-color -- "+shellQuote(filename), nil)
	if err != nil {
		t.Fatalf("read exact staged patch: %v\n%s", err, diff)
	}
	hunk := strings.Index(diff, "\n@@ ")
	if hunk < 0 {
		t.Fatalf("source fixture has no staged hunk: %q", diff)
	}
	return diff[hunk+1:]
}
