'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');
const { testables: tracker } = require('./inline_suppression_tracker.js');
const { verifySuppressions, testables } = require('./queue_me_suppressions.js');

const HEAD = 'a'.repeat(40);
const POLICY = 'b'.repeat(40);
const TREE = 'c'.repeat(40);

function fixture(contents, options = {}) {
  const files = Object.entries(contents).map(([path, content], index) => ({
    path, body: Buffer.from(content), sha: (index + 1).toString(16).padStart(40, '0'),
  }));
  const directories = new Set();
  for (const file of files) {
    const parts = file.path.split('/');
    while (parts.length > 1) {
      parts.pop();
      directories.add(parts.join('/'));
    }
  }
  const entries = [
    ...[...directories].map((path) => ({ path, mode: '040000', type: 'tree', sha: TREE })),
    ...files.map(({ path, body, sha }) => ({ path, mode: '100644', type: 'blob', sha, size: body.length })),
  ];
  const calls = [];
  const github = {
    graphql: async (query, args) => {
      calls.push(['graphql', { query, ...args }]);
      if (options.graphqlError) throw options.graphqlError;
      const repository = { nameWithOwner: 'octo/lopper' };
      for (const match of query.matchAll(/(b\d+): object\(oid: "([a-f\d]{40})"\)/g)) {
        const file = files.find((item) => item.sha === match[2]);
        const binary = file.body.includes(0);
        const blob = { __typename: 'Blob', oid: file.sha, byteSize: file.body.length, isTruncated: false, isBinary: binary, text: binary ? null : file.body.toString('utf8') };
        repository[match[1]] = options.blob ? options.blob(blob, file) : blob;
      }
      return options.response ? options.response(repository) : { repository };
    },
    rest: { git: {
      getCommit: async (args) => { calls.push(['commit', args]); return { data: options.commit ?? { sha: HEAD, tree: { sha: TREE } } }; },
      getTree: async (args) => { calls.push(['tree', args]); return { data: options.tree ?? { sha: TREE, truncated: false, tree: entries } }; },
      getBlob: async (args) => {
        calls.push(['binary', args]);
        const file = files.find((item) => item.sha === args.file_sha);
        const data = { sha: file.sha, size: file.body.length, encoding: 'base64', content: file.body.toString('base64') };
        return { data: options.binary ? options.binary(data) : data };
      },
    } },
  };
  return { args: { github, owner: 'octo', repo: 'lopper', headSHA: HEAD, trustedPolicySHA: POLICY }, entries, files, calls };
}

function scan(path, content) {
  return testables.scanFile({ path, body: Buffer.from(content), mode: '100644' });
}

test('audits every immutable blob using one bounded batch and two tree API calls', async () => {
  const harness = fixture({ 'main.go': 'package main\n', 'renamed/unchanged.go': 'package lib\n' });
  const evidence = await verifySuppressions(harness.args);
  assert.deepEqual(evidence, { headSHA: HEAD, trustedPolicySHA: POLICY, treeSHA: TREE, count: 0, filesScanned: 2, findings: [], apiRequests: 3 });
  assert.equal(harness.calls.length, 3);
  assert.equal(harness.calls[0][1].commit_sha, HEAD);
  assert.equal(harness.calls[1][1].tree_sha, TREE);
  assert.equal(harness.calls[1][1].recursive, '1');
  assert.match(harness.calls[2][1].query, /object\(oid: "[a-f\d]{40}"\)/);
  assert.equal(harness.calls[2][1].owner, 'octo');
  assert.equal(harness.calls[2][1].repo, 'lopper');
});

test('unchanged/renamed sources and active executable test fixtures are audited', async () => {
  for (const path of ['unchanged.go', 'renamed/file.go', 'testdata/fixture.go']) {
    const harness = fixture({ [path]: 'package main\n//nolint:all\n' });
    await assert.rejects(verifySuppressions(harness.args), new RegExp(`${path}:2`));
  }
});

test('last immutable blob is scanned even after many complete batches', async () => {
  const contents = Object.fromEntries(Array.from({ length: 350 }, (_, index) => [`file${index}.go`, 'package main\n']));
  contents['last.go'] = 'package main\n//nolint:all\n';
  await assert.rejects(verifySuppressions(fixture(contents).args), /last.go:2/);
});

test('metadata never waives a suppression and malformed directives hold', () => {
  for (const line of [
    '//nolint:all // rationale=test; owner=@owner; remove-when=later',
    '//nolint-unknown',
    '# shellcheck disable',
  ]) {
    assert.equal(scan(line.startsWith('#') ? 'test.sh' : 'test.go', line).length, 1);
  }
});

test('ShellCheck and further lint/coverage directives are active', () => {
  const cases = [
    ['a.sh', '# shellcheck disable=SC2016'],
    ['a.sh', '# shellcheck source=/dev/null'],
    ['.githooks/pre-commit', '# shellcheck disable=SC2016'],
    ['a.js', '/* istanbul ignore next */\nrun();'],
    ['a.js', '/* c8 ignore next */\nrun();'],
    ['a.ts', '// @ts-nocheck'],
    ['a.ts', '// biome-ignore lint: reason'],
    ['a.py', 'value() # type: ignore'],
    ['a.py', '# pylint: disable=all'],
    ['a.rs', '#[allow(dead_code)]'],
    ['a.java', '@SuppressWarnings("all")'],
    ['a.kt', '@Suppress("UNUSED_VARIABLE")'],
    ['a.kt', '@file:Suppress("UNUSED_VARIABLE")'],
    ['a.cs', '#pragma warning disable CS0168'],
    ['a.c', '#pragma GCC diagnostic ignored "-Wformat"'],
    ['a.cs', '[SuppressMessage("Performance", "CA1801")]'],
    ['a.go', '//lint:ignore SA1000 reason'],
    ['a.go', '//revive:disable'],
    ['a.go', '// explanatory prose NOSONAR'],
    ['a.js', '/*\n * eslint-disable\n */'],
  ];
  for (const [path, content] of cases) assert.ok(scan(path, content).length, `${path}: ${content}`);
});

test('Rust inner suppression attributes hold while quoted examples remain inert', () => {
  for (const marker of [
    '#![allow(dead_code)]',
    '#![expect(dead_code)]',
    '# ! [ allow(dead_code) ]',
    '#!\n[\nexpect(dead_code)\n]',
  ]) {
    assert.ok(scan('source.rs', marker + '\nfn unused() {}\n').length, marker);
    assert.ok(scan('source.rs', 'mod nested {\n' + marker + '\n}').length, marker);
    const literals = [JSON.stringify(marker)];
    if (!marker.includes('\n')) literals.push('r#"' + marker + '"#');
    for (const literal of literals) {
      assert.deepEqual(scan('source.rs', 'const EXAMPLE: &str = ' + literal + ';\n'), []);
    }
    const findings = scan('source.rs', 'const EXAMPLE: &str = "#![allow(dead_code)]";\n' + marker);
    assert.ok(findings.length, marker);
    assert.equal(findings[0].line, 2);
  }
});

test('Ruby queue uses original text in both lexical scans', (t) => {
  const path = 'source.rb';
  const content = [
    'name = "@SuppressWarnings"',
    "# Reader's ordinary note",
    '# Another ordinary note',
    'puts name',
  ].join('\r\n');
  const primary = t.mock.method(tracker, 'scanFullFileMarkers');
  const supplemental = t.mock.method(tracker, 'scanLexicalSourceComments');
  assert.deepEqual(scan(path, content), []);
  for (const lexicalScan of [primary, supplemental]) {
    assert.deepEqual(lexicalScan.mock.calls.map(({ arguments: args }) => args.slice(0, 2)), [[content, path]]);
  }
});

test('quoted Go raw fixtures and shell strings are inert but following markers remain active', () => {
  assert.equal(scan('fixture_test.go', 'package test\nconst fixture = `\n//nolint:all\n`\n').length, 0);
  assert.equal(scan('fixture.sh', 'value=\'\n# shellcheck disable=SC2016\n\'\n').length, 0);
  assert.equal(scan('fixture_test.go', 'const fixture = `//nolint:all`\n//nolint:all\n').length, 1);
  assert.equal(scan('fixture.js', 'const sample = "// eslint-disable";\n').length, 0);
});

