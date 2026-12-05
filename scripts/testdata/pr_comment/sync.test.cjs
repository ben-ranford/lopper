'use strict';
const assert = require('node:assert/strict');
const { mkdtemp, rm, writeFile } = require('node:fs/promises');
const { tmpdir } = require('node:os');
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
    if (method === options.fail) throw Object.assign(new Error(method + ' failed'), { status: options.status });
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

test('matches only bot comments with the exact marker on their first line', async () => {
  const otherReports = [
    { ...bot(1), body: '<!-- other report -->\n`' + marker + '`' },
    { ...bot(2), body: '<!-- other report -->\n' + marker },
    { ...bot(3), body: marker + ' suffix\nOther report.' },
    { ...bot(4), body: ' ' + marker },
    { ...bot(5), body: marker + '\rOther report.' },
  ];
  const marked = [{ ...bot(6), body: marker }, { ...bot(7), body: marker + '\r\nReport.' }, bot(8)];
  const enabled = fixture([otherReports, marked]);
  await enabled.run();
  assert.deepEqual(enabled.calls, [
    ['update', { ...repo, comment_id: 6, body }],
    ['delete', { ...repo, comment_id: 7 }],
    ['delete', { ...repo, comment_id: 8 }],
  ]);

  const disabled = fixture([otherReports, marked]);
  await disabled.run({ COMMENT_ENABLED: 'false' });
  assert.deepEqual(disabled.calls, marked.map(({ id }) => ['delete', { ...repo, comment_id: id }]));
});

test('requires the outgoing marker to fill the first line', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'marked-comment-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const file = join(dir, 'body.md');
  for (const outgoing of ['`' + marker + '`', 'Heading\n' + marker, marker + ' suffix\nReport.', marker + '\rReport.']) {
    await writeFile(file, outgoing);
    const f = fixture([[bot(1)]]);
    await assert.rejects(f.run({ COMMENT_BODY_FILE: file }), { message: 'The comment body must start with its marker on a line of its own' });
    assert.deepEqual(f.calls, []);
  }
  for (const outgoing of [marker, marker + '\nReport.', marker + '\r\nReport.']) {
    await writeFile(file, outgoing);
    const f = fixture([[bot(1)]]);
    await f.run({ COMMENT_BODY_FILE: file });
    assert.deepEqual(f.calls, [['update', { ...repo, comment_id: 1, body: outgoing }]]);
  }
});

test('rejects multiline markers even when publishing is disabled', async () => {
  for (const invalid of [marker + '\nReport.', marker + '\rReport.', marker + '\r\nReport.']) {
    const f = fixture([[bot(1)]]);
    await assert.rejects(f.run({ COMMENT_MARKER: invalid, COMMENT_ENABLED: 'false' }), {
      message: 'The comment marker must be a single line',
    });
    assert.deepEqual(f.calls, []);
  }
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

test('keeps a deletion error when the duplicate still exists', async () => {
  const f = fixture([[bot(1), bot(2)]], { fail: 'delete', status: 404 });
  await assert.rejects(f.run(), { message: 'delete failed' });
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

test('simultaneous creators converge on a single marked comment', async () => {
  const records = [];
  let lists = 0;
  let creates = 0;
  const listed = Promise.withResolvers();
  const created = Promise.withResolvers();
  const issues = {
    listComments() {},
    async createComment({ body }) {
      records.push({ ...bot(++creates), body });
      if (creates === 2) created.resolve();
      await created.promise;
    },
    async updateComment({ comment_id, body }) {
      assert.equal(comment_id, 1);
      records[0].body = body;
    },
    async deleteComment({ comment_id }) {
      const index = records.findIndex(comment => comment.id === comment_id);
      if (index < 0) throw Object.assign(new Error('Already removed'), { status: 404 });
      records.splice(index, 1);
    },
  };
  const github = {
    rest: { issues },
    async paginate() {
      const snapshot = records.slice();
      if (++lists === 2) listed.resolve();
      await listed.promise;
      return snapshot;
    },
  };
  const inputs = {
    COMMENT_PULL_NUMBER: '7', COMMENT_MARKER: marker, COMMENT_BODY_FILE: join(__dirname, 'body.md'),
    COMMENT_CHECK_OPEN: 'false', COMMENT_ENABLED: 'true',
  };
  await Promise.all([syncComment(github, repo, inputs), syncComment(github, repo, inputs)]);
  assert.equal(creates, 2);
  assert.deepEqual(records, [bot(1)]);
});
