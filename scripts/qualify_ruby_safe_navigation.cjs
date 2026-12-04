'use strict';

const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const [repo, candidate, output] = process.argv.slice(2);
const fixturePath = path.join(repo, 'scripts/queue_me_suppressions.test.js');
const fixtureSource = fs.readFileSync(fixturePath, 'utf8');
const testName = "test('Ruby pattern binding across conditions, arguments and scopes'";
const testStart = fixtureSource.indexOf(testName);
assert.ok(testStart >= 0);
const constants = fixtureSource.indexOf('  const metadata = ', testStart);
const fixtureEnd = fixtureSource.indexOf('\n  ];', constants);
assert.ok(constants > testStart && fixtureEnd > constants && fixtureEnd - constants < 16000);
const allFixtures = JSON.parse(vm.runInNewContext(
  fixtureSource.slice(constants, fixtureEnd + '\n  ];'.length) + '\nJSON.stringify(fixtures)',
  Object.create(null), { timeout: 200, contextCodeGeneration: { strings: false, wasm: false } },
));
assert.equal(allFixtures.length, 32);
const fixtures = allFixtures.filter(({ file }) => file === 'ruby-safe-navigation-keeps-method-binding-local.rb');
assert.equal(fixtures.length, 1);

const { testables: tracker } = require(path.join(repo, 'scripts/inline_suppression_tracker.js'));
const { testables: queue } = require(path.join(repo, 'scripts/queue_me_suppressions.js'));
const marker = '# ' + 'no' + 'qa';
const sourceByFile = new Map(fixtures.map(({ file, lines }) => {
  assert.match(file, /^ruby-[a-z-]+\.rb$/);
  const source = lines.join('\n') + '\n';
  assert.ok(Buffer.byteLength(source) < 4096, file);
  return [file, source];
}));
assert.equal(sourceByFile.size, fixtures.length);

function run(bin, args, options = {}) {
  return execFileSync(bin, args, { cwd: repo, encoding: 'utf8', timeout: 10000, maxBuffer: 65536, ...options });
}

function nativeRuby(source) {
  const syntax = run('ruby', ['-c'], { input: source }).trim();
  assert.equal(syntax, 'Syntax OK');
  const tokens = JSON.parse(run('ruby', ['-rripper', '-rprism', '-rjson', '-e', [
    'source = STDIN.read',
    'ripper = Ripper.lex(source).filter_map { |position, event, text, _| [position.first, text] if event == :on_comment }',
    'parsed = Prism.parse(source)',
    'abort parsed.errors.map(&:message).join("\\n") unless parsed.success?',
    'prism = parsed.comments.map { |comment| [comment.location.start_line, comment.location.slice] }',
    'puts JSON.generate({ ripper: ripper, prism: prism })',
  ].join('\n')], { input: source }));
  return Object.fromEntries(Object.entries(tokens).map(([parser, comments]) => [parser, {
    comments: comments.map(([line]) => line),
    suppressions: comments.filter(([, text]) => text.startsWith(marker + ' ')).map(([line]) => line),
  }]));
}

async function trackerPositions(file, lines, source) {
  const records = new Map();
  const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map(line => '+' + line)].join('\n');
  const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
  const github = { rest: { repos: { getContent: async () => ({ data }) } } };
  await tracker.scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: candidate });
  return [...records.values()].map(({ line }) => line);
}

function stagedPositions() {
  run('git', ['init', '-q']);
  for (const [file, source] of sourceByFile) fs.writeFileSync(path.join(repo, file), source);
  run('git', ['add', '--', ...sourceByFile.keys()]);
  const stagedPath = path.join(repo, 'staged.json');
  const env = { ...process.env, GH_BIN: '/bin/false', SUPPRESSION_TRACKING_MODE: 'detect', SUPPRESSION_TRACKING_OUTPUT: stagedPath };
  run('bash', ['scripts/check-inline-suppressions.sh'], { env });
  return JSON.parse(fs.readFileSync(stagedPath, 'utf8')).suppressions;
}

async function qualify() {
  const report = { candidate, ruby: run('ruby', ['--version']).trim(), node: process.version, fixtures: [] };
  let staged;
  try {
    staged = stagedPositions();
  } catch (error) {
    report.stagedError = error.message;
  }
  for (const { file, lines, found } of fixtures) {
    const source = sourceByFile.get(file);
    const checks = { file, sourceSHA256: createHash('sha256').update(source).digest('hex'), expected: found };
    report.fixtures.push(checks);
    try {
      checks.native = nativeRuby(source);
      checks.tracker = await trackerPositions(file, lines, source);
      checks.queue = queue.scanFile({ path: file, body: Buffer.from(source), mode: '100644' })
        .map(({ line }) => line).sort((a, b) => a - b);
      checks.staged = staged?.filter(entry => entry.file === file).map(({ line }) => line);
      for (const [method, actual] of Object.entries({
        ripper: checks.native.ripper.suppressions, prism: checks.native.prism.suppressions,
        tracker: checks.tracker, queue: checks.queue, staged: checks.staged,
      })) assert.deepEqual(actual, found, `${file} / ${method}`);
      checks.pass = true;
    } catch (error) {
      checks.error = error.message;
      checks.pass = false;
    }
  }
  report.passed = report.fixtures.filter(check => check.pass).length;
  const json = JSON.stringify(report, null, 2) + '\n';
  fs.writeFileSync(output, json);
  process.stdout.write(json);
  if (report.passed !== fixtures.length) process.exitCode = 1;
}

qualify().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
