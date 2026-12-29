'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { Readable } = require('node:stream');
const { spawnSync } = require('node:child_process');
const test = require('node:test');
const tracker = require('./inline_suppression_tracker.js');
const { testables } = tracker;
const queue = require('./queue_me_suppressions.js').testables;
const corpus = require('./testdata/ruby_native/load-corpus.cjs');

const marker = '# ' + 'no' + 'qa rationale=verify fixture; owner=@fixture; remove-when=fixture ends';

function exactSource(fixture) {
  const bytes = Buffer.from(fixture.sourceBase64, 'base64');
  assert.equal(bytes.toString('base64'), fixture.sourceBase64, fixture.file);
  assert.equal(createHash('sha256').update(bytes).digest('hex'), fixture.sha256, fixture.file);
  return bytes.toString('utf8');
}

async function assertConsumers(file, source, expected, owners) {
  const rows = source.split('\n');
  if (rows.at(-1) === '') rows.pop();
  const patch = [`@@ -0,0 +1,${rows.length} @@`, ...rows.map(row => `+${row}`)].join('\n') + '\n';
  const records = new Map();
  const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
  const github = { rest: { repos: { getContent: async () => ({ data }) } } };
  await testables.scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: 'a'.repeat(40) });
  assert.deepEqual([...records.values()].map(record => record.line), expected, file);
  if (owners) assert.deepEqual([...records.values()].map(record => record.owner), owners, file);
  assert.deepEqual(testables.scanFullFileMarkers(source, file), expected, file);
  const output = [];
  await tracker.scanLocalDiffBundle(Readable.from([`\u0001${file}\n${source}`]), `+++ b/${file}\n${patch}`, {
    write: row => output.push(row.split('\0')),
  });
  assert.deepEqual(output.map(row => Number(row[1])), expected, file);
  assert.deepEqual(queue.scanFile({ path: file, body: Buffer.from(source), mode: '100644' }).map(x => x.line), expected, file);
}

function nativeReference(source) {
  const script = [
    'STDIN.binmode; STDOUT.binmode; source = STDIN.read.force_encoding("UTF-8")',
    'starts = [0]; source.bytes.each_with_index { |b, i| starts << i+1 if b == 10 }',
    'result = Prism.parse(source, version: "4.0")',
    'abort "reference source invalid" unless result.success? && Ripper.sexp(source)',
    'prism = result.comments.filter_map { |c| [c.location.start_offset, c.location.length] if c.is_a?(Prism::InlineComment) }',
    'ripper = Ripper.lex(source).filter_map { |p, event, text, _| [starts[p[0]-1]+p[1], text.sub(/\\n\\z/, "").bytesize] if event == :on_comment }',
    'puts JSON.generate({prism: prism, ripper: ripper, version: Prism::VERSION})',
  ].join('\n');
  const result = spawnSync('ruby', ['-rripper', '-rprism', '-rjson', '-e', script], { input: source, encoding: 'utf8', timeout: 10000, maxBuffer: 1024 * 1024 });
  assert.equal(result.status, 0, result.stderr);
  return JSON.parse(result.stdout);
}

test('native Ruby provider matches the exact archived corpus and all thirteen measured gains', { timeout: 300000 }, async () => {
  assert.equal(corpus.fixtures.length, 196);
  const gains = new Set([
    'ruby-assigned-for-in-is-not-a-pattern.rb', 'ruby-percent-pattern-ends-before-body.rb',
    'ruby-alias-keyword-name-is-not-a-pattern.rb', 'ruby-receiver-keywords-and-real-pattern.rb',
    'ruby-rescue-modifier-ends-rightward-pattern.rb', 'ruby-character-pattern-does-not-bind-local.rb',
    'ruby-command-control-keys-do-not-bind-local.rb', 'ruby-multiline-hash-unquoted-key.rb',
    'ruby-multiline-hash-quoted-key.rb', 'ruby-continued-parenthesized-for-target.rb',
    'ruby-real-pattern-between-backtick-method-calls.rb', 'ruby-reconciled-single-column.rb',
    'ruby-reconciled-double-column.rb',
  ]);
  for (const fixture of corpus.fixtures) {
    const source = exactSource(fixture);
    const actual = testables.classifyRubyInlineComments(source);
    assert.equal(actual.status, 'classified', fixture.file);
    assert.deepEqual(actual.comments.map(c => [c.byteOffset, c.byteLength]), fixture.comments, fixture.file);
    assert.deepEqual([...testables.nativeRubyMarkerIndexes(source, fixture.file, actual).keys()], fixture.rows, fixture.file);
    if (process.env.LOPPER_RUBY_NATIVE_ORACLE === '1') {
      const reference = nativeReference(source);
      assert.equal(reference.version, '1.8.2', fixture.file);
      assert.deepEqual(reference.prism, fixture.comments, fixture.file);
      assert.deepEqual(reference.ripper, fixture.comments, fixture.file);
    }
    if (gains.delete(fixture.file) || process.env.LOPPER_RUBY_NATIVE_ALL_CONSUMERS === '1') {
      await assertConsumers(fixture.file, source, fixture.rows, fixture.owners);
    }
  }
  assert.equal(gains.size, 0);
});