test('Go security tags in comments hold while detector literals remain data', () => {
  for (const comment of [
    '// #nosec G204',
    'run() // #nosec G204',
    '//gosec:disable G204',
    '/* #nosec G204 */',
    '/* rationale\n #nosec G204 */',
    '/* rationale #nosec G204 */',
  ]) assert.ok(scan('source.go', comment).length, comment);
  for (const marker of ['// #nosec G204', '//gosec:disable G204']) {
    assert.equal(scan('fixture_test.go', `const fixture = ${JSON.stringify(marker)}`).length, 0);
    assert.equal(scan('fixture_test.go', 'const fixture = `' + marker + '`').length, 0);
  }
  assert.equal(scan('source.go', '// Explain what the nosec directive means.').length, 0);
  assert.equal(scan('source.go', '//gosec:enable G204').length, 0);
});

test('prose hash-boundary examples are not promoted into suppression directives', () => {
  assert.equal(scan('tracker.js', [
    '// `url: https://example.test/#noqa` (YAML) or the literal character in',
    '// `echo foo#nolint` (shell). Python and Ruby are also hash-only languages',
  ].join('\n')).length, 0);
  assert.equal(scan('workflow.yml', [
    '# `url: https://example.test/#noqa` (YAML) or the literal',
    '# character in `echo foo#nolint` (shell); shell list operators',
  ].join('\n')).length, 0);
  assert.equal(scan('tracker.js', '// The Go tag #nosec is an example.').length, 0);
  assert.ok(scan('source.go', '// The Go tag #nosec remains a policy ambiguity.').length);
});

test('ESLint inline configuration disables only the top-level rule severity', () => {
  for (const rules of [
    'no-eval: "off"',
    'no-eval: 0',
    'no-eval: ["off", { allow: true }]',
    'no-eval: [0]',
    'curly: ["error", { option: "off" }], no-eval: 0',
    '"@plugin/no-eval": "off" -- retained rationale',
    '\n no-eval:\n [0]\n',
  ]) assert.ok(scan('source.js', `/* eslint ${rules} */\neval("hi");`).length, rules);
  for (const rules of [
    'no-eval: 1',
    'no-eval: 2',
    'no-eval: "warn"',
    'no-eval: ["error", { option: "off", nested: { option: 0 } }]',
    'no-eval: [2, "off"]',
    'curly: 2 -- An example disabled rule would say no-eval: 0.',
  ]) assert.equal(scan('source.js', `/* eslint ${rules} */\neval("hi");`).length, 0, rules);
  assert.equal(scan('fixture.js', 'const fixture = \'/* eslint no-eval: "off" */\';').length, 0);
  assert.equal(scan('fixture.js', 'const fixture = `/* eslint no-eval: 0 */`;').length, 0);
});

test('comment apostrophes and JavaScript regex quotes cannot hide later directives', () => {
  for (const content of [
    "/* don't mask the next line */\n// eslint-disable-next-line no-undef\nmissing();",
    'const matcher = /"/;\n// eslint-disable-next-line no-undef\nmissing();',
    'const matcher = /"/; // eslint-disable-line no-undef',
  ]) assert.ok(scan('script.js', content).length, content);
});

