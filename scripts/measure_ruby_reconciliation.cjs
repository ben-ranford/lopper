'use strict';

const assert = require('node:assert/strict');
const path = require('node:path');
const { performance } = require('node:perf_hooks');

const [sandbox, revision, placement, mode] = process.argv.slice(2);
const { testables: tracker } = require(path.join(sandbox, 'inline_suppression_tracker.js'));
const { testables: queue } = require(path.join(sandbox, 'queue_me_suppressions.js'));
const marker = '# ' + 'no' + 'qa';
const setup = 'q = 3; [4] => [n]\n';
const regular = 'total = n + 1\n';
const decision = 'ratio = n %q; ' + marker + '\n';
const payload = regular.repeat(38000);
const bodies = {
  unaffected: payload,
  early: decision + payload,
  late: payload + decision,
  many: (decision + regular.repeat(75)).repeat(500),
  quoted: decision + 'label = "a;# ordinary text"\n'.repeat(19000),
};
const source = setup + bodies[placement] + marker + '\n';
const body = Buffer.from(source);
assert.ok(body.length > 500000 && body.length < 600000);
const file = 'fixture.rb';
const expected = placement === 'unaffected' ? 1 : placement === 'many' ? 501 : 2;
const scan = mode === 'full' ? () => tracker.scanFullFileMarkers(source, file) :
  () => queue.scanFile({ path: file, body, mode: '100644' });

const divergence = { index: -1 };
tracker.scanLexicalSourceComments(source, file, () => {}, () => {}, divergence);
for (let index = 0; index < 2; index += 1) assert.equal(scan().length, expected);
global.gc();
const duration = [];
for (let index = 0; index < 5; index += 1) {
  const start = performance.now();
  assert.equal(scan().length, expected);
  duration.push(performance.now() - start);
}
duration.sort((left, right) => left - right);
process.stdout.write(JSON.stringify({
  revision, placement, mode, bytes: body.length, markers: expected,
  firstDivergenceOffset: divergence.index, medianMs: duration[2], samplesMs: duration,
  maxRssKiB: process.resourceUsage().maxRSS,
}) + '\n');