test('native Ruby provider rejects each independently reproduced pattern-bound review finding', async () => {
  const method = 'def decoy(text); text; end';
  const suffix = ['puts %q!"!', 'text = decoy %q; # ' + 'no' + 'qa', ';'];
  for (const [name, lines] of [
    ['newline-endless', [method, 'def probe(', ')', ' = ([4] in [decoy])', ...suffix]],
    ['short-backtick', [method, 'value = `#$`[4] in [decoy]; #$``', ...suffix]],
    ['documentation-ff', [method, '=begin\fdocs', 'ordinary documentation', '=end [4] in [decoy]', ...suffix]],
    ['documentation-vt', [method, '=begin\vdocs', 'ordinary documentation', '=end [4] in [decoy]', ...suffix]],
  ]) {
    await assertConsumers(`ruby-${name}.rb`, lines.join('\n') + '\n', [], []);
  }
});

test('native provider maps byte positions to UTF-16 columns and parses without executing Ruby', async () => {
  const source = `BEGIN { raise "parse only" }\r\nlabel = "雪🎾"; ${marker}\r\n`;
  const actual = testables.classifyRubyInlineComments(source);
  assert.equal(actual.status, 'classified');
  const offset = source.indexOf(marker);
  const column = source.split('\n')[1].indexOf(marker);
  assert.equal(actual.comments[0].index, offset);
  assert.equal(actual.comments[0].column, column);
  assert.equal(actual.comments[0].byteOffset, Buffer.byteLength(source.slice(0, offset)));
  await assertConsumers('unicode.rb', source, [2], ['@fixture']);
});

test('native provider custody uses only the exact self-contained authenticated detector in a private directory', () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'lopper-prism-provider-test-'));
  try {
    const original = require.resolve('./inline_suppression_tracker.js');
    const exact = path.join(directory, 'detector.cjs');
    const bytes = fs.readFileSync(original);
    assert.ok(bytes.length < 512 * 1024);
    fs.writeFileSync(exact, bytes, { mode: 0o600 });
    const isolated = require(exact).testables;
    assert.deepEqual(isolated.classifyRubyInlineComments(marker).comments.map(x => x.line), [1]);
    const damaged = path.join(directory, 'damaged.cjs');
    const source = bytes.toString('utf8');
    const start = source.indexOf("    '", source.indexOf('function rubyPrismPayload()')) + 5;
    assert.ok(start > 5);
    fs.writeFileSync(damaged, source.slice(0, start) + (source[start] === 'A' ? 'B' : 'A') + source.slice(start + 1), { mode: 0o600 });
    const untrusted = require(damaged).testables;
    assert.equal(untrusted.classifyRubyInlineComments(marker).status, 'unavailable');
    assert.throws(() => untrusted.scanFullFileMarkers(marker, 'fixture.rb'), /evidence unavailable/);
    const limited = path.join(directory, 'limited.cjs');
    fs.writeFileSync(limited, source.replace('const RUBY_NATIVE_MAX_CALLS = 4096;', 'const RUBY_NATIVE_MAX_CALLS = 1;'), { mode: 0o600 });
    const bounded = require(limited).testables;
    assert.equal(bounded.classifyRubyInlineComments(marker).status, 'classified');
    assert.equal(bounded.classifyRubyInlineComments(marker).reason, 'native parser budget exhausted');
    assert.throws(() => bounded.scanFullFileMarkers(marker, 'fixture.rb'), /evidence unavailable/);
    delete require.cache[exact];
    delete require.cache[damaged];
    delete require.cache[limited];
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
});

test('malformed, oversized and unsupported Ruby evidence is never returned as a trusted clean scan', async () => {
  const malformed = 'value = "unterminated\n' + marker;
  const actual = testables.classifyRubyInlineComments(malformed);
  assert.equal(actual.status, 'unavailable');
  assert.equal(testables.classifyRubyInlineComments(' '.repeat(1024 * 1024 + 1)).status, 'unavailable');
  assert.equal(testables.classifyRubyInlineComments('# encoding: iso-8859-1\n' + marker).status, 'unavailable');
  const evidence = testables.scanFullFileMarkerEvidence(malformed, 'fixture.rb');
  assert.equal(evidence.nativeStatus, 'unavailable');
  assert.equal(evidence.unclassifiedSource, malformed);
  assert.throws(() => testables.scanFullFileMarkers(malformed, 'fixture.rb'), /evidence unavailable/);
  assert.throws(() => queue.scanFile({ path: 'fixture.rb', body: Buffer.from(malformed), mode: '100644' }), /evidence unavailable/);
});

test('native classification preserves the independent missing-patch lexical coverage guard', async () => {
  const source = `sample = %q{${marker}}\nmessage = <<~TEXT\n  '${marker}'\nTEXT\n`;
  const evidence = testables.scanFullFileMarkerEvidence(source, 'fixture.rb');
  assert.equal(evidence.nativeStatus, 'classified');
  assert.deepEqual(evidence.markers, []);
  assert.ok(evidence.unclassifiedSource.includes(marker));
  await assertConsumers('fixture.rb', source, []);
});
