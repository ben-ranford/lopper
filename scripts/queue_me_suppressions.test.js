'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');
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

async function trackedFixtureLines(tracker, file, lines) {
  const source = lines.join('\n') + '\n';
  const records = new Map();
  const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map((line) => `+${line}`)].join('\n');
  const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
  const github = { rest: { repos: { getContent: async () => ({ data }) } } };
  await tracker.scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: HEAD });
  return [...records.values()].map(({ line }) => line);
}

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
    {
      file: 'ruby-case-pattern.rb',
      lines: [
        'q = 3',
        'case {key: [4, 2], pinned: 3, captured: 8}',
        'in {key: [value, *tail], pinned: ^q, captured:} if value %q == 1',
        `  ratio = captured %q; ${hash}`,
        '  text = %q{', hash, '  }',
        'end',
      ],
      found: [4],
    },
    {
      file: 'ruby-rightward-pattern.rb',
      lines: [
        'q = 3',
        '{result: [4, 2], extra: 5} => {result: [number => alias_value, *remaining], **rest}',
        'remaining.define_singleton_method(:%) { |divisor| size % divisor }',
        'rest.define_singleton_method(:%) { |divisor| size % divisor }',
        `ratio = alias_value %q; ${hash}`,
        'text = %q{', hash, '}',
        `ratio = remaining %q; ${hash}`,
        'text = %q{', hash, '}',
        `ratio = rest %q; ${hash}`,
        'text = %q{', hash, '}',
        'matched = ([7] in [predicate])',
        `ratio = predicate %q; ${hash}`,
        'text = %q{', hash, '}',
      ],
      found: [5, 9, 13, 18],
    },
    {
      file: 'ruby-pattern-scopes.rb',
      lines: [
        'def probe',
        '  q = 3',
        '  [4] => [n]',
        '  status = case n',
        '  when 4 then true',
        '  end',
        `  ratio = n %q; ${hash}`,
        '  text = %q{', hash, '  }',
        'end',
        '[4].each { |item|',
        '  [item] => [local]',
        '  q = 3',
        `  ratio = local %q; ${hash}`,
        '  text = %q{', hash, '  }',
        '}',
      ],
      found: [7, 15],
    },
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

