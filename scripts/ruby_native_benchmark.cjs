'use strict';

const assert = require('node:assert/strict');
const { performance } = require('node:perf_hooks');
const tracker = require('./inline_suppression_tracker.js').testables;
const queue = require('./queue_me_suppressions.js').testables;
const place = process.argv[2];
const mode = process.argv[3];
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
assert.ok(Object.hasOwn(bodies, place));
assert.ok(['provider', 'full', 'queue'].includes(mode));
const source = setup + bodies[place] + marker + '\n';
const body = Buffer.from(source);
const counts = { unaffected: 1, early: 2, late: 2, many: 501, quoted: 2 };
const expected = counts[place];
const childPeaks = [];
function scan() {
  if (mode === 'full') return tracker.scanFullFileMarkers(source, 'fixture.rb').length;
  if (mode === 'queue') return queue.scanFile({ path: 'fixture.rb', body, mode: '100644' }).length;
  const evidence = tracker.classifyRubyInlineComments(source);
  assert.equal(evidence.status, 'classified');
  childPeaks.push(evidence.peakRssKiB);
  return tracker.nativeRubyMarkerIndexes(source, 'fixture.rb', evidence).size;
}
for (let i = 0; i < 2; i++) assert.equal(scan(), expected);
global.gc();
const samples = [];
for (let i = 0; i < 5; i++) {
  const start = performance.now();
  assert.equal(scan(), expected);
  samples.push(performance.now() - start);
}
samples.sort((a, b) => a - b);
process.stdout.write(JSON.stringify({
  placement: place, mode, bytes: body.length, markers: expected,
  medianMs: samples[2], maxParentRssKiB: process.resourceUsage().maxRSS,
  maxChildRssKiB: childPeaks.length ? Math.max(...childPeaks) : null,
}) + '\n');
