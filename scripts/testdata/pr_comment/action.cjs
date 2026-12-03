'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const entry = require(process.argv[2]);

test('the composite step publishes the rendered report to the requested pull', async () => {
  const repo = { owner: 'example', repo: 'fixture' };
  const issue = { ...repo, issue_number: 7 };
  const records = [];
  const body = '<!-- sample -->\nSample report.\n';
  const issues = {
    listComments() {},
    async createComment(args) {
      assert.deepEqual(args, { ...issue, body });
      records.push({ id: 10, user: { type: 'Bot' }, body: args.body });
    },
  };
  const github = {
    rest: { issues },
    async paginate(method, args) {
      assert.equal(method, issues.listComments);
      assert.deepEqual(args, { ...issue, per_page: 100 });
      return records.slice();
    },
  };
  await entry(github, { repo }, { info: console.info });
  assert.equal(records.length, 1);
});