test('Ruby pattern binding across conditions, arguments and scopes', async (t) => {
  const tracker = require('./inline_suppression_tracker.js').testables;
  const metadata = ' rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends';
  const hash = '# ' + 'no' + 'qa' + metadata;
  const fixtures = [
    { file: 'ruby-pattern-bindings.rb', lines: [
      'q = 3;',
      'case {key: [4, 2], pinned: 3, captured: 8}',
      'in {key: [value, *tail], pinned: ^q, captured:} => whole if value %q == 1',
      '  ratio = value %q; ' + hash,
      '  ratio = captured %q; ' + hash,
      'end',
      'ratio = value %q; ' + hash,
      '{result: [4, 2], extra: 5} => {result: [number, *remaining], **rest}',
      'ratio = number %q; ' + hash,
      'other = ([7] in [predicate]);',
      'ratio = predicate %q; ' + hash,
    ], found: [4, 5, 7, 9, 11] },
    { file: 'ruby-pattern-key-and-rocket.rb', lines: [
      'def decoy(input = nil); input; end',
      'def key(input = nil); input; end',
      'def accept(input); input; end; q = 3',
      'case {key: 7}',
      'in {key: bound};',
      '  ratio = bound %q; ' + hash,
      'end',
      'data = {:name => decoy, :message => (decoy %q!',
      hash,
      '!)}; ' + hash,
      'accept(:name => decoy);',
      'accept :name => decoy; accept [4] => [decoy];',
      'result = self.accept :name => decoy;',
      'text = decoy %q!',
      hash,
      '!; ' + hash,
      'text = key %q!',
      hash,
      '!; ' + hash,
    ], found: [6, 10, 16, 19] },
    { file: 'ruby-command-hash-conditions.rb', lines: [
      'def decoy(text = nil); text; end',
      'def accept(input); input; end',
      'if accept :name => decoy; end',
      'unless accept :name => decoy; end',
      'if false; elsif accept :name => decoy; end',
      'while accept :name => decoy; break; end',
      'until accept :name => decoy; break; end',
      'case accept :name => decoy; when 0; end',
      'nil if not accept :name => decoy;',
      'if true then accept :name => decoy end',
      'if false; else accept :name => decoy; end',
      'if \\',
      '  accept :name => decoy; end',
      'text = decoy %q!',
      hash,
      '!; ' + hash,
      'if accept :name => decoy then 4 end => bound',
      'q = 3; ratio = bound %q; ' + hash,
    ], found: [16, 18] },
    { file: 'ruby-pattern-branch-newline.rb', lines: [
      'def decoy(text = nil); text; end; q = 3',
      'case {foo: 7}',
      'in foo: # branch starts after this comment',
      '  text = decoy %q!',
      hash,
      '!; ' + hash,
      '  ratio = foo %q; ' + hash,
      'end',
      'case {foo: 4}',
      'in {foo: # the pattern continues inside braces',
      '  4}',
      '  text = decoy %q!',
      hash,
      '!; ' + hash,
      'end',
      'case {foo: 4}',
      'in foo: \\',
      '  4',
      '  text = decoy %q!',
      hash,
      '!; ' + hash,
      'end',
    ], found: [6, 7, 14, 21] },
    { file: 'ruby-pattern-boolean-operators.rb', lines: [
      'def decoy(text = nil); text; end; q = 3',
      '[4] in [left] and decoy %q!',
      hash,
      '!; ' + hash,
      '[5] in [right] or decoy %q!',
      hash,
      '!; ' + hash,
      'ratio = left %q; ' + hash,
      'ratio = right %q; ' + hash,
    ], found: [4, 7, 8, 9] },
    { file: 'ruby-pattern-values.rb', lines: [
      'def known(value = nil); value; end; q = 3',
      'case [4, 7, {foo: 8}]',
      'in [^(known(4)), *middle, {"foo": # pattern is continued',
      '}] => entire',
      '  middle.define_singleton_method("%") { |d| length % d }',
      '  entire.define_singleton_method("%") { |d| length % d }',
      '  ratio = middle %q; ' + hash,
      '  ratio = entire %q; ' + hash,
      '  ratio = foo %q; ' + hash,
      'end',
      '{one: 1, two: 2} => {one:, **rest};',
      'rest.define_singleton_method("%") { |d| length % d }',
      'ratio = rest %q; ' + hash,
      'text = known %q!',
      hash,
      '!; ' + hash,
    ], found: [7, 8, 9, 13, 16] },
    { file: 'ruby-pattern-scope.rb', lines: [
      'def local(input = nil); input; end',
      'def probe',
      '  [4] => [local];',
      '  q = 3; ratio = local %q; ' + hash,
      'end',
      '[4].each { |item|',
      '  [item] => [local];',
      '  q = 3; ratio = local %q; ' + hash,
      '}',
      'text = local %q!',
      hash,
      '!; ' + hash,
    ], found: [4, 8, 12] },
    { file: 'ruby-continued-hash-arguments.rb', lines: [
      'def accept(*items); items; end',
      'def text_of(value = nil); value; end',
      'accept 1, # continue the same command',
      '  :name => text_of',
      'payload = text_of %q!',
      hash,
      '!; ' + hash,
      'accept \\',
      '  :name => text_of',
      'payload = text_of %q!',
      hash,
      '!; ' + hash,
      'accept 1,',
      '  "done"',
      '[4] => [n]',
      'q = 3; ratio = n %q; ' + hash,
      'raise unless ratio == 1 && payload.include?("noqa")',
    ], found: [7, 12, 16] },
    { file: 'ruby-keyword-hash-arguments.rb', lines: [
      'def text_of(value = nil); value; end',
      'def produce',
      '  yield :name => text_of',
      '  text = text_of %q!',
      hash,
      '  !; ' + hash,
      'end',
      'def choose(early)',
      '  if early',
      '    return :name => text_of',
      '  end',
      '  text = text_of %q!',
      hash,
      '  !; ' + hash,
      'end',
      'produce { |item| raise unless item.key?(:name) }',
      'raise unless choose(true).key?(:name) && choose(false).include?("noqa")',
      '2.times do |i|',
      '  next :name => text_of if i == 0',
      '  text = text_of %q!',
      hash,
      '  !; ' + hash,
      'end',
    ], found: [6, 14, 22] },
    { file: 'ruby-command-percent-with-text.rb', lines: [
      'def accept(text); text; end',
      'payload = accept %q!ordinary opening words',
      hash,
      'ordinary closing words',
      '!; ' + hash,
    ], found: [5] },
    { file: 'ruby-remainder-before-unary-expression.rb', lines: [
      'n = 4',
      'def q!; 3; end',
      'ratio = n %q!',
      hash,
      '!false; ' + hash,
      'raise unless ratio == 1',
    ], found: [4, 5] },
    { file: 'ruby-regexp-pattern-is-not-a-binding.rb', lines: [
      'def decoy(text = nil); text; end',
      'case "decoy"; in /decoy/; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5] },
    { file: 'ruby-literal-receiver-hash-argument.rb', lines: [
      'def decoy(text = nil); text; end',
      '[].push :name => decoy',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5] },
    { file: 'ruby-ordinary-regexp-is-not-pattern-context.rb', lines: [
      'def decoy(text = nil); text; end',
      'def observe(value); value; end',
      'regex = /in decoy/',
      'observe /in decoy/',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [7] },
    { file: 'ruby-assigned-for-in-is-not-a-pattern.rb', lines: [
      'def decoy(text = nil); text || []; end',
      'result = for item in decoy; end',
      'other = for item in decoy do',
      '  [4] in [bound]',
      'end',
      "text = decoy %q!'",
      '!;',
      hash,
      'q = 3; ratio = bound %q; ' + hash,
    ], found: [8, 9] },
    { file: 'ruby-string-pattern-ends-before-body.rb', lines: [
      'def decoy(text = nil); text; end',
      'case "yes"',
      'in "yes"',
      '  decoy',
      'end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [8] },
    { file: 'ruby-backtick-pattern-contents-are-opaque.rb', lines: [
      'def decoy(text = nil); text; end',
      'if false',
      '  case "decoy"; in `decoy`; end',
      'end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [7] },
    { file: 'ruby-percent-pattern-ends-before-body.rb', lines: [
      'def decoy(text = nil); text; end',
      'q = 3',
      'case "yes"',
      'in %q{yes}',
      '  decoy',
      'end',
      "text = decoy %q!'",
      '!;',
      hash,
      'case ["yes", 4]',
      'in ["yes", \\',
      '    bound]',
      '  ratio = bound %q; ' + hash,
      'end',
    ], found: [9, 13] },
    { file: 'ruby-plain-endless-method-binding-is-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe = ([4] in [decoy])',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5] },
    { file: 'ruby-endless-method-bindings-stay-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def other(text = nil); text; end',
      'def probe = ([4] in [decoy])',
      'def self.with_default(q = 3) =',
      '  ([4] in [other]) &&',
      '    (other %q == 1) ' + hash,
      "text = decoy %q!'",
      '!;',
      hash,
      "text = other %q!'",
      '!;',
      hash,
    ], found: [6, 9, 12] },
    { file: 'ruby-alias-keyword-name-is-not-a-pattern.rb', lines: [
      'def decoy(text = nil); text; end',
      'alias in decoy',
      "text = decoy %q!'",
      '!;',
      hash,
      'q = 3; [4] in [real]; ratio = real %q; ' + hash,
    ], found: [5, 6] },
    { file: 'ruby-spaced-receiver-keeps-method-scope.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe; [4] in [decoy]; Object . class; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5] },
    { file: 'ruby-receiver-keywords-and-real-pattern.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe',
      '  [4] in [decoy]',
      '  Object &. class',
      '  Object:: class',
      '  Object .',
      '    class',
      'end',
      "text = decoy %q!'",
      '!;',
      hash,
      'q = 3; [4] in [bound]; ratio = bound %q; ' + hash,
    ], found: [11, 12] },
    { file: 'ruby-assigned-loop-do-keeps-method-scope.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe; [4] in [decoy]; result = while false do; end; end',
      "text = decoy %q!'",
      '!;',
      hash,
      'def until_probe; [4] in [decoy]; result = until true do; end; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5, 9] },
    { file: 'ruby-backtick-text-does-not-bind-patterns.rb', lines: [
      'def decoy(text = nil); text; end',
      'if false; payload = `literal in decoy`; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5] },
    { file: 'ruby-division-preserves-method-boundary.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe; [4] in [decoy]; value = 8 / 2; end; other = 4 / 2',
      "text = decoy %q!'",
      '!;',
      hash,
      'def compact; [4] in [decoy]; value = 8.5/2; end; other = 4.5/2',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5, 9] },
    { file: 'ruby-rescue-modifier-ends-rightward-pattern.rb', lines: [
      'def decoy(text = nil); text; end',
      '4 => n rescue decoy',
      "text = decoy %q!'",
      '!;',
      hash,
      'q = 3; ratio = n %q; ' + hash,
    ], found: [5, 6] },
    { file: 'ruby-branch-control-keeps-pattern-binding-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe; if true then if true; end; end; [4] in [decoy]; end',
      "text = decoy %q!'",
      '!;',
      hash,
      'def alternate; if false; else if true; end; end; [4] in [decoy]; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5, 9] },
    { file: 'ruby-backtick-tokens-preserve-comments.rb', lines: [
      'prefix = $`',
      hash,
      'other = $`',
      'value = ?`',
      hash,
      'other = ?`',
      'if false; payload = `ordinary text',
      hash,
      'literal end`; end',
      hash,
    ], found: [2, 5, 10] },
    { file: 'ruby-boolean-control-keeps-pattern-binding-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe; true && if true; end; [4] in [decoy]; end',
      "text = decoy %q!'",
      '!;',
      hash,
      'def alternate; false || if true; end; [4] in [decoy]; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5, 9] },
    { file: 'ruby-character-pattern-does-not-bind-local.rb', lines: [
      'def d(text = nil); text; end',
      'case "d"; in ?d; end',
      "text = d %q!'",
      '!;',
      hash,
      'case ["d", 4]; in [?\\u{64}, bound]; end',
      'q = 3; ratio = bound %q; ' + hash,
    ], found: [5, 7] },
    { file: 'ruby-safe-navigation-keeps-method-binding-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe = 4',
      '  &.+(([4] in [decoy]) && decoy)',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [6] },
    { file: 'ruby-ternary-keeps-method-binding-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe; true ? if true; end : nil; [4] in [decoy]; end',
      "text = decoy %q!'",
      '!;',
      hash,
      'def predicate; Object.nil? if true; [4] in [decoy]; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5, 9] },
    { file: 'ruby-ordinary-character-keeps-method-binding-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def probe; [4] in [decoy]; char = ?{; end',
      "text = decoy %q!'",
      '!;',
      hash,
      'def alternate; [4] in [decoy]; char = ?}; end',
      "text = decoy %q!'",
      '!;',
      hash,
    ], found: [5, 9] },
    { file: 'ruby-command-control-keys-do-not-bind-local.rb', lines: [
      'def decoy(text = nil); text; end',
      'def accept(value); value; end',
      'accept begin; 1; end => decoy',
      "text = decoy %q!'",
      '!;',
      hash,
      'begin; [4]; end => [bound]',
      'q = 3; ratio = bound %q; ' + hash,
    ], found: [6, 8] },
  ];
  for (const { file, lines, found } of fixtures) {
    await t.test(file, async () => {
      const source = lines.join('\n') + '\n';
      const actual = {
        tracker: await trackedFixtureLines(tracker, file, lines),
        queue: scan(file, source).map(({ line }) => line).sort((left, right) => left - right),
      };
      assert.deepEqual(actual, { tracker: found, queue: found });
    });
  }
});

test('Ruby pattern keys, pins and nested scopes do not introduce unrelated bindings', () => {
  const { scanLexicalSourceComments } = require('./inline_suppression_tracker.js').testables;
  const marker = '# ' + 'no' + 'qa';
  const source = [
    'def method_only(text = nil); text; end',
    'def scoped(text = nil); text; end',
    'pinned = 3',
    'case {method_only: 4}',
    'in {method_only: ^(pinned)}',
    'end',
    'def probe',
    '  [4] => [scoped]',
    'end',
    'text = method_only %q!',
    marker,
    `! ${marker}`,
    'text = scoped %q!',
    marker,
    `! ${marker}`,
    'def block_local(text = nil); text; end',
    '[4].each { |item|',
    '  [item] => [block_local]',
    '}',
    'text = block_local %q!',
    marker,
    `! ${marker}`,
  ].join('\n');
  const lines = [];
  scanLexicalSourceComments(source, 'control.rb', (comment) => lines.push(comment.line));
  assert.deepEqual(lines, [12, 15, 22]);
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

test('embedded native clang-tidy block directives keep their physical rows', () => {
  const clang = 'NO' + 'LINT';
  for (const path of ['example.c', 'example.cpp', 'example.hpp']) {
    const source = ['/* explanation', ` * note ${clang}BEGIN`, ` * note ${clang}END`,
      ` * note ${clang}NEXTLINE`, ` * note ${clang}ISH`, ` * note ${clang.toLowerCase()}`, ' */'].join('\n');
    assert.deepEqual(scan(path, source).map(({ line }) => line), [2, 3, 4], path);
  }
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
