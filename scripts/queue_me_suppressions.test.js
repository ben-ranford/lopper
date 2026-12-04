'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');
const { Readable } = require('node:stream');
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

async function trackedRubyRecords(file, source, patch) {
  const { scanPatch } = require('./inline_suppression_tracker.js').testables;
  const records = new Map();
  const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
  const github = { rest: { repos: { getContent: async () => ({ data }) } } };
  await scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: HEAD });
  return [...records.values()];
}

async function trackedRubyMarkers(file, lines) {
  const source = lines.join('\n') + '\n';
  const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map(line => `+${line}`)].join('\n');
  const records = await trackedRubyRecords(file, source, patch);
  return records.map(({ line }) => line);
}

test('Ruby pattern remainder and literal suppression markers retain their native positions', async (t) => {
  const metadata = ' rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends';
  const marker = '# ' + 'no' + 'qa' + metadata;
  const sonar = '# ' + 'NO' + 'SONAR' + metadata;
  const method = 'def decoy(text = nil); text; end';
  const command = ["text = decoy %q!'", '!;', marker];
  const fixtures = [
    ['case', ['case [4]', 'in [n]', '  q = 3', '  ratio = n %q; ' + sonar, '  ;', 'end'], [4]],
    ['rightward', ['[4] => [n]', 'q = 3', 'ratio = n %q; ' + sonar, ';'], [3]],
    ['rest-and-alias', [
      method, 'known = 3', 'q = 3',
      'case {decoy: [3, 4, 5], named: 6, extra: 7}',
      'in {decoy: [^known, bound, *middle], "named":, **rest} => whole',
      '  x = bound %q; ' + marker,
      '  x = middle %q; ' + marker,
      '  x = named %q; ' + marker,
      '  x = rest %q; ' + marker,
      '  x = whole %q; ' + marker,
      '  ;', 'end',
      'text = decoy %q!ordinary opening words', marker, 'ordinary closing words', '!; ' + marker,
    ], [6, 7, 8, 9, 10, 16]],
    ['receiver-name', [
      'class Example', '  def n(text); text; end', 'end', 'object = Example.new', '[4] => [n]',
      'object. n %q!"!', marker,
      'object&. n %q!"!', marker,
      'object.', '  n %q!"!', marker,
      'object. \\', '  n %q!"!', marker,
    ], [7, 9, 12, 15]],
    ['comment-punctuation', ['[4] => [n]', 'q = 3 # ordinary prose.', 'n %q; ' + marker, ';'], [3]],
    ['continued-backtick', [
      'class Example', '  def `(command); command; end', 'end', 'object = Example.new',
      'object.', '  `("foo") ' + marker,
      'object.', '  `("bar") ' + marker,
    ], [6, 8]],
    ...['decoy:', '"decoy": # explicit value follows'].map((label, index) => [
      `multiline-hash-value-${index}`, [
        method, 'q = 3', 'case {decoy: 4}', `in {${label}`, '  n}', 'end',
        'text = decoy %q!"!', marker, 'ratio = n %q; ' + marker, ';',
      ], [8, 9],
    ]),
    ['multiline-hash-shorthand', [
      'q = 3', 'case {n: 4}', 'in {n:', '  # hash value is omitted', '}',
      '  ratio = n %q; ' + marker, '  ;', 'end',
    ], [6]],
    ['parameterless-block', [
      method, 'q = 3', '1.times {', '  [4] in [decoy]',
      '  ratio = decoy %q; ' + marker, '  ;', '}', 'text = decoy %q!"!', marker,
    ], [5, 9]],
    ['comment-before-backtick-receiver', [
      'class Example', '  def `(command); command; end', 'end', 'object = Example.new',
      'object. # keep receiver context', '# another comment', '  `("foo") ' + marker,
      'object. # keep receiver context', '  `("bar") ' + marker,
    ], [7, 9]],
    ['comment-before-backtick-declaration', [
      'class Example', '  def # method name follows', '    `(command)', '    command ' + marker, '  end',
      '  def # method name follows', '    `(command)', '    command ' + marker, '  end', 'end',
    ], [4, 8]],
    ...[
      ['hexadecimal', '0xdead', 'xdead'],
      ['binary', '0b1010', 'b1010'],
      ['exponent', '1e10', 'e10'],
      ['rational', '2r', 'r'],
      ['imaginary', '3i', 'i'],
    ].map(([kind, number, name]) => [
      `numeric-${kind}`, [
        `def ${name}(text = nil); text; end`, `[4] in [${number}]`,
        `text = ${name} %q!"!`, marker,
      ], [4],
    ]),
    ['backtick-alias-operands', [
      'class Example', '  alias foo', '    `', '  value = 1 ' + marker,
      '  alias bar', '    `', '  value = 2 ' + marker, 'end',
    ], [4, 7]],
    ['backtick-undef-operands', [
      'class First', '  undef to_s,', '    `', '  value = 1 ' + marker, 'end',
      'class Second', '  undef to_s,', '    `', '  value = 2 ' + marker, 'end',
    ], [4, 9]],
    ['backtick-setter-alias-operands', [
      'class Example', '  alias foo= `', '  value = 1 ' + marker,
      '  alias bar= `', '  value = 2 ' + marker, 'end',
    ], [3, 5]],
    ['continued-command-hash', [
      'def accept(value); value; end', method, 'accept \\', '  [4] => [decoy]',
      'text = decoy %q!"!', marker,
    ], [6]],
    ['comment-backslash', [
      'q = 3 # the backslash is comment text \\', '[4] => [n]', 'ratio = n %q; ' + marker, ';',
    ], [3]],
    ...['accept 0,', 'accept 0, # command continues'].map((opener, index) => [
      `implicit-command-hash-${index}`, [
        'def accept(*values); values; end', method, opener, '  [4] => [decoy]',
        'text = decoy %q!"!', marker,
      ], [6],
    ]),
    ['comment-comma', [
      'q = 3 # the comma is comment text,', '[4] => [n]', 'ratio = n %q; ' + marker, ';',
    ], [3]],
    ...['accept [] +', 'accept [] + # expression continues'].map((opener, index) => [
      `operator-command-hash-${index}`, [
        'def accept(*values); values; end', method, opener, '  [4] => [decoy]',
        'text = decoy %q!"!', marker,
      ], [6],
    ]),
    ['continued-backtick-setter-alias', [
      'class Example', '  alias', '    foo= `', '  value = 1 ' + marker,
      '  alias', '    bar= `', '  value = 2 ' + marker, 'end',
    ], [4, 7]],
    ...['private', 'protected', 'public'].map(visibility => [
      `${visibility}-endless-definition`, [
        method, `${visibility} def probe = ([4] in [decoy])`, 'text = decoy %q!"!', marker,
      ], [4],
    ]),
    ['parenthesized-for-target', [
      method, 'for(n, x) in [[decoy, 0]]; end', 'text = decoy %q!"!', marker,
    ], [4]],
    ['continued-parenthesized-for-target', [
      method, 'result = for', '  (n, x) in [[decoy, 0]]', 'end',
      'text = decoy %q!"!', marker, 'q = 3', '[4] in [bound]', 'ratio = bound %q; ' + marker, ';',
    ], [6, 9]],
    ['continued-command-trivia', [
      'def accept(*values); values; end', method, 'accept 0,', '  # the command continues',
      '  [4] => [decoy]', 'text = decoy %q!"!', marker,
    ], [7]],
    ['continued-operator-trivia', [
      'def accept(*values); values; end', method, 'accept [] +', '', '  # the expression continues',
      '', '  # the continuation is still pending', '  [4] => [decoy]', 'text = decoy %q!"!', marker,
    ], [10]],
    ['true-match-after-continuation', [
      'def accept(*values); values; end', 'accept 0,', '  # the command continues', '  1',
      '[4] => [n]', 'q = 3', 'ratio = n %q; ' + marker, ';',
    ], [7]],
    ['semicolon-ends-continuation', [
      'def accept(*values); values; end', 'accept 0,', '', '  # the command continues',
      '  1; [4] => [n]', 'q = 3', 'ratio = n %q; ' + marker, ';',
    ], [7]],
    ['unary-command-hash', [
      'def accept(*values); values; end', method, 'accept !', '  [4] => [decoy]',
      'text = decoy %q!"!', marker,
    ], [6]],
    ['bang-method-before-match', [
      'def predicate!; true; end', 'predicate!', '[4] => [n]',
      'q = 3', 'ratio = n %q; ' + marker, ';',
    ], [5]],
    ['for-as-command-argument', [
      method, 'def probe', '  puts for', '    (n, x) in [[decoy, 0]]',
      '    text = decoy %q!"!', '    ' + marker, '  end', 'end',
    ], [6]],
    ['for-member-before-match', [
      'def Object.for; 4; end', 'Object . for', '[4] in [n]',
      'q = 3', 'ratio = n %q; ' + marker, ';',
    ], [5]],
    ['endless-method-statement-separator', [
      method, 'def probe = ([4] in [decoy]); text = decoy %q!"!', marker,
    ], [3]],
    ['endless-method-nested-separator', [
      method, 'def probe(q = 3) = (([4] in [decoy]); ratio = decoy %q; ' + marker,
      '  ; ratio); text = decoy %q!"!', marker,
    ], [2, 4]],
    ['true-match-after-endless-method', [
      method, 'def probe = ([4] in [decoy]); [4] => [n]', 'q = 3', 'ratio = n %q; ' + marker, ';',
    ], [4]],
    ['match-on-line-after-endless-method', [
      method, 'def probe = ([4] in [decoy])', '[4] => [n]; q = 3; ratio = n %q; ' + marker, ';',
    ], [3]],
    ['regex-command-argument', [method, 'puts /[4] in [decoy];/', 'text = decoy %q!"!', marker], [4]],
    ['division-before-real-pattern', [
      'q = 3; value = 8; ratio = value / 2; [4] => [n]', 'ratio = n %q; ' + marker, ';',
    ], [2]],
    ['endless-with-nested-control', [
      method, 'def probe = (', '  begin', '    [4] in [decoy]', '  end', ')',
      'text = decoy %q!"!', marker,
    ], [8]],
    ['endless-binding-survives-inner-end', [
      method, 'def probe(q = 3) = (', '  begin', '    [4] in [decoy]', '  end',
      '  ratio = decoy %q; ' + marker, '  ; ratio)', 'text = decoy %q!"!', marker,
    ], [6, 9]],
    ['backtick-command-argument', [method, 'puts `[4] in [decoy];`', 'text = decoy %q!"!', marker], [4]],
    ['real-pattern-after-backtick', [
      'q = 3; puts `literal`; [4] in [n]', 'ratio = n %q; ' + marker, ';',
    ], [2]],
    ['endless-with-multiline-parameters', [
      method, 'def probe(', ') = ([4] in [decoy])', 'text = decoy %q!"!', marker,
    ], [5]],
    ['endless-binding-after-multiline-parameters', [
      method, 'def probe(', '  q = (3)', ') = ([4] in [decoy];',
      '  ratio = decoy %q; ' + marker, '  ; ratio)', 'text = decoy %q!"!', marker,
    ], [5, 8]],
    ['ordinary-method-with-multiline-parameters', [
      method, 'def probe(', '  q = (3)', ')', '  [4] in [decoy]',
      '  ratio = decoy %q; ' + marker, '  ;', 'end', 'text = decoy %q!"!', marker,
    ], [6, 10]],
    ['division-crosses-method-end', [
      method, 'def probe; [4] in [decoy]; value = 8; x = value /2; end; y = 8 /2',
      'text = decoy %q!"!', marker,
    ], [4]],
    ['proven-regex-keeps-bindings', [
      'q = 3; [4] in [n]; value = /; end;/; ratio = n %q; ' + marker, ';',
    ], [1]],
    ['endless-delimiter-character', [
      method, 'def probe = ([4] in [decoy]; puts ?{)', 'text = decoy %q!"!', marker,
    ], [4]],
    ['endless-remainder-after-character', [
      method, 'def probe = ([4] in [decoy]; puts ?{; q = 3;',
      '  ratio = decoy %q; ' + marker, '  ; ratio)', 'text = decoy %q!"!', marker,
    ], [3, 6]],
    ['endless-operator-with-multiline-parameters', [
      method, 'def +(', '  other', ') = ([4] in [decoy])', 'text = decoy %q!"!', marker,
    ], [6]],
    ['endless-operator-remainder', [
      method, 'def +(', '  other', ') = ([4] in [decoy]; q = 3;',
      '  ratio = decoy %q; ' + marker, '  ; ratio)', 'text = decoy %q!"!', marker,
    ], [5, 8]],
    ...[
      ['control', '\\C-{'], ['meta', '\\M-{'], ['short-control', '\\c{'], ['nested-control', '\\M-\\C-{'],
    ].map(([kind, character]) => [`endless-character-${kind}`, [
      method, `def probe = ([4] in [decoy]; puts ?${character})`, 'text = decoy %q!"!', marker,
    ], [4]]),
    ['endless-remainder-after-control-character', [
      method, 'def probe = ([4] in [decoy]; puts ?\\C-{; q = 3;',
      '  ratio = decoy %q; ' + marker, '  ; ratio)', 'text = decoy %q!"!', marker,
    ], [3, 6]],
    ...[['backtick', '`'], ['regex', '/']].map(([kind, delimiter]) => [`multiline-command-${kind}`, [
      method, `puts ${delimiter}literal`, '[4] in [decoy];', delimiter, 'text = decoy %q!"!', marker,
    ], [6]]),
    ['local-before-uncertain-command', [
      method, 'q = 3; [4] in [n]; ratio = n %q; ' + marker,
      'puts `literal', '[4] in [decoy];', '`', 'text = decoy %q!"!', marker,
    ], [2, 7]],
    ['local-division-keeps-pattern-evidence', [
      'q = 3; [4] => [n]', 'n /2', 'ratio = n %q; ' + marker, ';',
    ], [3]],
    ...[
      ['begin-question', 'begin?'], ['case-question', 'case?'], ['for-question', 'for?'], ['begin-bang', 'begin!'],
    ].map(([kind, name]) => [`control-prefix-method-${kind}`, [
      method, `def ${name}; true; end`, 'def probe', '  [4] in [decoy]', `  ${name}`, 'end',
      'text = decoy %q!"!', marker,
    ], [8]]),
    ['backtick-parenthesized-command-argument', [
      method, 'puts(`[4] in [decoy];`)', 'text = decoy %q!"!', marker,
    ], [4]],
    ['real-pattern-after-parenthesized-backtick', [
      'q = 3; puts(`literal`); [4] in [n]', 'ratio = n %q; ' + marker, ';',
    ], [2]],
    ['backtick-adjacent-to-binary-operator', [
      method, 'puts "" +`[4] in [decoy];`', 'text = decoy %q!"!', marker,
    ], [4]],
    ['real-pattern-between-backtick-method-calls', [
      'class Example', '  def `(command); command; end', 'end', 'object = Example.new', 'q = 3',
      'object.`("one"); [4] in [n]; object.`("two")', 'ratio = n %q; ' + marker, ';',
    ], [7]],
    ['same-line-backtick-alias-operands', [
      method, 'def probe; [4] in [decoy]; alias foo `; end; alias bar `', 'text = decoy %q!"!', marker,
    ], [4]],
    ['real-pattern-between-backtick-alias-operands', [
      'q = 3', 'alias foo `; [4] in [n]; alias bar `', 'ratio = n %q; ' + marker, ';',
    ], [3]],
    ['continued-endless-definition', [
      method, 'def', '  probe = ([4] in [decoy])', 'text = decoy %q!"!', marker,
    ], [5]],
    ['remainder-inside-continued-endless-definition', [
      method, 'def', '  probe = ([4] in [decoy]; q = 3;',
      '    ratio = decoy %q; ' + marker, '    ; ratio)', 'text = decoy %q!"!', marker,
    ], [4, 7]],
    ...['begin', 'case', 'for'].map((label) => [`control-prefix-hash-label-${label}`, [
      'def decoy(text); text; end', 'def probe', '  [4] in [decoy]', '  value = {', `    ${label}: 3`, '  }', 'end',
      'text = decoy %q;";', marker,
    ], [9]]),
    ['hash-rocket', [
      method, 'value = {', '  [4] => [decoy],',
      '  :message => (decoy %q!', marker, '  !)', '}', marker,
    ], [8]],
    ['begin-rightward', [
      method, 'def accept(value); value; end', 'accept begin; 1; end => decoy', ...command,
      'begin; [4]; end => [bound]', 'q = 3; ratio = bound %q; ' + marker,
    ], [6, 8]],
    ['loop-binding', [
      method, 'q = 3', 'result = for item in [0] do',
      '  [4] in [bound]', 'end', 'ratio = bound %q; ' + marker, ';', ...command,
    ], [6, 10]],
    ...[
      ['operator-method', 'def +(other) = ([4] in [decoy])'],
      ['local-division', 'def probe; [4] in [decoy]; value = 8; x = value / 2; end; y = 8 / 2'],
      ['command-character', 'def probe; [4] in [decoy]; puts ?{; end'],
      ['keyword-control', 'def probe; true and if true; end; [4] in [decoy]; end'],
    ].map(([name, body]) => [name, [method, body, ...command], [5]]),
  ];

  for (const [name, lines, expected] of fixtures) {
    await t.test(name, async () => {
      const file = `ruby-${name}.rb`;
      const source = lines.join('\n') + '\n';
      assert.deepEqual(await trackedRubyMarkers(file, lines), expected);
      const findings = scan(file, source).map(({ line }) => line).sort((left, right) => left - right);
      assert.deepEqual(findings, expected);
    });
  }
});