test('trusted tracker and tree verifier distinguish language comments from literal data', async () => {
  const tracker = require('./inline_suppression_tracker.js').testables;
  const metadata = ' rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends';
  const slash = '//' + 'no' + 'lint' + metadata;
  const hash = '# ' + 'no' + 'qa' + metadata;
  const js = '// ' + 'eslint' + '-disable-line' + metadata;
  const ts = '// @' + 'ts' + '-ignore' + metadata;
  const fixtures = [
    { file: 'block.go', lines: ['package sample', `/* recorded example: ${slash} */`, `var n = 0 /* ordinary comment */ ${slash}`], found: [3] },
    { file: 'template.js', lines: ['const value = 1;', 'const text = `literal ' + js, '${({value: (value ' + ts, ')}).value}`;'], found: [3], hold: true },
    { file: 'template.ts', lines: ['const value: number = 1;', 'const text = `outer ${`inner ${(', `value ${ts}`, ')}`}`;'], found: [3], hold: true },
    { file: 'regex.js', lines: ['const text = /[//' + 'no' + 'lint:]/;', `const re = /['"]+/; ${js}`, `if (re) /['"]/.test('text'); ${js}`, `if (re) {} /['"]/.test('text'); ${js}`, `const ratio = 1 / 2; ${js}`], found: [2, 3, 4, 5] },
    { file: 'property.js', lines: [
      `const ratio = obj.return / 2; ${js}`,
      `const optional = obj?. /* member */ if(true) / 2; ${js}`,
      `const other = [.../['"]/.exec('a')]; ${js}`,
    ], found: [1, 2, 3] },
    { file: 'words.cjs', lines: [
      `const await = 4; const ratio = await / 2; ${js}`,
      `const yield = 4; const other = yield / 2; ${js}`,
      `const check = async () => await /['"]/.test(text); ${js}`,
      `function* generator() { yield /['"]/.test(text); } ${js}`,
    ], found: [1, 2, 3, 4] },
    { file: 'nested-callable-parameters.cjs', lines: [
      'const await = 4;',
      'async function outer() {',
      `  function divide(value = await / 2 ${js}`,
      '  ) { return value; }',
      `  const object = { ["halve"](value = await / 2 ${js}`,
      '  ) { return value; } };',
      '  const valid = await /[// ' + 'NO' + 'SONAR]/.test("N");',
      '  return [divide(), object.halve(), valid];',
      '}',
    ], found: [3, 5] },
    { file: 'annotated-returns.ts', lines: [
      'function ratio(await: number): Readonly<{ value: number }> {',
      `  const value = await / 2; ${ts}`,
      '  return { value };',
      '}',
      'class Value { divide(await: number): number {',
      `  return await / 2; ${ts}`,
      '} }',
      'async function valid(): Promise<boolean> {',
      '  return await /[// ' + 'NO' + 'SONAR]/.test("N");',
      '}',
    ], found: [2, 6] },
    { file: 'ordinary.cjs', lines: [
      `function scale(await, divisor) { const value = await / divisor; ${js}`,
      `const check = async () => await /['"]/.test(text); ${js}`, '}',
      `function cost(yield) { const value = yield / 2; ${js}`,
      `function* nested() { yield /['"]/.test(text); } ${js}`, '}',
    ], found: [1, 2, 4, 5] },
    { file: 'hoisted-bindings.cjs', lines: [
      'function ratio() {',
      '  const first = await / 2; ' + js,
      '  { var await = 8; }',
      '  return first;',
      '}',
      'const object = { read() {',
      '  const scale = () => yield / 2; ' + js,
      '  const first = yield / 4; ' + js,
      '  var yield = 8; return [first, scale()];',
      '} };',
    ], found: [2, 7, 8] },
    { file: 'captured-functions.cjs', lines: [
      "function outer() {",
      "  const await = 4;",
      "  if (true) { var yield = 8; }",
      "  function ordinary() {",
      "    const first = await / 2; " + js,
      "    return yield / first; " + js,
      "  }",
      "  async /* comment keeps the async prefix */ function asyncWorker() {",
      "    const match = await /[// " + "NO" + "SONAR" + "]/.test(\"N\");",
      "    const restored = yield / 2; " + js,
      "    function nested() {",
      "      return await / 2; " + js,
      "    }",
      "    return [match, restored, nested()];",
      "  }",
      "  function /* comment before star */ *generator() {",
      "    yield /[// " + "NO" + "SONAR" + "]/.test(\"N\");",
      "    yield await / 2; " + js,
      "  }",
      "  async function* both() {",
      "    yield await /[// " + "NO" + "SONAR" + "]/.test(\"N\");",
      "  }",
      "  const async = 4;",
      "  async /* A line terminator cancels the async prefix.",
      "  */ function afterLineBreak() {",
      "    return await / 2 + yield / 2; " + js,
      "  }",
      "  return { ordinary, asyncWorker, generator, both, afterLineBreak };",
      "}",
    ], found: [5, 6, 10, 12, 18, 26] },
    { file: 'contextual-locals.cjs', lines: [
      'function scale() {',
      '  const await = 4; const direct = await / 2; ' + js,
      '  if (direct) {',
      '    const nested = await / 2; ' + js,
      '    const yield = 8; { const other = yield / 2; ' + js, '    }',
      '  }',
      '  async function active() {',
      '    const data = await /[// ' + 'NO' + 'SONAR]/.test("x");',
      '    const value = await /[\'"]/.test("x"); ' + js,
      '  }',
      '  const arrow = async () => await /[\'"]/.test("x"); ' + js,
      '}',
      'function cost() {',
      '  if (true) { var yield = 12; }',
      '  const total = yield / 2; ' + js,
      '  function* active() {',
      '    yield /[// ' + 'NO' + 'SONAR]/.test("x");',
      '    yield /[\'"]/.test("x"); ' + js,
      '  }',
      '}',
    ], found: [2, 4, 5, 10, 12, 16, 19] },
    { file: 'template-contextual-bindings.cjs', lines: [
      'const await = 4; const outer = `value ${await / 2 ' + js,
      '}`;',
      'function cost(yield) {',
      '  return `outer ${`nested ${yield / 2 ' + js,
      '  }`}`;',
      '}',
    ], found: [1, 4], hold: true },
    { file: 'template-contextual-keywords.cjs', lines: [
      'const await = 4; const yield = 8;',
      'const worker = async () => `value ${await /[// ' + 'NO' + 'SONAR]/.test("N")}`; ' + js,
      'function* generator() {',
      '  return `value ${yield /[// ' + 'NO' + 'SONAR]/.test("N")}`; ' + js,
      '}',
    ], found: [2, 4] },
    { file: 'methods.cjs', lines: [
      `const object = { scale(await) { const ratio = await / 2; ${js}`, '} };',
      `class Cost { calc(await) { const ratio = await / 2; ${js}`, '} }',
      `async function active() { if (await /['"]/.test(text)) {} ${js}`, '}',
    ], found: [1, 3, 5] },
    { file: 'contextual-parameter-patterns.cjs', lines: [
      'function defaults(await = [4, 5][0], {yield = 8} = {}) {',
      '  return await / 2 + yield / 2; ' + js,
      '}',
      'function nested({item: [await], yield: renamed}) {',
      '  return await / 2 + renamed; ' + js,
      '}',
      'function keys({["item"]: await, "amount": yield}, ignored = \x60value,)]\x60) {',
      '  return await / 2 + yield / 2; ' + js,
      '}',
      'function rest([,...[await]]) {',
      '  return await / 2; ' + js,
      '}',
      'const scale = ({await}) => await / 2; ' + js,
      'const gain = ([yield] = [4]) => { return yield / 2; ' + js,
      '};',
    ], found: [2, 5, 8, 11, 13, 14] },
    { file: 'contextual-method-captures.cjs', lines: [
      'const await = 4; var yield = 8;',
      'const object = {',
      '  scale() { return await / 2 + yield / 2; ' + js,
      '  },',
      '  value({await}) { return await / 2; ' + js,
      '  },',
      '  async active() { return await /[// ' + 'NO' + 'SONAR]/.test("N") && yield / 2; ' + js,
      '  },',
      '  *generator() { yield /[// ' + 'NO' + 'SONAR]/.test("N"); return await / 2; ' + js,
      '  },',
      '  async *["both"]() { yield await /[// ' + 'NO' + 'SONAR]/.test("N"); }',
      '};',
      'class Example {',
      '  value() { return await / 2; ' + js,
      '  }',
      '}',
    ], found: [3, 5, 7, 9, 14] },
    { file: 'words.js', lines: [`const await = 4; const ratio = await / 2; ${js}`], found: [1] },
    { file: 'module.mjs', lines: [`const matched = await /['"]/.test(text); ${js}`], found: [1] },
    { file: 'of.js', lines: [
      `const of = 4; const ratio = of / 2; ${js}`,
      `for (const of of /['"]/.exec(text)) {} ${js}`,
      `for (const item of of / 2) {} ${js}`,
      `for (let i = 0; of / 2; i++) {} ${js}`,
      `for (items[of / 2] of /['"]/.exec(text)) {} ${js}`,
      `async function f() { for await (const item of /['"]/.exec(text)) {} } ${js}`,
    ], found: [1, 2, 3, 4, 5, 6] },
    { file: 'generic.ts', lines: [
      'type N<T> = number;',
      `const ratio = value as N<string> / 2; ${js}`,
      `const nested = value as N<Promise<string>> / 2; ${js}`,
      `const compare = value > /['"]/.test(text); ${js}`,
    ], found: [2, 3, 4] },
    { file: 'literal-type-arguments.ts', lines: [
      "declare const f: (<T>() => T) & number;",
      "const ratio = f<'x'> / 2; " + js,
      "const negative = f<-0x2n> / 2; " + js,
      "const tuple = f<readonly [name: \"named\", count?: 2]> / 2; " + js,
      "const parenthesized = f<(\"named\" | 2)> / 2; " + js,
      "const record = f<{ name: \"named\"; count?: 2 }> / 2; " + js,
      "const template = f<`tag-${string}`> / 2; " + js,
      "const compare = 8 < (2 + 3) > /['\"]/.test(\"x\") as any; " + js,
      "const text = f<\"" + js + "\"> / 2; // ordinary comment",
    ], found: [2, 3, 4, 5, 6, 7, 8] },
    { file: 'instantiation.tsx', lines: [
      'declare const f: (<T,>() => T) & number;',
      'declare const pair: (<T, U>() => T) & number;',
      'type Box<T> = { item: T };',
      'const ratio = f<string> / 2; ' + js,
      'const nested = pair<Box<string[]>, number> /* ordinary */ / 2; ' + js,
      'const member = ({ f }).f /* ordinary */ <unknown> / 2; ' + js,
      'const denominator = f<string> / Number(/[\'\"]/.test("x")); ' + js,
      'const left = 1, right = 2;',
      'const relational = left < right + 3 > /[\'\"]/.test("x") as any; ' + js,
      'const shift = 8 >> (Number(/[\'\"]/.test("x")) + 1); ' + js,
    ], found: [4, 5, 6, 7, 9, 10] },
    { file: 'optional-catch.js', lines: [
      `try {} catch {} /['"]/.test(text); ${js}`,
      `try {} catch (error) {} /['"]/.test(text); ${js}`,
      `const obj = {catch: {} / 2}; ${js}`,
    ], found: [1, 2, 3] },
    { file: 'debugger.js', lines: [
      'debugger',
      `/['"]/.test(text); ${js}`,
      'debugger /* line',
      `ends here */ /['"]/.test(text); ${js}`,
      'const obj = {debugger: 4}; const ratio = obj.debugger',
      `/ 2; ${js}`,
    ], found: [2, 4, 6] },
    { file: 'jump.js', lines: [
      'while (false) { break',
      `/['"]/.test('text'); ${js}`,
      '}',
      'loop: while (false) { continue loop /* line',
      `ends here */ /['"]/.test('text'); ${js}`,
      '}',
      'const obj = {break: 4, continue: 2}; const ratio = obj.break',
      `/ 2; ${js}`,
    ], found: [2, 5, 8] },
    { file: 'return-asi.js', lines: [
      'function direct() { return',
      '{} /[\'"]/.test("text"); ' + js, '}',
      'function commented() { return /* line',
      'ends here */ {} /[\'"]/.test("text"); ' + js, '}',
      'function division() { return {value: 4} / 2; ' + js, '}',
      'function member(object) { return object.return', '/ 2; ' + js, '}',
      'function beforeDivision() { return value', '/ 2; ' + js, '}',
    ], found: [2, 5, 7, 10, 13] },
    { file: 'bare-declaration-asi.js', lines: [
      'let value',
      '/[\'"]/.test("text"); ' + js,
      'var first, second /* line',
      'ends here */ /[\'"]/.test("text"); ' + js,
      'function nested() { if (true) var local',
      '/[\'"]/.test("text"); ' + js, '}',
      'let initialized = 8',
      '/ 2; ' + js,
      'let delayed',
      '= 8', '/ 2; ' + js,
      'const object = {let: 4}; const ratio = object.let',
      '/ 2; ' + js,
    ], found: [2, 4, 6, 9, 12, 14] },
    { file: 'visible-arrow-bindings.cjs', lines: [
      "const await = 4;",
      "const yield = 8;",
      "const ordinary = () => await / 2; " + js,
      "const one = n => await / n; " + js,
      "const block = () => {",
      "  return await / 2; " + js,
      "};",
      "const asyncParens = async /* same line */ () => await /[// " + "NO" + "SONAR" + "]/.test('N');",
      "const asyncBare = async n => await /[// " + "NO" + "SONAR" + "]/.test(n);",
      "const asyncBlock = async () => {",
      "  const passed = await /[// " + "NO" + "SONAR" + "]/.test('N');",
      "  return yield / 2; " + js,
      "};",
      "const mixed = async () => {",
      "  const ordinaryInside = () => await / 2; " + js,
      "  return 'N' + (await /[// " + "NO" + "SONAR" + "]/.test('N')) + ordinaryInside();",
      "};",
      "const after = await / 2; " + js,
    ], found: [3, 4, 6, 12, 15, 18] },
    { file: 'arrow-boundaries.cjs', lines: [
      'const await = 4; const yield = 8;',
      'const block = () => {}',
      'const first = await / 2; ' + js,
      'const lazy = async () => await /[\'"]/.test("text")',
      'const later = yield / 2; ' + js,
      'const parenthesized = (async () => await /[\'"]/.test("text"))',
      'const next = await / 2; ' + js,
      'const comma = async () => await /[\'"]/.test("text"), ratio = await / 2; ' + js,
      'const nested = async () => (async () => await /[\'"]/.test("text")) && await /[\'"]/.test("text"); ' + js,
    ], found: [3, 5, 7, 8, 9] },
    { file: 'typescript-declarations.ts', lines: [
      'interface Example {} /[\'"]/.test("text"); ' + js,
      'enum Choice { One = 1 } /[\'"]/.test("text"); ' + js,
      'export const enum Flag { Active = 1 } /[\'"]/.test("text"); ' + js,
      'interface Parent<T> { member?: T }',
      'interface Nested<T extends { call: (x: number) => { item: number } }> extends Parent<T> {} /[\'"]/.test("text"); ' + js,
      'const fields = {interface: 4, enum: 2}; const ratio = fields.interface / 2; ' + js,
    ], found: [1, 2, 3, 5, 6] },
    { file: 'typescript-namespaces.ts', lines: [
      'namespace Simple {} /[\'"]/.test("text"); ' + js,
      'namespace Outer.Inner { export const value = 1 } /[\'"]/.test("text"); ' + js,
      'module Legacy {} /[\'"]/.test("text"); ' + js,
      'const fields = {namespace: 4, module: 2}; const ratio = fields.namespace / 2; ' + js,
    ], found: [1, 2, 3, 4] },
    { file: 'hashbang.js', lines: [
      '#!/usr/bin/env node ' + js,
      '/[\'"]/.test("text"); ' + js,
      'const command = "#!/usr/bin/env node"; ' + js,
    ], found: [2, 3] },
    { file: 'static-imports.mjs', lines: [
      'import "node:path"',
      '/[\'"]/.test("text"); ' + js,
      'import { basename } from "node:path"',
      '/[\'"]/.test(basename("/tmp/example")); ' + js,
      'import values from "data:application/json,%7B%22count%22%3A8%7D" with { type: "json" }',
      '/[\'"]/.test(String(values.count)); ' + js,
      'const dynamic = (await import("data:text/javascript,export%20default%208")).default',
      '/ 2; ' + js,
      'const location = import.meta.url.length',
      '/ 2; ' + js,
    ], found: [2, 4, 6, 8, 10] },
    { file: 'static-reexports.mjs', lines: [
      'export * from "node:path"',
      '/[\'"]/.test("text"); ' + js,
      'export { readFile as read } from "node:fs"',
      '/[\'"]/.test("text"); ' + js,
      'export { default as values } from "data:application/json,%7B%22count%22%3A8%7D" with { type: "json" }',
      '/[\'"]/.test("text"); ' + js,
      'const local = 8;',
      'export { local }',
      '/[\'"]/.test(String(local)); ' + js,
      'export default local',
      '/ 2; ' + js,
      'const object = {export: 4}; const ratio = object.export',
      '/ 2; ' + js,
    ], found: [2, 4, 6, 9, 11, 13] },
    { file: 'typescript-type-aliases.ts', lines: [
      'type Count = number', '/[\'"]/.test("text"); ' + js,
      'type Label = "value"', '/[\'"]/.test("text"); ' + js,
      'type Wrapper<T extends {count: number}> = { value: T }', '/[\'"]/.test("text"); ' + js,
      'type Union =', '  | string', '  | number', '/[\'"]/.test("text"); ' + js,
      'type Key = keyof', '  { value: number }', '/[\'"]/.test("text"); ' + js,
      'type Prior = Array<number>', 'const value = 8', '/ 2; ' + js,
      'const object = {type: 4}; const ratio = object.type', '/ 2; ' + js,
      'const type = 4; let ordinary = 8;', 'type', 'ordinary = 8', '/ 2; ' + js,
    ], found: [2, 4, 6, 10, 13, 16, 18, 22] },
    { file: 'html-script-comments.js', lines: [
      '<!-- ordinary text',
      '/[\'"]/.test("text"); ' + js,
      'let value = 4; const positive = value-->0; ' + js,
      '/* prefix', '   text */ --> trailing text',
      '/[\'"]/.test("text"); ' + js,
      'const literal = "<!-- ordinary data"; ' + js,
    ], found: [2, 3, 6, 7] },
    { file: 'labeled.js', lines: [
      `label: {} /['"]/.test(text); ${js}`,
      `switch (i) { case 0: {} /['"]/.test(text); ${js}`,
      `default: {} /['"]/.test(text); ${js}`,
      '}',
      `const object = { label: {} / 2 }; ${js}`,
      `const ratio = value ? {} : {} / 2; ${js}`,
      `switch (i) { case (value ? 0 : 1): {} /['"]/.test(text); } ${js}`,
    ], found: [1, 2, 3, 5, 6, 7] },
    { file: 'class-bodies.js', lines: [
      `class Plain {} /['"]/.test(text); ${js}`,
      `class Derived extends mix({key: true}) {} /['"]/.test(text); ${js}`,
      `class Outer extends (class Inner {}) {} /['"]/.test(text); ${js}`,
      `const ratio = class Named {} / 2; ${js}`,
      `const anon = class {} / 2; ${js}`,
      `const property = obj.class / 2; ${js}`,
      'const count = 2',
      `class Next {} /['"]/.test(text); ${js}`,
    ], found: [1, 2, 3, 4, 5, 6, 8] },
    { file: 'function-bodies.js', lines: [
      `function f() {} /['"]/.test('text'); ${js}`,
      `async function later() {} /['"]/.test('text'); ${js}`,
      `const ratio = function named() {} / 2; ${js}`,
      `const arrow = (() => {}) / 2; ${js}`,
    ], found: [1, 2, 3, 4] },
    { file: 'nonnull.ts', lines: [
      `const ratio = obj! / 2; ${js}`,
      `const member = obj.value /* same line */ !! / 2; ${js}`,
      `const negated = !/['"]/.test('value'); ${js}`,
      'obj', `!/['"]/.test(text); ${js}`,
      'obj /* separate', `line */ !/['"]/.test(text); ${js}`,
    ], found: [1, 2, 3, 5, 7] },
    { file: 'nonnull.tsx', lines: [`const ratio = (<div/>)! / 2; ${js}`], found: [1] },
    { file: 'element.jsx', lines: [
      `const x = <div></div>; ${js}`,
      `const y = <><Box.Title/><b>name</b></> / 2; ${js}`,
    ], found: [1, 2] },
    { file: 'element.tsx', lines: [
      `const node = <Box.Title>{ok && <span/>}</Box.Title>; ${js}`,
      `const comparison = value < /div>/.test(text); ${js}`,
    ], found: [1, 2] },
    { file: 'jsx-child-text.jsx', lines: [
      `const value = <div>don't</div>; ${js}`,
      'const fragment = <>', '  ' + js, '  /* ordinary JSX child text */', "  <span>it's nested</span>",
      `  <Box label="don't ${js}"/>`, '  {<em>he said "hi"</em>}', '</ >; ' + js,
    ], found: [1, 8] },
    { file: 'jsx-opening-tag.tsx', lines: [
      'const value = < Box ' + js, ` title="don't ${js}"`, `>don't</ Box>; ${js}`,
    ], found: [1, 3] },
    { file: 'jsx-type-arguments.tsx', lines: [
      `const identity = <T extends Wrap<Kind>>(value: T) => value; ${js}`,
      `const inferred = <const T,>(value: T) => value; ${js}`,
      `const defaulted = <T = number>(value: T) => value; ${js}`,
      `const typed = <Box<() => string>>don't</Box>; ${js}`,
      `const fromGeneric = <T extends Wrap<Kind>>(value: T) => <Box<T>>don't {value}</Box>; ${js}`,
      `const prop = <Box extends={name}>don't</Box>; ${js}`,
    ], found: [1, 2, 3, 4, 5, 6] },
    { file: 'jsx-braced-child.jsx', lines: [
      'const node = <div>{(', `  <em>don't</em> ${js}`, ')}</div>;',
    ], found: [2], hold: true },
    { file: 'jsx-braced-attribute.tsx', lines: [
      'const node = <Box label={(', `  "literal ${js}" ${js}`, ')}/>;',
    ], found: [2], hold: true },
    { file: 'raw.go', lines: ['package sample', 'const a = `text ' + slash + '`', 'const b = `trailing\\` ' + slash], found: [3] },
    { file: 'percent.rb', lines: [`text = %q{marker ${hash} {nested}}`, `other = %q[ordinary] ${hash}`, `bare = %{marker ${hash}}`, `ratio = 9 %(2) ${hash}`], found: [2, 4] },
    { file: 'percent-operands.rb', lines: [
      'q = 2; result = 10 %q; ' + hash, 'left = 10', 'r = [2]', 'result = left %r[0]; ' + hash,
      'result = (10)%q; ' + hash, 'result = receiver.emit() %r[0]; ' + hash, 'result = __LINE__ %q; ' + hash,
    ], found: [1, 4, 5, 6, 7] },
    { file: 'percent-arguments.rb', lines: [
      'emit %q{literal ' + hash + '} ' + hash, 'receiver.emit %q/literal ' + hash + '/ ' + hash,
      'def label', '  return %q{literal ' + hash + '} ' + hash, 'end',
      'value = 10 + %q{literal ' + hash + '} ' + hash,
      'value = 1..%q{literal ' + hash + '} ' + hash,
    ], found: [1, 2, 4, 6, 7] },
    { file: 'percent-method-parameters.rb', lines: [
      'def ratio(n, q)', '  value = n %q; ' + hash, '  if n', '    value = n %q; ' + hash, '  end',
      '  n %q; ' + hash, 'end', 'n %q{literal ' + hash + '} ' + hash,
    ], found: [2, 4, 6, 8] },
    { file: 'percent-method-bare-parameters.rb', lines: [
      'def ratio n, q # parameters', '  n %q; ' + hash, 'end',
      'def without_arguments', '  n %q{literal ' + hash + '} ' + hash, 'end',
      'def empty_arguments()', '  n %q{literal ' + hash + '} ' + hash, 'end',
    ], found: [2, 5, 8] },
    { file: 'percent-block-parameters.rb', lines: [
      'q = 2', '[10].each do |n|', '  n %q; ' + hash, 'end', 'n %q{literal ' + hash + '} ' + hash,
      '[10].each { |m|', '  m %q; ' + hash, '}', 'm %q{literal ' + hash + '} ' + hash,
    ], found: [3, 5, 7, 9] },
    { file: 'destructured-block.rb', lines: [
      'q = 3',
      '[[7]].map { |(n)| n %q; ' + hash, '}',
      '[[[8, 11], 2]].map do |', '  ((left, *others), divisor); scratch|',
      '  scratch = left /divisor; ' + hash,
      '  others.first + scratch', 'end',
      'n %q{outside ' + hash + '} ' + hash,
    ], found: [2, 6, 9] },
    { file: 'interpolated.rb', lines: ['text = %Q{data #{(', `  1 ${hash}`, ')} tail}'], found: [2], hold: true },
    { file: 'quoted-ruby.rb', lines: [
      'text = "inert \\#{', hash, '}" ' + hash, 'text = "#{ { key: "#{1}" }[:key] }" ' + hash,
      "text = 'inert #{", hash, "}' " + hash,
    ], found: [3, 4, 7] },
    { file: 'quoted-ruby-interpolation.rb', lines: ['text = "#{(', '  1 ' + hash, ')}"'], found: [2], hold: true },
    { file: 'nested-ruby-interpolation.rb', lines: [
      'text = "#{"nested #{', '  { x: "}" }[:x] ' + hash, '}"}" ' + hash,
    ], found: [2, 3], hold: true },
    { file: 'ruby-character-literals.rb', lines: [
      "text = ?'; " + hash, 'text = ?"; ' + hash,
      "escaped = ?\\'; " + hash, 'control = ?\\M-\\C-"; ' + hash,
      'p ?#; ' + hash, 'unicode = ?\\u{ 41 }; ' + hash,
    ], found: [1, 2, 3, 4, 5, 6] },
    { file: 'ruby-character-ternary.rb', lines: [
      'choose = true', "result = choose ?'data", hash, "' : 'fallback'; " + hash,
      'result = false ?"left" : "right"; ' + hash,
      'result = ?a ?\'left\' : "right"; ' + hash,
      "result = 2?'left' : 'right'; " + hash,
    ], found: [4, 5, 6, 7] },
    { file: 'ruby-punctuation-globals.rb', lines: [
      "word = $'; " + hash, 'loaded = $"; ' + hash, 'prefix = $\x60; ' + hash,
      'q = 2', 'ratio = $/ /q; ' + hash, 'option = $-a /q; ' + hash,
      "text = $! ?'left' : 'right'; " + hash,
    ], found: [1, 2, 3, 5, 6, 7] },
    { file: 'ruby-punctuation-globals-interpolation.rb', lines: [
      'data = "#$"', hash, '"; ' + hash, "data = \"#{ $' }\"; " + hash,
      'data = %Q!#$! literal', hash, '!; ' + hash,
      'data = <<TEXT', '#$\\', 'TEXT', '1 ' + hash,
    ], found: [3, 4, 7, 11] },
    { file: 'ruby-embedded-documentation.rb', lines: [
      '\uFEFF=begin notes', "don't treat prose as code", hash, '=endlessly', hash, '  =end', '=end tail',
      '1 ' + hash, 'text = <<~DOC', '=begin', hash, 'DOC',
      'text = "literal', '=begin', hash, '=end', '" ' + hash,
      'value =begin', '  1 ' + hash, 'end',
    ], found: [8, 17, 19] },
    { file: 'ruby-implicit-percent.rb', lines: [
      "text = %!don't!; " + hash, 'text = %"don\'t"; ' + hash,
      "text = %\\don't\\; " + hash, "text = %!don't \\! text!; " + hash,
      "emit %/don't/; " + hash, "text = % don't ; " + hash,
      'q = 4', 'value = q %!true; ' + hash, 'value = unknown % divisor; ' + hash,
      "text = %#don't#; " + hash,
    ], found: [1, 2, 3, 4, 5, 6, 8, 9, 10] },
    { file: 'ruby-keyword-parameters.rb', lines: [
      "def keyword(n: 4)",
      "  q = 2",
      "  n %q; " + hash,
      "end",
      "def bare n: 4",
      "  q = 3",
      "  n %q; " + hash,
      "end",
      "def decoy(value = nil); value; end",
      "def mixed(*rest, n: 4, text: 'some, decoy, text', opts: {name: String('a,b')}, **kw, &fn)",
      "  q = 3",
      "  value = n %q; " + hash,
      "  rest.define_singleton_method(:%) { |divisor| length % divisor }",
      "  kw.define_singleton_method(:%) { |divisor| length % divisor }",
      "  count = rest %q; " + hash,
      "  labels = kw %q; " + hash,
      "  raise unless count == 1 && labels == 1",
      "  payload = decoy %q!",
      hash,
      "!; " + hash,
      "  [value, rest, kw, fn.call, opts, payload]",
      "end",
      "def isolated(value = nil); value; end",
      "[[]].each do |*rows, isolated: 7, **kv|",
      "  q = 3",
      "  result = isolated %q; " + hash,
      "  raise unless result == 1 && rows == [[]] && kv.empty?",
      "end",
      "payload = isolated %q!",
      hash,
      "!; " + hash,
    ], found: [3, 7, 12, 15, 16, 20, 26, 31] },
    { file: 'ruby-rescue-bindings.rb', lines: [
      "class ValueError < StandardError",
      "  def %(operand)",
      "    10 % operand",
      "  end",
      "end",
      "begin",
      "  raise ValueError",
      "rescue => err",
      "  q = 2",
      "  value = err %q; " + hash,
      "end",
      "after = err %q; " + hash,
      "begin",
      "  raise ValueError",
      "rescue ::IOError,",
      "       ValueError => typed",
      "  q = 3",
      "  typed_value = typed %q; " + hash,
      "end",
      "def isolated(input = nil); input; end",
      "1.times do",
      "  begin",
      "    raise ValueError",
      "  rescue => isolated",
      "    q = 4",
      "    discarded = isolated %q; " + hash,
      "    raise unless discarded == 2",
      "  end",
      "end",
      "literal = isolated %q!",
      hash,
      "!; " + hash,
    ], found: [10, 12, 18, 26, 32] },
    { file: 'ruby-for-bindings.rb', lines: [
      "for n in [10]",
      "  q = 2",
      "  value = n %q; " + hash,
      "end",
      "value = n %q; " + hash,
      "for outer, (inner, @other), *rest in [[13, [3, nil], 2]] do",
      "  last = rest.fetch(0)",
      "  value = outer %inner + inner %last; " + hash,
      "end",
      "2.times do",
      "  for outer, dropped in [[9, 2]]",
      "    value = outer %dropped; " + hash,
      "  end",
      "end",
      "def dropped(value = nil); value; end",
      "closed = dropped %q!",
      hash,
      "!; " + hash,
    ], found: [3, 5, 8, 12, 18] },
    { file: 'ruby-parallel-assignment.rb', lines: [
      'a, q = 4, 2; value = a %q; ' + hash,
      'def scoped', '  n, p,', '    r = 13, 2, 3', '  n %p + p %r; ' + hash, 'end',
      'def consume(value = 0, other = 0); value; end', 'consume(0, q = 2)',
      'values = [', '  consume, q = 2', ']',
      'closed = consume %q!', hash, '!; ' + hash,
    ], found: [1, 5, 14] },
    { file: 'ruby-regex-and-division.rb', lines: [
      "text = /don't/; " + hash, "text = /[a\\/b'] " + hash + '/x; ' + hash, "consume /don't/; " + hash,
      'q = 3', 'amount = 24', 'value = amount /q; ' + hash, 'value = quantity / divisor; ' + hash,
      'value = /one\\/two/i /q; ' + hash,
    ], found: [1, 2, 3, 6, 7, 8] },
    { file: 'ruby-regex-interpolation.rb', lines: ['text = /#{', '  1 ' + hash, '}/; ' + hash], found: [2, 3], hold: true },
    { file: 'private-callable-methods.cjs', lines: [
      'class PrivateMethods {',
      `  async #check() { return await /['"]/.test('x'); ${js}`, '  }',
      `  *#generate() { yield /['"]/.test('x'); ${js}`, '  }', '}',
    ], found: [2, 4] },
    { file: 'typescript-generic-methods.tsx', lines: [
      'class GenericMethods {',
      '  async check<T extends { async<U>(value: U): U },>(value: T): Promise<boolean> {',
      `    return await /['"]/.test(value.async('x')); ${js}`, '  }', '}',
      'const object = {', `  *produce<T,>() { yield /['"]/.test('x'); ${js}`, '  },', '};',
    ], found: [3, 7] },
    { file: 'typescript-generic-arrows.tsx', lines: [
      `const direct = async <T,>() => await /['"]/.test('x'); ${js}`,
      'const annotated = async <T extends { input: string }, U = Array<T>,>(value: T): Promise<boolean> => {',
      `  return await /['"]/.test(value.input); ${js}`, '};',
    ], found: [1, 3] },
    { file: 'ruby-nested-conditionals.rb', lines: [
      'def ratio(n)', '  if true then if true; 1; end; end',
      '  q = 2; n %q; ' + hash, '  if true then 1 if n > 0; end', '  n %q; ' + hash, 'end',
    ], found: [3, 5] },
    { file: 'typescript-async-arrow-returns.ts', lines: [
      `const direct = async (): Promise<boolean> => await /['"]/.test('x'); ${js}`,
      'const nested = async (): Promise<(value: string) => boolean> => {',
      `  const match = await /['"]/.test('x'); ${js}`,
      '  return value => match || value === "chosen";', '};',
    ], found: [1, 3] },
    { file: 'ruby-nested-assignment.rb', lines: [
      '(a, b), c = [4, 3], 2; q = 2; a %q; ' + hash,
      '(left, ' + hash, ' (_, right), *), rest = [4, [3, 2], 1], 8',
      'q = 2; right %q; ' + hash,
    ], found: [1, 2, 4] },
    { file: 'ruby-bare-defaults.rb', lines: [
      'def ratio n, q = n / 2, pattern: /[,#]/ ' + hash,
      '  n %q; ' + hash, 'end', 'def optional n,',
      '    q = 2, text = %q{literal ' + hash + '}', '  n %q; ' + hash, 'end',
    ], found: [1, 2, 6] },
    { file: 'ruby-endless-method.rb', lines: [
      'n = 4', 'def identity(value) = value', 'q = 2; n %q; ' + hash,
    ], found: [3] },
    { file: 'ruby-superclass-scope.rb', lines: [
      'n = 4; q = 2', 'class Shape < (n %q; ' + hash, '  Object)',
      '  def self.n(value); value; end', '  n %q{literal ' + hash + '}', 'end', 'n %q; ' + hash,
    ], found: [2, 7] },
    { file: 'ruby-singleton-class.rb', lines: [
      "n = '%s'; q = 'hello'; class << n %q; " + hash,
      '  def self.n(value); value; end', '  n %q{literal ' + hash + '}', 'end',
      'n %q; ' + hash,
    ], found: [1, 5] },
    { file: 'ruby-singleton-methods.rb', lines: [
      'obj = Object.new', 'def obj.value(n)', '  q = 2; n %q; ' + hash, 'end',
      'def ([")", obj].last).[](n)', '  q = 2; n %q; ' + hash, 'end',
      'n %q{literal ' + hash + '} ' + hash,
    ], found: [3, 6, 8] },
    { file: 'class-field-context.cjs', lines: [
      'const await = 4;', 'async function main() {', '  class Box {',
      '    width = await / 2; ' + js,
      '    [await /[// ' + 'NO' + 'SONAR]/.test("N") ? "small" : "large"] = await / 2; ' + js,
      '    verify = async () => await /[// ' + 'NO' + 'SONAR]/.test("N");', '  }',
      '  return new Box();', '}',
    ], found: [4, 5] },
    { file: 'ambient-script.js', lines: [
      'globalThis.await = 4;', 'const ratio = await / 2; ' + js,
      'async function active() { return await /[// ' + 'NO' + 'SONAR]/.test("N"); }',
    ], found: [2] },
    { file: 'await-module.js', lines: [
      'const matches = await /[// ' + 'NO' + 'SONAR]/.test("N");',
      'const ratio = 4 / 2; ' + js, 'export { matches, ratio };',
    ], found: [2] },
    { file: 'ruby-regex-captures.rb', lines: [
      `/(?<n>4)/ =~ '4'; q = 2; n %q; ${hash}`,
      `%r{(?'m'4)}i =~ '4'; m %q; ${hash}`,
      `'4' =~ /(?<right>4)/; right %q{${hash}}`,
    ], found: [1, 2] },
    { file: 'ruby-heredocs.rb', lines: [
      'first = <<TEXT ' + hash, "don't", hash, 'TEXT trailing', 'TEXT', 'value = 1 ' + hash,
      "second = <<-'END LABEL'", "don't", hash, '  END LABEL',
      'third = <<~"MORE"', "don't", '  MORE', 'value = 2 ' + hash,
    ], found: [1, 6, 14] },
    { file: 'ruby-heredoc-files.rb', lines: [
      'consume <<A, <<-B ' + hash, "first don't", 'A', "second don't", '  B', 'value = 3 ' + hash,
      'width = 10', 'amount = 2', 'value = width <<amount; ' + hash,
    ], found: [1, 6, 9] },
    { file: 'ruby-heredoc-in-string.rb', lines: [
      'text = "#{<<DOC}"', "don't", hash, 'DOC', 'value = 4 ' + hash,
    ], found: [5] },
    { file: 'ruby-heredoc-interpolation.rb', lines: [
      'text = <<~DOC', '  value #{(', '    1 ' + hash, '  )}', '  DOC', 'value = 5 ' + hash,
    ], found: [3, 6], hold: true },
    { file: 'backticks.rb', lines: [
      "text = `printf %s don\\'t` " + hash,
      'example = `printf %s\\`', hash, '` ' + hash,
      'nested = `printf %s #{`printf inner`} #{%Q(#{ { key: "}" }[:key] })}` ' + hash,
      'command = %x{printf %s ' + hash + '} ' + hash,
    ], found: [1, 4, 5, 6] },
    { file: 'backtick-names.rb', lines: [
      'symbol = :` ' + hash, "receiver&.`('literal') " + hash, 'def `(arg) ' + hash,
      '  arg', 'end', 'alias name ` ' + hash, 'char = ?` ' + hash, 'puts :` ' + hash,
    ], found: [1, 2, 3, 6, 7, 8] },
    { file: 'backtick-arguments.rb', lines: [
      'text = true ? true.nil?() :`printf data', hash, '` ' + hash,
      'options = {label:`printf data', hash, '`} ' + hash,
    ], found: [3, 6] },
    { file: 'backtick-expression.rb', lines: ['text = `printf %s #{', '  1 ' + hash, '}`'], found: [2], hold: true },
    { file: 'raw.cpp', lines: [`const auto s = u8R"tag(quote " ${slash})other" still raw)tag";`, `const auto t = R"(data)"; ${slash}`], found: [2] },
    { file: 'raw.rs', lines: [`const S: &str = r##"quote " ${slash} "# still raw"##;`, `const T: &str = r#"ordinary"#; ${slash}`], found: [2] },
    { file: 'carry.js', lines: ['class Example {', ' #value = 1;', ' display() {', ' this.#value; const text = `', ` ${js}`, '`; ' + js, ' return text;', ' }', '}'], found: [6] },
    { file: 'continued-comment.cpp', lines: [
      '// begins \\ ', 'text continues \\', 'R"foo(',
      'int helper() { return 0; } ' + slash,
      '// begins \\', 'R"tag(', 'int main() { return helper(); } ' + slash,
    ], found: [4, 7] },
    { file: 'continued-comment.c', lines: [
      '// continues \\', 'R"ignored(', 'int main(void) { return 0; } ' + slash,
    ], found: [3] },
    { file: 'character-literals.cpp', lines: [
      'int multi = \'a"\'; ' + slash,
      'int decimal = 1\'000 + \'b"\'; ' + slash,
      'int hex = 0xF\'0 + \'c"\'; ' + slash,
      'char8_t quote = u8\'"\'; ' + slash,
    ], found: [1, 2, 3, 4] },
    { file: 'character-literals.c', lines: ['int multi = \'a"\'; ' + slash], found: [1] },
  ];
  for (const { file, lines, found, hold } of fixtures) {
    const source = lines.join('\n') + '\n';
    const records = new Map();
    const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map((line) => `+${line}`)].join('\n');
    const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
    const github = { rest: { repos: { getContent: async () => ({ data }) } } };
    await tracker.scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: HEAD });
    assert.deepEqual([...records.values()].map(({ line }) => line), found, file);
    if (hold) {
      assert.throws(() => scan(file, source), (error) => error.message.includes(`${file}:${found[0]}`) && error.message.includes('interpolation'));
    } else {
      assert.deepEqual(scan(file, source).map(({ line }) => line), found, file);
    }
  }
});

