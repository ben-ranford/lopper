package js

import (
	"maps"
	"testing"
)

func TestJSImportUsageResolvesLexicalBindings(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		source string
		counts map[string]int
		unused int
	}{
		{
			name: "named alias",
			file: "source.js",
			source: `import { render as paint } from "library";
paint();
function shadow(paint) { paint(); }
function closure() { paint(); }
{ const paint = fallback; paint(); }
`,
			counts: map[string]int{"render": 2},
		},
		{
			name: "member references",
			file: "source.js",
			source: `import { settings } from "library";
if (ready) { settings.active; }
function closure() { settings["enabled"]; }
if (ready) { const settings = fallback; settings.ignored; }
function shadow(settings) { settings.ignored; }
`,
			counts: map[string]int{"settings": 2},
		},
		{
			name: "TypeScript parameter and block patterns",
			file: "source.ts",
			source: `import { config as settings } from "library";
function explicit({ value: settings }: {value: Config}) { settings.unrelated; }
function retained() { return settings.port; }
if (ready) { const { settings } = fallback; settings.unrelated; }
`,
			counts: map[string]int{"config": 1},
		},
		{
			name: "TypeScript shadowed controls",
			file: "source.ts",
			source: `import { config as settings } from "library";
function explicit({ value: settings }: {value: Config}) { settings.unrelated; }
if (ready) { const { settings } = fallback; settings.unrelated; }
`,
			unused: 1,
		},
		{
			name: "TypeScript unshadowed member",
			file: "source.ts",
			source: `import { config as settings } from "library";
function retained() { return settings.port; }
`,
			counts: map[string]int{"config": 1},
		},
		{
			name: "function var and block hoisting",
			file: "source.js",
			source: `import { draw } from "library";
function shadow() {
  draw();
  if (ready) { var draw = fallback; }
}
if (ready) { draw(); const draw = fallback; }
draw();
`,
			counts: map[string]int{"draw": 1},
		},
		{
			name: "parameter initializer sees its owning scope",
			file: "source.js",
			source: `import { value } from "library";
function setup(config = value) {
  var value = local;
  return value;
}
`,
			counts: map[string]int{"value": 1},
		},
		{
			name: "TypeScript parameter initializer",
			file: "source.ts",
			source: `import { value } from "library";
function setup(config: string = value) {
  var value = local;
  return value;
}
`,
			counts: map[string]int{"value": 1},
		},
		{
			name: "loops, switch and catch",
			file: "source.js",
			source: `import { value } from "library";
for (const { value } of values) { value.notImported; }
for (let value = first; value; value = next) { value.notImported; }
function shadowVar() { for (var value of values) { value.local; } value.notImported; }
switch (value.current) { case "x": let value; value.local; break; }
try { run(); } catch ({ message: value }) { value.notImported; }
`,
			counts: map[string]int{"value": 1},
		},
		{
			name: "computed method name uses the outer scope",
			file: "source.js",
			source: `import { value } from "library";
class Example { [value.label](value) { return value.unrelated; } }
const Expression = class value { get result() { return value.internal; } };
class Static { static { var value; value.internal; } }
const arrow = value => value.unrelated;
const generator = function* value() { yield value.unrelated; };
`,
			counts: map[string]int{"value": 1},
		},
		{
			name: "TypeScript parameter decorators use the outer scope",
			file: "source.ts",
			source: `import * as api from "library"; import { tag } from "library";
class Example {
  constructor(@api.inject public api: unknown) {}
  [api.label](@api.decorator api: any, @api.optional @api.second @tag other?: unknown, value = api.unrelated()) {
    api.unrelated();
  }
}
function local(api: any) {
  class Example {
    method(@api.unrelated api: any) {}
  }
}
`,
			counts: map[string]int{"inject": 1, "label": 1, "decorator": 1, "optional": 1, "second": 1, "tag": 1},
		},
		{
			name: "TypeScript runtime namespaces and class declarations",
			file: "source.ts",
			source: `import { value } from "library";
namespace Local { export const value = {}; value.notImported; }
{ enum value { local }; value.local; }
{ abstract class value {}; value.local; }
function retained() { return value.port; }
`,
			counts: map[string]int{"value": 1},
		},
		{
			name: "namespace and default",
			file: "source.js",
			source: `import def, * as tools from "library";
function shadow(tools) { tools.unrelated(); }
if (ready) { const def = fallback; def(); }
function retained() { tools.build(); def(); }
`,
			counts: map[string]int{"build": 1, "default": 1},
		},
	}

	parser := newSourceParser()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			source := []byte(test.source)
			tree, err := parser.Parse(t.Context(), test.file, source)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Close()

			file := analyzeFile(tree, source, test.file)
			usage := collectDependencyImportUsage(ScanResult{Files: []FileScan{file}}, "library")
			if !maps.Equal(usage.Counts, test.counts) {
				t.Errorf("usage counts = %#v, want %#v", usage.Counts, test.counts)
			}
			if len(usage.UnusedImports) != test.unused {
				t.Errorf("unexpected unused imports: %#v", usage.UnusedImports)
			}
			assertLexicalImportLocations(t, usage, test.file)
		})
	}
}

