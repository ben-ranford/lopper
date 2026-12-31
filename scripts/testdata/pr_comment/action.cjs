'use strict';

const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const entry = require(process.argv[2]);

test('the composite step publishes the rendered report to the requested pull', async () => {
  const repo = { owner: 'example', repo: 'fixture' };
  const issue = { ...repo, issue_number: 7 };
  const records = [];
  const body = readFileSync(process.argv[3], 'utf8');
  const checkOpen = process.argv[4];
  assert.match(checkOpen, /^(true|false)$/);
  let pullChecks = 0;
  const pulls = {
    async get(args) {
      assert.deepEqual(args, { ...repo, pull_number: 7 });
      pullChecks += 1;
      return { data: { state: 'open' } };
    },
  };
  const issues = {
    listComments() {},
    async createComment(args) {
      assert.deepEqual(args, { ...issue, body });
      assert.equal(pullChecks, checkOpen === 'true' ? 1 : 0);
      records.push({ id: 10, user: { type: 'Bot' }, body: args.body });
    },
  };
  const github = {
    rest: { issues, pulls },
    async paginate(method, args) {
      assert.equal(method, issues.listComments);
      assert.deepEqual(args, { ...issue, per_page: 100 });
      return records.slice();
    },
  };
  await entry(github, { repo }, { info: console.info });
  assert.equal(records.length, 1);
});
