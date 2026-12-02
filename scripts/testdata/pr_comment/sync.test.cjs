'use strict';
const assert = require('node:assert/strict');
const { test } = require('node:test');
const { join } = require('node:path');
const { syncComment } = require('../../../.github/actions/sync-pr-comment/sync.cjs');

const repo = { owner: 'example', repo: 'fixture' };
const marker = '<!-- sample -->';
const body = marker + '\nSample report.\n';
const bot = id => ({ id, user: { type: 'Bot' }, body });
function fixture(pages, options = {}) {
  const calls = [];
  const pulls = [...(options.states ?? [])];
  const issue = { ...repo, issue_number: 7 };
  const record = method => async args => {
    calls.push([method, args]);
    if (method === options.fail) throw new Error(method + ' failed');
  };
  const issues = {
    listComments: record('list'), createComment: record('create'),
    updateComment: record('update'), deleteComment: record('delete'),
  };
  const github = {
    rest: { issues, pulls: { async get(args) {
      assert.deepEqual(args, { ...repo, pull_number: 7 });
      const state = pulls.shift();
      assert.ok(state, 'unexpected pull-state request');
      return { data: { state } };
    } } },
    async paginate(method, args) {
      assert.equal(method, issues.listComments);
      assert.deepEqual(args, { ...issue, per_page: 100 });
      if (options.fail === 'list') throw new Error('list failed');
      return pages.flat();
    },
  };
  const inputs = {
    COMMENT_PULL_NUMBER: '7', COMMENT_MARKER: marker, COMMENT_BODY_FILE: join(__dirname, 'body.md'),
    COMMENT_CHECK_OPEN: String(Boolean(options.states)), COMMENT_ENABLED: 'true',
  };
  return { calls, run: overrides => syncComment(github, repo, { ...inputs, ...overrides }) };
}

test('creates a report without changing human comments, other markers or malformed bots', async () => {
  const f = fixture([[{ ...bot(1), user: { type: 'User' } }, { ...bot(2), body: 'another report' }, { ...bot(3), body: null }]]);
  await f.run();
  assert.deepEqual(f.calls, [['create', { ...repo, issue_number: 7, body }]]);
});

test('updates the first match and removes duplicates on later pages', async () => {
  const f = fixture([[bot(2)], [bot(9), bot(10)]]);
  await f.run();
  assert.deepEqual(f.calls, [
    ['update', { ...repo, comment_id: 2, body }],
    ['delete', { ...repo, comment_id: 9 }],
    ['delete', { ...repo, comment_id: 10 }],
  ]);
});

test('disabled reports remove all matches without reading a body file', async () => {
  const f = fixture([[bot(3)], [bot(4)]]);
  await f.run({ COMMENT_ENABLED: 'false', COMMENT_BODY_FILE: '' });
  assert.deepEqual(f.calls, [['delete', { ...repo, comment_id: 3 }], ['delete', { ...repo, comment_id: 4 }]]);
});

test('checks current pull state immediately before create, update and each deletion', async () => {
  for (const [pages, enabled, states, expected] of [
    [[], 'true', ['closed'], []],
    [[bot(1)], 'true', ['closed'], []],
    [[bot(1), bot(2), bot(3), bot(4)], 'true', ['open', 'open', 'closed', 'open'], ['update', 'delete']],
    [[bot(1), bot(2), bot(3)], 'false', ['open', 'closed', 'open'], ['delete']],
  ]) {
    const f = fixture([pages], { states });
    await f.run({ COMMENT_ENABLED: enabled });
    assert.deepEqual(f.calls.map(([method]) => method), expected);
  }
});

test('propagates API failures and stops subsequent writes', async () => {
  for (const [method, rows, expected] of [
    ['list', [], []], ['create', [], ['create']], ['update', [bot(1), bot(2)], ['update']],
    ['delete', [bot(1), bot(2), bot(3)], ['update', 'delete']],
  ]) {
    const f = fixture([rows], { fail: method });
    await assert.rejects(f.run(), { message: method + ' failed' });
    assert.deepEqual(f.calls.map(([action]) => action), expected);
  }
});

test('rejects incomplete inputs before changing comments', async () => {
  for (const [field, value] of [
    ['COMMENT_PULL_NUMBER', '7x'], ['COMMENT_MARKER', ''], ['COMMENT_MARKER', 'unrelated'],
    ['COMMENT_ENABLED', 'unknown'], ['COMMENT_CHECK_OPEN', ''], ['COMMENT_BODY_FILE', ''],
  ]) {
    const f = fixture([[bot(1)]]);
    await assert.rejects(f.run({ [field]: value }));
    assert.deepEqual(f.calls, []);
  }
});
