'use strict';

const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const test = require('node:test');
const { Script } = require('node:vm');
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

test('regex data cannot hide subsequent ESLint configuration comments', () => {
  const pattern = 'const matcher = /[//' + 'nolint]/;';
  const disable = '/* eslint no-eval: 0 */';
  for (const path of ['sample.js', 'sample.ts']) {
    assert.deepEqual(scan(path, pattern), []);
    assert.deepEqual(scan(path, pattern + ' /* eslint no-eval: 2 */'), []);
    assert.deepEqual(scan(path, pattern + ' ' + disable).map(({ line }) => line), [1]);
    assert.deepEqual(scan(path, [pattern, disable].join('\n')).map(({ line }) => line), [2]);
  }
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
  const sonar = 'NO' + 'SONAR' + metadata + ';';
  const clang = 'NO' + 'LINT';
  const fixtures = [
    { file: 'block.go', lines: ['package sample', `/* recorded example: ${slash} */`, `var n = 0 /* ordinary comment */ ${slash}`], found: [3] },
    { file: 'block-sonar.go', lines: [
      'package sample',
      `/* explanation owner=@example; // ${sonar} */`,
      '/* opening prose',
      ` * explanation rationale=example; ${sonar}`,
      ' * ordinary NOSONARISH text',
      ' */',
      `const sample = "/* string data // ${sonar} */"`,
    ], found: [2, 4], metadata: true },
    { file: 'block-clang.cpp', lines: [
      `int fixture() { return 0; } /* explanation owner=@before; // ${clang}${metadata}; */`,
      '/* opening prose',
      ` * explanation rationale=before; ${clang}NEXTLINE(readability-identifier-length)${metadata};`,
      ` * ordinary ${clang}ISH prose`,
      ' */',
      `const auto raw = R"(/* string data ${clang}${metadata} */)";`,
    ], found: [1, 3], metadata: true },
    { file: 'template.js', lines: ['const value = 1;', 'const text = `literal ' + js, '${({value: (value ' + ts, ')}).value}`;'], found: [3], hold: true },
    { file: 'template.ts', lines: ['const value: number = 1;', 'const text = `outer ${`inner ${(', `value ${ts}`, ')}`}`;'], found: [3], hold: true },
    { file: 'binding.ts', lines: ['function await() { return 24; }', 'Object.defineProperty(await, "valueOf", { value: await });', `const perItem: number = +await / 3; ${ts}`], found: [3] },
    { file: 'regex.js', lines: ['const text = /[//' + 'no' + 'lint:]/;', `const re = /['"]+/; ${js}`, `if (re) /['"]/.test('text'); ${js}`, `if (re) {} /['"]/.test('text'); ${js}`, `const ratio = 1 / 2; ${js}`], found: [2, 3, 4, 5] },
    { file: 'function-regex.js', lines: [
      'function first() {}',
      `/[/*]/.test('text'); ${js}`,
      'async function second() {}',
      `/[/*]/.test('text'); ${js}`,
      'function* third() {}',
      `/[/*]/.test('text'); ${js}`,
      'export default function () {}',
      `/[/*]/.test('text'); ${js}`,
      'const end = "*/";',
      `const ratio = function value() {} / 2; ${js}`,
    ], found: [2, 4, 6, 8, 10] },
    { file: 'class-regex.js', lines: [
      'class First {}',
      `/[/*]/.test('text'); ${js}`,
      'class Second extends Library.Base {}',
      `/[/*]/.test('text'); ${js}`,
      'export default class {}',
      `/[/*]/.test('text'); ${js}`,
      'const end = "*/";',
      `const ratio = class Named {} / 2; ${js}`,
    ], found: [2, 4, 6, 8] },
    { file: 'operand-regex.js', lines: [
      'async function first() {',
      `await /[/*]/.test('text'); ${js}`,
      'const end = "*/";',
      '}',
      'function* second() {',
      `yield /[/*]/.test('text'); ${js}`,
      'const end = "*/";',
      '}',
    ], found: [2, 6] },
    { file: 'ordinary-division.js', lines: [`const ratio = 4 / 2; /* example: ${js} */`], found: [] },
    { file: 'keyword-properties.js', lines: [
      'const ratio = obj.return / 2; // note `',
      `const keep = true; ${js}`,
      'const label = `first`;',
      'const optional = obj?.return / 2; // note `',
      `const copied = [...items]; ${js}`,
      'const text = `second`;',
      'class Sample {',
      '#return = 4;',
      'value() {',
      'const privateRatio = this.#return / 2; // note `',
      `const another = true; ${js}`,
      'return `third`;',
      '}',
      '}',
    ], found: [2, 5, 11] },
    { file: 'keyword-regex.js', lines: [
      'function example() {',
      `return /[/*]/.test('text'); ${js}`,
      'const end = "*/";',
      '}',
    ], found: [2] },
    { file: 'assertion-division.ts', lines: [
      'const value: number | undefined = 4; const ratio = value! / 2; // note `',
      `const keep = true; ${js}`,
      'const text = `fixture`;',
    ], found: [2] },
    { file: 'html-like-comment.js', lines: [
      '<!-- /*',
      `const keep = true; ${js}`,
      'const end = "*/";',
    ], found: [2] },
    { file: 'literal-before-division.js', lines: [
      `const ratio = /[/*]//2; ${js}`,
      'const end = "*/";',
    ], found: [1] },
    { file: 'ruby-assigned-backticks.rb', lines: [
      'prefix = $`', hash, 'other = $`', 'value = ?`', hash, 'other = ?`',
      'if false; payload = `ordinary text', hash, 'literal end`; end', hash,
    ], found: [2, 5, 10] },
    { file: 'ruby-command-array.rb', lines: [
      'if false', '  commands = [`ordinary text ' + hash + '`]', 'end', hash,
    ], found: [4] },
    ...['payload=', 'payload= ', 'payload =', 'payload = '].map((assignment) => ({
      file: 'ruby-command-layout.rb', lines: [
        'if false; ' + assignment + '`ordinary text', hash, 'literal end`; end',
        'if false', '  ' + assignment + '`', hash, 'literal end`', 'end', hash,
      ], found: [9],
    })),
    { file: 'ruby-continued-setter-alias.rb', lines: [
      'class Example', '  alias', '    foo= `', '  value = 1 ' + hash,
      '  alias # name continues', '    # note', '    bar= `', '  value = 2 ' + hash, 'end',
    ], found: [4, 8] },
    { file: 'raw.go', lines: ['package sample', 'const a = `text ' + slash + '`', 'const b = `trailing\\` ' + slash], found: [3] },
    {
      file: 'percent.rb',
      lines: [
        'bits = 2',
        'shifted = 1 <<bits',
        'shifted = shifted<<bits',
        '@shifted = shifted << bits',
        'shifted = @shifted <<bits',
        `text = %q{marker ${hash} {nested}}`,
        `other = %q[ordinary] ${hash}`,
        `bare = %{marker ${hash}}`,
        `ratio = 9 %(2) ${hash}`,
      ],
      found: [7, 9],
    },
    { file: 'interpolated.rb', lines: ['text = %Q{data #{(', `  1 ${hash}`, ')} tail}'], found: [2], hold: true },
    { file: 'raw.cpp', lines: [`const auto s = u8R"tag(quote " ${slash})other" still raw)tag";`, `const auto t = R"(data)"; ${slash}`], found: [2] },
    { file: 'raw.rs', lines: [`const S: &str = r##"quote " ${slash} "# still raw"##;`, `const T: &str = r#"ordinary"#; ${slash}`], found: [2] },
    { file: 'carry.js', lines: ['class Example {', ' #value = 1;', ' display() {', ' this.#value; const text = `', ` ${js}`, '`; ' + js, ' return text;', ' }', '}'], found: [6] },
  ];
  for (const { file, lines, found, hold, metadata: checkMetadata } of fixtures) {
    const source = lines.join('\n') + '\n';
    const records = new Map();
    const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map((line) => `+${line}`)].join('\n');
    const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
    const github = { rest: { repos: { getContent: async () => ({ data }) } } };
    await tracker.scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: HEAD });
    assert.deepEqual([...records.values()].map(({ line }) => line), found, file);
    if (checkMetadata) {
      for (const { rationale, owner, remove_when: removeWhen } of records.values()) {
        assert.equal(rationale, 'verify fixture classification');
        assert.equal(owner, '@test-fixture');
        assert.equal(removeWhen, 'fixture ends');
      }
    }
    if (hold) {
      assert.throws(() => scan(file, source), (error) =>
        error.message.includes(`${file}:${found[0]}`) && error.message.includes('interpolation'));
    } else {
      assert.deepEqual(scan(file, source).map(({ line }) => line).sort((left, right) => left - right), found, file);
    }
  }
});