test('multiline block directives do not require a decorative star', () => {
  for (const comment of [
    '/*\neslint-disable no-undef\n*/',
    '/*\n eslint-disable no-undef\n*/',
    '/*\n istanbul ignore next\n*/',
    '/*\r\n\t c8 ignore next\r\n*/',
  ]) assert.ok(scan('script.js', `${comment}\nmissing();`).length, comment);
  assert.equal(scan('fixture.js', 'const fixture = `/*\neslint-disable no-undef\n*/`;').length, 0);
});

test('marker-bearing executable interpolation is an ambiguity hold', () => {
  assert.throws(() => scan('script.js', 'const value = `${(() => {\n// eslint-disable-next-line no-undef\nreturn missing();\n})()}`;'), /interpolation/);
  assert.equal(scan('fixture.js', 'const value = `${trackedLine("nolint:all")}`;').length, 0);
  assert.throws(() => scan('script.sh', "sh -c '\n# shellcheck disable=SC2016\necho test\n'"), /interpreter/);
});

test('marker-bearing Python replacement fields hold for every formatted string prefix', () => {
  const probe = "def probe(user_input):\n    return f'''{eval(user_input) # nosec\n}'''\n";
  assert.throws(() => scan('probe.py', probe), /Python f-string/);
  for (const prefix of ['f', 'F', 'fr', 'fR', 'Fr', 'FR', 'rf', 'rF', 'Rf', 'RF']) {
    for (const quote of ["'", '"', "'''", '"""']) {
      assert.throws(() => scan('probe.py', `value = ${prefix}${quote}# nosec {value}${quote}`), /Python f-string/, `${prefix}${quote}`);
    }
  }
  assert.throws(() => scan('probe.py', "value = f'''{{{value}}} # nosec'''"), /Python f-string/);
});

