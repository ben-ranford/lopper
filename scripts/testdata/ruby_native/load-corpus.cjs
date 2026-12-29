'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');

const digest = bytes => createHash('sha256').update(bytes).digest('hex');
const index = require('./corpus-index.json');
const originalSHA256 = 'a252823ba10c035d48ee9d8ddaf4eba328cd81ea03d3a351a756806ab6ba0832';
assert.equal(index.originalSHA256, originalSHA256);
assert.equal(index.count, 196);
assert.equal(index.shards.length, 20);
const fixtures = [];
for (let i = 0; i < 20; i++) {
  const manifest = index.shards[i];
  assert.equal(manifest.index, i + 1);
  const bytes = readFileSync(join(__dirname, `corpus-${String(i + 1).padStart(2, '0')}.json`));
  assert.equal(digest(bytes), manifest.sha256);
  const chunk = JSON.parse(bytes.toString('utf8'));
  assert.equal(chunk.length, manifest.count);
  fixtures.push(...chunk);
}
const corpus = {
  fixtureRevision: index.fixtureRevision,
  qualificationRevision: index.qualificationRevision,
  archiveRun: index.archiveRun,
  archiveArtifact: index.archiveArtifact,
  fixtures,
};
assert.equal(fixtures.length, 196);
assert.equal(digest(Buffer.from(JSON.stringify(corpus, null, 2) + '\n')), originalSHA256);
module.exports = corpus;