func assertLexicalImportLocations(t *testing.T, usage dependencyImportUsage, file string) {
	t.Helper()
	for _, entry := range usage.UsedImports {
		for _, location := range entry.Locations {
			if location.File != file || location.Line != 1 || location.Column < 8 {
				t.Errorf("unexpected import location: %#v", location)
			}
		}
	}
}

func TestJSImportUsageKeepsSameNameRequireBindingIndependent(t *testing.T) {
	const source = `import * as api from "library";
function local() {
 const api = require("local-library");
 api.fetch();
}
`
	outer := collectDependencyImportUsageFromSource(t, "library", source)
	if len(outer.UsedImports) != 0 || len(outer.UnusedImports) != 1 {
		t.Errorf("outer scope usage = %#v, want an unused import", outer)
	}
	inner := collectDependencyImportUsageFromSource(t, "local-library", source)
	if inner.Counts["fetch"] != 1 || len(inner.UnusedImports) != 0 {
		t.Errorf("local scope usage = %#v, want exactly one fetch reference", inner)
	}
}

func TestJSImportUsagePreservesBareVarRedeclarations(t *testing.T) {
	cases := []struct {
		name   string
		source string
		counts map[string]int
		unused int
	}{
		{"after initializer", `var api = require("library"); var api; api.fetch();`, map[string]int{"fetch": 1}, 0},
		{"before initializer", `var api; var api = require("library"); api.fetch();`, map[string]int{"fetch": 1}, 0},
		{"conditional function var", `function run() {
  var api = require("library");
  if (ready) { var api; }
  api.fetch();
}`, map[string]int{"fetch": 1}, 0},
		{"mixed declarations", `var api = require("library"), visible = true;
for (var api, cycle = 0; cycle < 1; cycle++) { api.fetch(); }`, map[string]int{"fetch": 1}, 0},
		{"destructured require", `var {fetch: read} = require("library"); var read; read();`, map[string]int{"fetch": 1}, 0},
		{"destructured declaration without use", `var {fetch: read} = require("library"); var read;`, nil, 1},
		{"conditional initialization", `var api = require("library"); if (ready) { var api = fallback; } api.fetch();`, nil, 1},
		{"two initializers", `var api = require("library"); var api; var api = require("library"); api.fetch();`, nil, 1},
		{"loop assignment", `var api = require("library"); for (var api of values) { api.fetch(); }`, nil, 1},
		{"separate function", `var api = require("library");
function shadow() { api.unrelated(); if (ready) { var api; } }
api.fetch();`, map[string]int{"fetch": 1}, 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			usage := collectDependencyImportUsageFromSource(t, "library", test.source)
			if !maps.Equal(usage.Counts, test.counts) || len(usage.UnusedImports) != test.unused {
				t.Errorf("usage counts = %#v and unused imports = %d, want %#v and %d", usage.Counts, len(usage.UnusedImports), test.counts, test.unused)
			}
		})
	}
}