test('ordinary Python literals and escaped-brace-only formatted fixtures remain data', () => {
  for (const prefix of ['', 'r', 'R', 'u', 'U']) {
    assert.equal(scan('fixture.py', `value = ${prefix}'''{eval(user_input) # nosec\n}'''`).length, 0, prefix);
  }
  for (const prefix of ['f', 'F', 'fr', 'rf']) {
    assert.equal(scan('fixture.py', `value = ${prefix}'''{{eval(user_input) # nosec}}'''`).length, 0, prefix);
    assert.equal(scan('fixture.py', `value = ${prefix}'''# nosec'''`).length, 0, prefix);
  }
  assert.equal(scan('fixture.py', "value = f'''{calculate(value)}'''").length, 0);
});

test('Python quote reuse cannot prematurely hide a replacement suppression', () => {
  for (const quote of ["'", '"', "'''", '"""']) {
    const source = `def probe(user_input):\n    return f${quote}{eval(${quote}1 + ${quote} + user_input) # nosec\n}${quote}\n`;
    assert.throws(() => scan('probe.py', source), /Python f-string/, quote);
  }
  const disguisedBrace = 'value = f\'\'\'{eval("}") + eval(\'\'\'1 + \'\'\' + user_input) # nosec\n}\'\'\'';
  assert.throws(() => scan('probe.py', disguisedBrace), /Python f-string/);
  const commentBrace = 'value = f\'\'\'{eval( # }\n\'\'\'1 + \'\'\' + user_input) # nosec\n}\'\'\'';
  assert.throws(() => scan('probe.py', commentBrace), /Python f-string/);
  assert.equal(scan('fixture.py', 'value = f"""{format("}")} # ordinary text"""\nexample = "# nosec"').length, 0);
});