test('shell conditional regex text stays data and genuine comments retain exact tracking evidence', async () => {
  const tracker = require('./inline_suppression_tracker.js').testables;
  const { createHash } = require('node:crypto');
  const hash = '#' + 'no' + 'lint';
  const directive = `${hash} rationale=classify fixture; owner=@test-fixture; remove-when=fixture ends`;
  const fixtures = [
    ['build.bash', [`[[ "sun${hash}" =~ ((sun)|moon)${hash} ]]`, `[[ "sun${hash}" =~ (sun)${hash} ]];${directive}`], [2]],
    ['build.bash', [`[[ "sun${hash}" =~ (sun)\\`, `${hash} ]]`, `[[ "sun${hash}" =\\`, `~ (sun)${hash} ]]`], []],
    ['build.bash', ['[\\', `[ "sun${hash}" =~ (sun)${hash} ]\\`, `];${directive}`], [3]],
    ['build.bash', [`[[ "sun ${hash}" =~ (sun ${hash}) ]]`, `[[ "sun`, `${hash}" =~ (sun`, `${hash}) ]]`], []],
    ['build.bash', [`[[ sun =~ ([) ]]; : ${directive}`, `: ${directive}`], [1, 2]],
    ['build.bash', [`[[ "sun${hash}" =~ [[:alpha:]]+${hash} ]]`, `[[ ")${hash}" =~ []()]+${hash} ]]`, `[[ "]${hash}" =~ (\\])${hash} ]]`], []],
    ['build.bash', [`[[ "sun${hash}" =~ ("sun")${hash} && "moon${hash}" =~ (moon)${hash} ]]`, `[[ "sun moon${hash}" =~ (sun\\ moon)${hash} ]] ${directive}`], [2]],
    ['build.bash', [`value=sun`, `[[ "sun2${hash}" =~ ($(printf "%s" "\${value}")$((1+1)))${hash} ]]`, `[[ "sun${hash}" =~ ($(printf sun ${directive}`, `))${hash} ]]`], [3]],
    ['build.bash', [`[[ ( sun == sun )${directive}`, `]]`, `[[ ( sun != moon )${directive}`, `]]`, `[[ ( 1 -eq 1 )${directive}`, `]]`, `[[ ( -n '=~' )${directive}`, `]]`, `[[ ( -e . )${directive}`, `]]`], [1, 3, 5, 7, 9]],
    ['build.bash', [`printf '%s' [[ sun '=~' ']]'; (printf '%s' sun)${directive}`, `printf '%s' \\[\\[ 'sun' '=~' \\]\\]; (printf '%s' sun)${directive}`], [1, 2]],
    ['build.sh', ['#!/usr/bin/env bash', `[[ "sun${hash}" =~(sun)${hash} ]];${directive}`], [2]],
    ['build.zsh', [`[[ sun =~ ${directive}`, `(sun) ]]`, `[[ "sun${hash}" =~ (sun)${hash} || sun == moon ]]`], [1]],
    ['build.ksh', [`[[ "sun ${hash}" =~ sun[ ]${hash} ]]`, `[[ "sun${hash}" =~ (sun)${hash} ]];${directive}`], [2]],
    ['build.ksh', [`[[ '#' =~ [ ${hash}] ]]`, `[[ '#' =~ [ ${hash}] ]];${directive}`], [2]],
  ];
  for (const [file, lines, expected] of fixtures) {
    const source = `${lines.join('\n')}\n`;
    const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map((line) => `+${line}`)].join('\n');
    const records = new Map();
    const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
    const github = { rest: { repos: { getContent: async () => ({ data }) } } };
    await tracker.scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: HEAD });
    assert.deepEqual([...records.values()].map(({ line }) => line), expected, source);
    assert.deepEqual(scan(file, source).map(({ line }) => line), expected, source);
    for (const record of records.values()) {
      const content = lines[record.line - 1];
      assert.equal(record.content, content);
      assert.equal(record.fingerprint, createHash('sha256').update(`${file}\n${content}`).digest('hex'));
      assert.ok(record.source.endsWith(`/blob/${HEAD}/${file}#L${record.line}`));
      assert.deepEqual([record.rationale, record.owner, record.remove_when], ['classify fixture', '@test-fixture', 'fixture ends']);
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

test('function case comments in expanding heredocs retain the physical queue row', () => {
  const directive = '# shellcheck disable=SC2016';
  const source = ['cat <<DATA', '$(', 'choose() { case b in', 'a) :;;',
    'b) printf hello; ' + directive, ';;', 'esac; }', 'choose', ')', 'DATA', ''].join('\n');
  assert.deepEqual(scan('fixture.sh', source).map(({ line }) => line), [5]);
});

test('the queue holds split operators but accepts an ordinary continued input redirect', () => {
  const marker = '# shellcheck disable=SC2016';
  const continued = '\\';
  const source = ['cat <' + continued, '<OUT', "cat <<':'", 'OUT', 'printf ready; ' + marker, ':', ''].join('\n');
  assert.throws(() => scan('fixture.sh', source), /unsupported heredoc/);
  const ordinary = ['cat <' + continued, '/dev/null', "cat <<'DATA'", marker, 'DATA', ''].join('\n');
  assert.deepEqual(scan('fixture.sh', ordinary), []);
  const quoted = ["cat <<'DATA'", 'cat <' + continued, '<OUT', marker, 'DATA', ''].join('\n');
  assert.deepEqual(scan('fixture.sh', quoted), []);
});

test('the queue holds unsupported keyword functions in expanding heredocs', () => {
  const marker = '# shellcheck disable=SC2016';
  const body = '$(\nfunction render { case b in\na) :;;\nb) printf ready; ' + marker + '\n;;\nesac; }; render\n)\n';
  assert.throws(() => scan('fixture.sh', 'cat <<END\n' + body + 'END\n'), /unsupported heredoc/);
  assert.deepEqual(scan('fixture.sh', "cat <<'END'\n" + body + 'END\n'), []);
  const inlineClose = "cat <<END\n$(printf '%s' function)\nliteral; " + marker + "\nEND\n";
  assert.deepEqual(scan('fixture.sh', inlineClose), []);
});

test('a legacy arithmetic shift does not consume a following source row', () => {
  const marker = '# shellcheck disable=SC2016';
  const prior = ': $[3 << true ]\nprintf ready; ' + marker + '\ntrue\n';
  const realDocument = "cat <<'DATA'\n" + marker + "\nDATA\n";
  assert.deepEqual(scan('fixture.sh', prior + realDocument).map(({ line }) => line), [2]);
});

test('literal cat heredoc audit retains evidence after an ordinary local declaration', () => {
  const body = "cat <<'DATA'\nplain text\nDATA\n";
  const directive = '# shellcheck disable=SC2016';
  const audit = (source) => scan('fixture.sh', source.replace('plain text', directive)).map(({ line }) => line);
  const functionBody = "{ IFS= read -r value; printf 'local: %s\\n' \"$value\"; }\n";
  for (const declaration of ['cat() ', '  cat \t( ) ', 'function cat ']) {
    const source = declaration + functionBody + body;
    assert.equal(execFileSync('bash', ['--noprofile', '--norc'], {
      input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
    }), 'local: plain text\n');
    assert.deepEqual(audit(source), [3]);
  }
  assert.deepEqual(audit("# cat()\n" + body), []);
  assert.deepEqual(audit("note='\ncat()\n'\n" + body), []);
  assert.deepEqual(audit("cat <<'NOTE'\ncat()\nNOTE\n" + body), []);
  assert.deepEqual(audit("function catalog() { :; }\n" + body), []);
});

test('JavaScript hashbang text cannot start a block comment on the next line', () => {
  const directive = '// eslint' + '-disable-line no-eval';
  for (const end of ['\n', '\r\n', '\u2028\n', '\u2029\n']) {
    const source = '#!/usr/bin/env node /*' + end + 'eval("x"); ' + directive + '\nconst end = "*/";';
    assert.deepEqual(scan('fixture.js', source).map(({ line }) => line), [2]);
  }
  assert.deepEqual(scan('fixture.js', '#!/usr/bin/env node /*'), []);
});

test('HTML close comments preserve later JavaScript suppression rows', () => {
  const directive = '// eslint' + '-disable-line no-unused-vars';
  for (const beginning of ['', 'const prior = 0;\n \t', 'const prior = 0;\r\n \t',
    'const prior = 0;\r', 'const prior = 0;\u2028', 'const prior = 0;\u2029',
    '/* prefix */ ', '  /* first */ /* second */ ', 'const prior = 0; /* first\n */ ',
    'const prior = 0; /* first\n */ /* second */ ']) {
    const source = beginning + '--> /*\nconst keep = true; ' + directive + '\nconst end = "*/";';
    assert.doesNotThrow(() => new Script(source));
    const expectedLine = beginning.includes('\n') ? 3 : 2;
    assert.deepEqual(scan('fixture.js', source).map(({ line }) => line), [expectedLine]);
  }

  for (const trivia of ['', ' /* trivia */ ', ' /* trivia */ '.repeat(128)]) {
    const comparison = 'let x = 1; const positive = x' + trivia + '-->0;\nconst text = `literal\n' + directive +
      '\n`;\nconst keep = true; ' + directive;
    assert.doesNotThrow(() => new Script(comparison));
    assert.deepEqual(scan('fixture.js', comparison).map(({ line }) => line), [5]);
  }
});

test('shared header extension preserves C comments around possible C++ raw literals', () => {
  const sonar = 'NO' + 'SONAR';
  const marker = 'NO' + 'LINT';
  const cpp = [
    `const char *s = R"(quoted " /* explanation ${sonar} */ )";`,
    `const char *t = u8R"tag(quoted " /* explanation ${sonar} */ )tag";`,
    `int real; /* explanation ${sonar} */`,
  ].join('\n');
  const c = `#define R\nconst char *s = R"(prefix " /* ${marker} */ "suffix)";`;
  assert.deepEqual(scan('fixture.h', cpp).map(({ line }) => line), [3]);
  assert.deepEqual(scan('fixture.h', c).map(({ line }) => line), [2]);
  const embedded = `#define R\nconst char *s = R"(prefix " /* explanation " // ${marker} */ "suffix)";`;
  const dual = `#define R\nconst char *s = R"(prefix " // ${marker} )";\n;`;
  const spliced = c.replace('suffix', 'su\\\r\nffix').replace(')";', ')" "extra";');
  const multiline = `const char *s = R"tag(first\n/* explanation ${sonar} */\n)tag";\nint real; /* explanation ${sonar} */`;
  assert.deepEqual(scan('fixture.h', multiline).map(({ line }) => line), [4]);
  const trigraph = `#define R\nconst char *s = R"(prefix " /* explanation ${marker} */ "escaped ??/" still text)";`;
  const gnuSplice = embedded.replace('suffix', 'su\\ \t\nffix');
  for (const header of [embedded, dual, spliced, trigraph, gnuSplice]) {
    assert.deepEqual(scan('fixture.h', header).map(({ line }) => line), [2]);
  }
});

test('embedded native clang-tidy block directives keep their physical rows', () => {
  const clang = 'NO' + 'LINT';
  for (const path of ['example.c', 'example.cpp', 'example.hpp']) {
    const source = ['/* explanation', ` * note ${clang}BEGIN`, ` * note ${clang}END`,
      ` * note ${clang}NEXTLINE`, ` * note ${clang}ISH`, ` * note ${clang.toLowerCase()}`, ' */'].join('\n');
    assert.deepEqual(scan(path, source).map(({ line }) => line), [2, 3, 4], path);
  }
});

test('queue scanners keep the dialect of named shell files', (t) => {
  const tracker = require('./inline_suppression_tracker.js').testables;
  const layout = t.mock.method(tracker, 'scanShellHereDocuments');
  const markers = t.mock.method(tracker, 'scanFullFileMarkers');
  const source = '#!/bin/sh\ntime true; #no' + 'lint';
  for (const [path, dialectPath] of [
    ['build.zsh', 'build.zsh'], ['build.ksh', 'build.ksh'], ['build.bash', 'build.bash'],
    ['build.sh', 'build.sh'], ['.githooks/pre-commit', '.githooks/pre-commit.sh'],
  ]) {
    assert.deepEqual(scan(path, source).map(({ line }) => line), [2]);
    assert.equal(layout.mock.calls.at(-1).arguments[2], dialectPath);
    assert.equal(markers.mock.calls.at(-1).arguments[1], dialectPath);
  }
});

test('strict here-document audit retains real comments and executable or uncertain input', () => {
  const marker = '# no' + 'lint';
  const body = `raw; ${marker}`;
  assert.deepEqual(scan('data.sh', `cat <<E'N'D <<-OTHER\n${body}\nEND\n\t${body}\n\tOTHER\n`), []);
  assert.deepEqual(scan('data.sh', `cat <<END\n${body}\n$(\nprintf hello; ${marker}\n)\nEND\n: ${marker}\n`).map(({ line }) => line), [4, 7]);
  for (const opener of ["bash <<'END'", "cat <<'END' | sh", "consumer <<'END'"]) {
    assert.deepEqual(scan('data.sh', `${opener}\n${body}\nEND\n`).map(({ line }) => line), [2]);
  }
  assert.throws(() => scan('data.sh', `cat <<''\n${body}\n`), /unterminated/);
});

test('immutable-source audit applies here-document distinctions before reaching a conclusion', async () => {
  const marker = '#no' + 'lint';
  const literal = `cat <<-PAYLOAD\n\ttext; ${marker}\n\tPAYLOAD\n`;
  const ok = fixture({ 'build.sh': literal });
  const evidence = await verifySuppressions(ok.args);
  assert.equal(evidence.count, 0);
  assert.equal(evidence.filesScanned, 1);

  const command = `cat <<PAYLOAD\n$(\nprintf text; ${marker}\n)\nPAYLOAD\n`;
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': command }).args), /build\.sh:3/);

  const joinedCommand = 'cat <<PAYLOAD\n$\\\n(\nprintf text; ' + marker + '\n)\nPAYLOAD\n';
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': joinedCommand }).args), /build\.sh:4/);

  const joinedLiteral = 'cat <<PAYLOAD\nhello\\\nworld; ' + marker + '\nPAYLOAD\n';
  assert.equal((await verifySuppressions(fixture({ 'build.sh': joinedLiteral }).args)).count, 0);
});

test('nested cases in an unquoted here-document leave the outer arm executable', async () => {
  const marker = '#no' + 'lint';
  const body = '$(\ncase b in\na)\ncase b in\nb) :;;\nesac\n;;\n' +
    'b) printf hello; ' + marker + '\n;;\nesac\n)\n';
  const command = `cat <<END\n${body}END\n`;
  const literal = `cat <<'END'\n${body}END\n`;
  assert.deepEqual(scan('build.sh', command).map(({ line }) => line), [9]);
  assert.deepEqual(scan('build.sh', literal), []);
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': command }).args), /build\.sh:9/);
  assert.equal((await verifySuppressions(fixture({ 'build.sh': literal }).args)).count, 0);
});

test('the queue holds case fall-through comments and ambiguous extended patterns', async () => {
  const marker = '#no' + 'lint';
  const laterArm = `b) printf hello; ${marker}\n;;\nesac\n)\nEND\n`;
  const fallThrough = `cat <<END\n$(\ncase a in\na) : ;&\n${laterArm}`;
  assert.deepEqual(scan('build.sh', fallThrough).map(({ line }) => line), [5]);
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': fallThrough }).args), /build\.sh:5/);

  const extended = `shopt -s extglob\ncat <<END\n$(\ncase b in\n@(a|c)) :;;\n${laterArm}`;
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': extended }).args), /unsupported heredoc/);
  assert.deepEqual(scan('build.sh', extended.replace('cat <<END', "cat <<'END'")), []);

  for (const prefix of ['time', 'time -p']) {
    const timed = `cat <<END\n$(\n${prefix} case b in\na) :;;\n${laterArm}`;
    await assert.rejects(verifySuppressions(fixture({ 'build.sh': timed }).args), /unsupported heredoc/);
  }
  const timedCommand = `cat <<END\n$(\ntime printf hello; ${marker}\n)\nEND\n`;
  assert.deepEqual(scan('build.sh', timedCommand).map(({ line }) => line), [3]);
});

test('the queue holds expanding heredocs with unsupported process groups', async () => {
  const marker = '#no' + 'lint';
  const start = 'cat <<END\n$(\n';
  const pattern = 'case b in\na) :;;\n';
  const close = '\n;;\nesac\n)\n';
  const input = start + 'cat <(\n' + pattern + `b) printf hello; ${marker}` + close + ')\nEND\n';
  const output = start + 'printf hello > >(\n' + pattern + `b) cat; ${marker}` + close + 'wait\n)\nEND\n';
  for (const source of [input, output]) {
    await assert.rejects(verifySuppressions(fixture({ 'build.sh': source }).args), /unsupported heredoc/);
  }
  const supported = start + '(\n' + pattern + `b) printf hello; ${marker}` + close + ')\nEND\n';
  assert.deepEqual(scan('build.sh', supported).map(({ line }) => line), [6]);
  assert.deepEqual(scan('build.sh', 'cat <<END\nordinary <(data); ' + marker + '\nEND\n'), []);
});

test('a pending outer here-document does not hide a real comment inside an argument', async () => {
  const marker = '#no' + 'lint';
  const quoted = 'cat <<END "$(\nprintf /dev/null; ' + marker + '\n)"\ndata\nEND\n';
  const hold = /possible suppression in executable string interpolation in build\.sh/;
  assert.throws(() => scan('build.sh', quoted), hold);
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': quoted }).args), hold);

  const literal = `cat <<'LITERAL'\ntext; ${marker}\nLITERAL\n`;
  const source = 'cat <<END $(\nprintf /dev/null; ' + marker + '\n)\ndata\nEND\n' + literal;
  assert.deepEqual(scan('build.sh', source).map(({ line }) => line), [2]);
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': source }).args), /build\.sh:2/);
  assert.deepEqual(scan('build.sh', literal), []);

  const nested = `cat <<OUTER $(cat <<'INNER' >/dev/null\ninner\nINNER\nprintf /dev/null; ` +
    marker + '\n)\nouter\nOUTER\n';
  assert.deepEqual(scan('build.sh', nested).map(({ line }) => line), [4]);

  // The outer cat has an argument, so its body remains ambiguous to the queue.
  const ambiguous = source.replace('data\n', 'data; ' + marker + '\n');
  assert.deepEqual(scan('build.sh', ambiguous).map(({ line }) => line), [2, 4]);
});

test('the queue audits executable strings inside unquoted here-document expansions', async () => {
  const marker = '#no' + 'lint';
  const source = `cat <<END\n$(\nbash -c 'printf hello; ${marker}'\n)\nEND\n`;
  const hold = /suppression in executable interpreter string in build\.sh:3/;
  assert.throws(() => scan('build.sh', source), hold);
  await assert.rejects(verifySuppressions(fixture({ 'build.sh': source }).args), hold);
  const literal = source.replace('cat <<END', "cat <<'END'");
  assert.deepEqual(scan('build.sh', literal), []);
});

test('the queue retains joined comments and holds unsupported here-document delimiters', () => {
  const marker = '#no' + 'lint';
  const joined = ['cat <<END', '$(', 'printf hello; # explanation ' + '\\', marker, ')', 'END', ''].join('\n');
  assert.deepEqual(scan('build.sh', joined).map(({ line }) => line), [4]);

  const unsupported = "cat <<$'OUT'\ncat <<':'\nOUT\nprintf hello; " + marker + '\n:\n';
  assert.throws(() => scan('build.sh', unsupported), /unsupported heredoc/);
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