func TestJSImportUsagePreservesVarOverwriteOfHoistedFunction(t *testing.T) {
	cases := []struct {
		name   string
		source string
		counts map[string]int
		unused int
	}{
		{"program declaration first", `function api() {}
api.call(null);
var api = require("library");
api.fetch();`, map[string]int{"fetch": 1}, 0},
		{"program declaration last", `var api = require("library");
api.fetch();
function api() {}`, map[string]int{"fetch": 1}, 0},
		{"function body declaration first", `function run() {
  function api() {}
  api.call(null);
  var api = require("library");
  api.fetch();
}`, map[string]int{"fetch": 1}, 0},
		{"function body declaration last", `function run() {
  var api = require("library");
  api.fetch();
  function api() {}
}`, map[string]int{"fetch": 1}, 0},
		{"destructured initializer", `function read() {}
read();
var {fetch: read} = require("library");
read();`, map[string]int{"fetch": 1}, 0},
		{"only reads before initializer", `function api() {}
api.call(null);
var api = require("library");`, nil, 1},
		{"deferred program reference", `function run() { api.fetch(); }
function api() {}
var api = require("library");
run();`, map[string]int{"fetch": 1}, 0},
		{"deferred function body reference", `function run() {
  const later = () => api.fetch();
  function api() {}
  var api = require("library");
  later();
}`, map[string]int{"fetch": 1}, 0},
		{"deferred method reference", `const runner = { later() { api.fetch(); } };
function api() {}
var api = require("library");
runner.later();`, map[string]int{"fetch": 1}, 0},
		{"immediately invoked reference", `function api() {}
(() => api.call(null))();
var api = require("library");`, nil, 1},
		{"computed method reference", `function api() { return "name"; }
const runner = { [api.call(null)]() {} };
var api = require("library");`, nil, 1},
		{"competing initializer", `function api() {}
var api = require("library");
if (ready) { var api = other; }
api.fetch();`, nil, 1},
		{"function shadow", `var api = require("library");
function run() {
  function api() {}
  api.call(null);
}
api.fetch();`, map[string]int{"fetch": 1}, 0},
		{"lexical block function", `const api = require("library");
{
  function api() {}
  api.call(null);
}
api.fetch();`, map[string]int{"fetch": 1}, 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			usage := collectDependencyImportUsageFromSource(t, "library", test.source)
			if !maps.Equal(usage.Counts, test.counts) || len(usage.UnusedImports) != test.unused {
				t.Errorf("usage counts = %#v and unused imports = %d, want %#v and %d", usage.Counts, len(usage.UnusedImports), test.counts, test.unused)
			}
		})
	}
}

func TestJSImportUsageResolvesReadsAroundHoistedOverwrite(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		source string
		used   bool
	}{
		{"deferred instance field", "source.js", `function api() {}
class Runner { value = api.fetch(); }
var api = require("library");
new Runner();`, true},
		{"instance field named static", "source.js", `function api() {}
class Runner { static = api.fetch(); }
var api = require("library");
new Runner();`, true},
		{"deferred typed instance field", "source.ts", `function api() {}
class Runner { readonly value: unknown = api.fetch(); }
var api = require("library");
new Runner();`, true},
		{"immediately constructed instance", "source.js", `function api() {}
new class { value = api.call(null); }();
var api = require("library");`, false},
		{"field decorator is immediate", "source.ts", `function api() { return () => {}; }
class Runner { @api.call(null) value: unknown = api.fetch(); }
var api = require("library");
new Runner();`, true},
		{"static field value", "source.js", `function api() {}
class Runner { static #value = api.call(null); }
var api = require("library");`, false},
		{"static typed field value", "source.ts", `function api() {}
class Runner { public static readonly value: unknown = api.call(null); }
var api = require("library");`, false},
		{"static initializer block", "source.js", `function api() {}
class Runner { static { api.call(null); } }
var api = require("library");`, false},
		{"computed instance field name", "source.js", `function api() { return "value"; }
class Runner { [api.call(null)] = true; }
var api = require("library");
new Runner();`, false},
		{"deferred function default", "source.js", `function api() {}
function run(value = api.fetch()) {}
var api = require("library");
run();`, true},
		{"deferred method default", "source.js", `function api() {}
const runner = { run(value = api.fetch()) {} };
var api = require("library");
runner.run();`, true},
		{"immediately invoked arrow default", "source.js", `function api() {}
((value = api.call(null)) => value)();
var api = require("library");`, false},
		{"generator body deferred until next", "source.js", `function api() {}
const run = (function* () { yield api.fetch(); })();
var api = require("library");
run.next();`, true},
		{"generator default evaluated on call", "source.js", `function api() {}
(function* (value = api.call(null)) { yield value; })();
var api = require("library");`, false},
	}
	parser := newSourceParser()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			source := []byte(test.source)
			tree, err := parser.Parse(t.Context(), test.file, source)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Close()
			if tree.RootNode().HasError() {
				t.Fatal("invalid timing fixture")
			}
			file := analyzeFile(tree, source, test.file)
			usage := collectDependencyImportUsage(ScanResult{Files: []FileScan{file}}, "library")
			want := map[string]int{}
			unused := 1
			if test.used {
				want["fetch"] = 1
				unused = 0
			}
			if !maps.Equal(usage.Counts, want) || len(usage.UnusedImports) != unused {
				t.Errorf("usage counts = %#v and unused imports = %d, want %#v and %d", usage.Counts, len(usage.UnusedImports), want, unused)
			}
		})
	}
}