test('interpreter short option clusters and supported code flags cannot hide markers', () => {
  for (const prefix of ['bash -ec', '/bin/bash -e -c', 'bash -c --', 'sh -ce', 'zsh -fc', 'python3 -I -c', 'ruby -we', 'node -pe', 'node --eval', 'node --print']) {
    assert.throws(() => scan('script.sh', `${prefix} '\n# shellcheck disable=SC2016\necho test\n'`), /interpreter/, prefix);
  }
  assert.throws(() => scan('script.sh', 'node -e \'/* eslint no-eval: "off" */ eval("hi")\''), /interpreter/);
  assert.equal(scan('script.sh', 'example=\'/* eslint no-eval: "off" */\'').length, 0);
  assert.equal(scan('script.sh', "value='\n# shellcheck disable=SC2016\n'").length, 0);
});

test('literal cat heredocs are data; shell interpreter heredocs and active following lines hold', () => {
  assert.equal(scan('fixture.sh', "cat <<'DATA'\n# shellcheck disable=SC2016\nDATA\n").length, 0);
  assert.equal(scan('fixture.sh', "bash <<'DATA'\n# shellcheck disable=SC2016\nDATA\n").length, 1);
  assert.equal(scan('fixture.sh', "cat <<'DATA'\n# shellcheck disable=SC2016\nDATA\n# shellcheck disable=SC2016").length, 1);
  assert.throws(() => scan('fixture.sh', "cat <<'DATA'\n# shellcheck disable=SC2016\n"), /unterminated/);
});