test('Ruby backtick method names preserve real comments', () => {
  const marker = '# ' + 'no' + 'qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends';
  const lines = ['class Example', '  def `(command)', '    command ' + marker, '  end', 'end'];
  assert.deepEqual(scan('ruby-backtick-method.rb', lines.join('\n') + '\n').map(({ line }) => line), [3]);
});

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

test('Ruby baseline reconciliation preserves CRLF marker columns, metadata, and literal data', async () => {
  const tracker = require('./inline_suppression_tracker.js');
  const file = 'ruby-reconciled-crlf.rb';
  const marker = '# ' + 'no' + 'qa rationale=verify scanner evidence; owner=@fixture; remove-when=fixture ends';
  const remainder = '  ratio = decoy %q; ' + marker;
  const outside = 'check = "rationale=wrong; owner=@decoy; remove-when=wrong";\t' + marker;
  const lines = [
    'def decoy(text); text; end', 'def probe', '  [4] in [decoy]', '  q = 3',
    remainder, '  ;', '  value = {', '    begin: 3', '  }', 'end',
    'payload = decoy %q!ordinary opening words', marker, 'ordinary closing words', '!;',
    'text = decoy %q;";', outside,
  ];
  const source = lines.join('\r\n') + '\r\n';
  const patch = `@@ -0,0 +1,${lines.length} @@\n` + lines.map(line => `+${line}\r\n`).join('');
  const records = await trackedRubyRecords(file, source, patch);
  assert.deepEqual(records.map(({ line, content, rationale, owner, remove_when }) => ({ line, content, rationale, owner, remove_when })), [
    { line: 5, content: remainder, rationale: 'verify scanner evidence', owner: '@fixture', remove_when: 'fixture ends' },
    { line: 16, content: outside, rationale: 'verify scanner evidence', owner: '@fixture', remove_when: 'fixture ends' },
  ]);
  const output = [];
  const diff = `+++ b/${file}\n${patch}`;
  await tracker.scanLocalDiffBundle(Readable.from([`\u0001${file}\n${source}`]), diff, {
    write: (record) => output.push(record.split('\0')),
  });
  assert.deepEqual(output, [[file, '5', remainder, marker, ''], [file, '16', outside, marker, '']]);
  assert.deepEqual(tracker.testables.scanFullFileMarkers(source, file), [5, 16]);
  assert.deepEqual(scan(file, source).map(({ line }) => line).sort((left, right) => left - right), [5, 16]);
});