func TestJSImportUsageRecoversBindingsFromIncompleteSource(t *testing.T) {
	cases := []struct {
		name   string
		source string
		counts map[string]int
		unused int
	}{
		{
			name:   "partially typed named import alias",
			source: `import { /* documented */ fetch as } from "library"; fetch();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name:   "unfinished require destructuring",
			source: `const { fetch: } = require("library"); fetch();`,
			unused: 1,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			usage := collectDependencyImportUsageFromSource(t, "library", test.source)
			if !maps.Equal(usage.Counts, test.counts) || len(usage.UnusedImports) != test.unused {
				t.Errorf("usage counts = %#v and unused imports = %d, want %#v and %d", usage.Counts, len(usage.UnusedImports), test.counts, test.unused)
			}
		})
	}
}

func TestJSImportUsagePreservesCatchVarBindings(t *testing.T) {
	cases := []struct {
		name   string
		source string
		counts map[string]int
		unused int
	}{
		{
			name: "matching catch parameter",
			source: `var api = require("library");
try { throw {}; } catch (api) { if (ready) { var api = fallback; } api.unrelated(); }
api.fetch();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "matching parameter in an enclosing catch",
			source: `var api = require("library");
try { throw {}; } catch (api) {
  try { throw {}; } catch (error) { var api = fallback; api.unrelated(); }
}
api.fetch();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "different catch parameter",
			source: `var api = require("library");
try { throw {}; } catch (error) { var api = fallback; }
api.unrelated();`,
			unused: 1,
		},
		{
			name: "var hoists into its own function",
			source: `var api = require("library");
function run() {
  try { throw {}; } catch (api) { var api = fallback; }
  api.unrelated();
}
api.fetch();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "nested function initializes its own var",
			source: `var api = require("library");
try { throw {}; } catch (api) {
  function run() { var api = require("library"); api.inner(); }
  api.unrelated();
}
api.fetch();`,
			counts: map[string]int{"fetch": 1, "inner": 1},
		},
		{
			name: "destructuring writes each name to its own binding",
			source: `var api = require("library"), other = require("library");
try { throw {}; } catch (api) { var { api, other } = fallback; }
api.fetch();
other.unrelated();`,
			counts: map[string]int{"fetch": 1},
			unused: 1,
		},
		{
			name: "loop writes to the catch parameter",
			source: `var api = require("library");
try { throw {}; } catch (api) { for (var api of values) { api.unrelated(); } }
api.fetch();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "require initializes the catch binding only",
			source: `try { throw {}; } catch (api) { var api = require("library"); api.fetch(); }
api.unrelated();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "catch and outer bindings retain distinct imports",
			source: `var api = require("library");
try { throw {}; } catch (api) { var api = require("local-library"); api.unrelated(); }
api.fetch();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "nested catch initializes the matching outer parameter",
			source: `try { throw {}; } catch (api) {
  try { throw {}; } catch (other) { var api = require("library"); }
  api.fetch();
}
api.unrelated();`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "nested catch can shadow an imported catch binding",
			source: `try { throw {}; } catch (api) {
  var api = require("library");
  try { throw {}; } catch (api) { var api = fallback; api.unrelated(); }
  api.fetch();
}`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "multiple catch writes are ambiguous",
			source: `try { throw {}; } catch (api) {
  var api = require("library");
  var api = fallback;
  api.unrelated();
}`,
			unused: 1,
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			usage := collectDependencyImportUsageFromSource(t, "library", test.source)
			if !maps.Equal(usage.Counts, test.counts) || len(usage.UnusedImports) != test.unused {
				t.Errorf("usage counts = %#v and unused imports = %d, want %#v and %d", usage.Counts, len(usage.UnusedImports), test.counts, test.unused)
			}
		})
	}
}