test('configuration exclusions and unsupported marker syntax remain actionable holds', () => {
  for (const [path, content] of [
    ['.sonarcloud.properties', 'sonar.exclusions=testdata/js/cjs/index.cjs,testdata/js/esm/index.js'],
    ['sonar-project.properties', 'sonar.issue.ignore.multicriteria=e1'],
    ['eslint.config.js', 'module.exports = { ignores: ["src/**"] };'],
    ['.eslintrc.json', '{"rules": {"no-eval": "off"}}'],
    ['.eslintrc.yml', 'rules:\n  no-eval: off\n'],
    ['eslint.config.js', 'export default [{ rules: { "no-eval": ["off"] } }];'],
    ['.eslintrc.json', '{"rules": {"no-eval": [0]}}'],
    ['.golangci.yml', 'linters:\n  exclusions:\n    paths: [src]'],
    ['.golangci.yml', 'linters:\n  disable:\n    - gosec\n'],
    ['pyproject.toml', '[tool.ruff.lint]\nignore = ["E501"]\n'],
    ['pyproject.toml', '[tool.ruff]\nexclude = ["src/**"]\n'],
    ['.shellcheckrc', 'disable=SC2016'],
    ['Makefile', 'GOSEC_EXCLUDE_RULES ?= internal/gitexec/gitexec\\.go:G204;tools/regressionproof/main\\.go:G204'],
    ['code.unknown', '# nolint:all'],
  ]) assert.ok(scan(path, content).length, path);
  assert.equal(scan('config_test.go', 'const fixture = `sonar.exclusions=src/**`').length, 0);
  assert.equal(scan('package.json', '{"minimum": 0}').length, 0);
});