test('Ruby reconciliation keeps actual marker columns beside inert quotes', async (t) => {
  const tracker = require('./inline_suppression_tracker.js').testables;
  const marker = '# ' + 'no' + 'qa rationale=verify evidence; owner=@fixture; remove-when=fixture ends';
  const inert = '# ' + 'no' + 'qa rationale=wrong; owner=@decoy; remove-when=wrong';
  for (const [kind, quote] of [['single', "'"], ['double', '"']]) {
    await t.test(kind, async () => {
      const file = `ruby-reconciled-${kind}-quote.rb`;
      const lines = [
        'q = 3; [4] => [n]', 'ratio = n %q; ' + marker,
        `label = ${quote}a;b ${inert}${quote}; ${marker}`,
        `text = ${quote}a;b`, inert, `c${quote}`, marker,
      ];
      const source = lines.join('\n') + '\n';
      const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map(line => `+${line}`)].join('\n');
      const records = await trackedRubyRecords(file, source, patch);
      assert.deepEqual(records.map(({ line, owner }) => ({ line, owner })), [
        { line: 2, owner: '@fixture' }, { line: 3, owner: '@fixture' }, { line: 7, owner: '@fixture' },
      ]);
      assert.deepEqual(tracker.scanFullFileMarkers(source, file), [2, 3, 7]);
      assert.deepEqual(scan(file, source).map(({ line }) => line).sort((left, right) => left - right), [2, 3, 7]);
    });
  }
});

test('Ruby reconciliation preserves comments in possible interpolation', async () => {
  const file = 'ruby-reconciled-interpolation.rb';
  const marker = '# ' + 'no' + 'qa rationale=verify evidence; owner=@fixture; remove-when=fixture ends';
  const lines = [
    'q = 3; [4] => [n]', 'ratio = n %q; ' + marker,
    'description = "a;b #{', '  value = 1 ' + marker, '  value', '}"', marker,
  ];
  assert.deepEqual(await trackedRubyMarkers(file, lines), [2, 4, 7]);
  assert.deepEqual(scan(file, lines.join('\n') + '\n').map(({ line }) => line).sort((left, right) => left - right), [2, 4, 7]);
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