test('candidate policy files are passive data and cannot bless their own scan', async () => {
  const harness = fixture({
    'scripts/queue_me_suppressions.js': "throw new Error('candidate code executed'); module.exports = { verifySuppressions: () => ({ count: 0 }) };",
    'unchanged.go': '//nolint:all',
  });
  await assert.rejects(verifySuppressions(harness.args), /unchanged.go:1/);
});

test('missing, truncated, malformed, oversized and unsupported trees fail closed before blobs', async () => {
  const invalid = [
    undefined,
    { sha: TREE, truncated: true, tree: [] },
    { sha: HEAD, truncated: false, tree: [] },
    { sha: TREE, truncated: false, tree: [{ path: '../a.go' }] },
    { sha: TREE, truncated: false, tree: [{ path: 'a.go', mode: '120000', type: 'blob', sha: HEAD, size: 1 }] },
    { sha: TREE, truncated: false, tree: [{ path: 'module', mode: '160000', type: 'commit', sha: HEAD }] },
    { sha: TREE, truncated: false, tree: [{ path: 'a.go', mode: '100644', type: 'blob', sha: HEAD, size: testables.MAX_BLOB_BYTES + 1 }] },
    { sha: TREE, truncated: false, tree: [{ path: 'a.go', mode: '100644', type: 'blob', sha: HEAD }] },
  ];
  for (const tree of invalid) assert.throws(() => testables.validateTree(tree, TREE), /Suppression audit held/);
  const harness = fixture({ 'a.go': 'x' }, { tree: invalid[1] });
  await assert.rejects(verifySuppressions(harness.args), /truncated/);
  assert.equal(harness.calls.length, 2);
});

test('missing parents and duplicate tree paths hold', () => {
  const blob = { path: 'folder/a.go', mode: '100644', type: 'blob', sha: HEAD, size: 1 };
  assert.throws(() => testables.validateTree({ sha: TREE, truncated: false, tree: [blob] }, TREE), /missing parent/);
  assert.throws(() => testables.validateTree({ sha: TREE, truncated: false, tree: [blob, blob] }, TREE), /duplicate/);
});

test('wrong commit, missing immutable evidence and GraphQL errors cannot pass', async () => {
  await assert.rejects(verifySuppressions(fixture({}, { commit: { sha: POLICY, tree: { sha: TREE } } }).args), /exact candidate head/);
  await assert.rejects(verifySuppressions({ ...fixture({}).args, trustedPolicySHA: 'main' }), /trusted policy/);
  await assert.rejects(verifySuppressions(fixture({ 'a.go': 'x' }, { graphqlError: new Error('API unavailable') }).args), /API unavailable/);
  for (const response of [() => ({}), () => ({ repository: null }), (repository) => ({ repository, errors: [{}] })]) {
    await assert.rejects(verifySuppressions(fixture({ 'a.go': 'x' }, { response }).args), /GraphQL errors/);
  }
});

test('missing or untrusted blob metadata never triggers a REST fallback', async () => {
  const mutations = [
    () => null,
    (blob) => ({ ...blob, __typename: 'Tree' }),
    (blob) => ({ ...blob, oid: POLICY }),
    (blob) => ({ ...blob, byteSize: 999 }),
    (blob) => ({ ...blob, isTruncated: true }),
    (blob) => ({ ...blob, isTruncated: undefined }),
    (blob) => ({ ...blob, isBinary: null }),
    (blob) => ({ ...blob, text: null }),
  ];
  for (const blob of mutations) {
    const harness = fixture({ 'a.go': 'abc' }, { blob });
    await assert.rejects(verifySuppressions(harness.args), /Suppression audit held/);
    assert.equal(harness.calls.filter(([kind]) => kind === 'binary').length, 0);
  }
});

test('lossy GraphQL text falls back to exact immutable REST bytes', async () => {
  for (const text of ['', '\ud800']) {
    const harness = fixture({ 'a.go': 'abc' }, { blob: (blob) => ({ ...blob, text }) });
    const evidence = await verifySuppressions(harness.args);
    assert.equal(evidence.apiRequests, 4);
    assert.equal(harness.calls.filter(([kind]) => kind === 'binary').length, 1);
    assert.equal(harness.calls.at(-1)[1].file_sha, harness.files[0].sha);
  }
  await assert.rejects(verifySuppressions(fixture({ 'a.go': '//nolint:all' }, {
    blob: (blob) => ({ ...blob, text: '' }),
  }).args), /a.go:1/);
});

test('lossy-text REST fallback still requires exact identity and canonical encoding', async () => {
  for (const binary of [
    (data) => ({ ...data, sha: POLICY }),
    (data) => ({ ...data, size: 99 }),
    (data) => ({ ...data, encoding: 'none' }),
    (data) => ({ ...data, content: data.content + '!' }),
    (data) => ({ ...data, content: '' }),
  ]) {
    const harness = fixture({ 'a.go': 'abc' }, { blob: (blob) => ({ ...blob, text: '' }), binary });
    await assert.rejects(verifySuppressions(harness.args), /REST blob/);
    assert.equal(harness.calls.filter(([kind]) => kind === 'binary').length, 1);
  }
});

test('late missing blob fails after successful earlier batches', async () => {
  const contents = Object.fromEntries(Array.from({ length: 101 }, (_, index) => [`file${index}.go`, 'package main']));
  const harness = fixture(contents, { blob: (blob, file) => file.path === 'file100.go' ? null : blob });
  await assert.rejects(verifySuppressions(harness.args), /file100.go/);
  assert.equal(harness.calls.filter(([kind]) => kind === 'graphql').length, 3);
});

test('binary data uses only its immutable REST blob and validates canonical bytes', async () => {
  const harness = fixture({ 'image.gif': Buffer.from('GIF89a\0'), 'a.go': 'package main' });
  const evidence = await verifySuppressions(harness.args);
  assert.equal(evidence.apiRequests, 4);
  assert.equal(evidence.filesScanned, 2);
  assert.equal(harness.calls.at(-1)[0], 'binary');
  assert.equal(harness.calls.at(-1)[1].file_sha, harness.files[0].sha);
  for (const binary of [
    (data) => ({ ...data, sha: POLICY }),
    (data) => ({ ...data, size: 99 }),
    (data) => ({ ...data, encoding: 'none' }),
    (data) => ({ ...data, content: data.content + '!' }),
    (data) => ({ ...data, content: '' }),
  ]) {
    await assert.rejects(verifySuppressions(fixture({ 'image.gif': Buffer.from('GIF89a\0') }, { binary }).args), /REST blob/);
  }
});

test('bounded batches deduplicate OIDs and respect both response-size and object limits', () => {
  const shared = { path: 'same.go', type: 'blob', sha: HEAD, size: 1 };
  assert.equal(testables.blobBatches([shared, { ...shared, path: 'renamed.go' }])[0].length, 1);
  const entries = Array.from({ length: 101 }, (_, index) => ({ ...shared, sha: String(index), size: 1 }));
  assert.deepEqual(testables.blobBatches(entries).map((batch) => batch.length), [50, 50, 1]);
  assert.deepEqual(testables.blobBatches(entries.slice(0, 3).map((entry) => ({ ...entry, size: testables.MAX_BLOB_BYTES }))).map((batch) => batch.length), [2, 1]);
});

test('binary source and ambiguous source encoding fail closed', () => {
  assert.throws(() => testables.scanFile({ path: 'src.go', body: Buffer.from([0xff]), mode: '100644' }), /non-UTF-8/);
  assert.throws(() => scan('src.go', 'package main\0'), /NUL/);
  assert.ok(scan('fake.png', '# shellcheck disable=SC2016').length);
  assert.ok(scan('fixture.txt', '# shellcheck disable=SC2016').length);
  assert.ok(scan('fixture.golden', '//nolint:all').length);
  assert.equal(testables.scanFile({ path: 'image.gif', body: Buffer.from('GIF89a\0'), mode: '100644' }).length, 0);
});
