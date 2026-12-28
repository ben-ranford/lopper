'use strict';

// Queue pause regressions: a CI/reuse audit refusal pauses only its candidate,
// and the advance job merges nothing but the prepared ticket in queue order.
const assert = require('node:assert/strict');
const test = require('node:test');
const runController = require('../../queue_me_controller.js');
const reuse = require('../../queue_me_reuse.js');

const identity = { name: 'ben-ranford', email: '84072202+ben-ranford@users.noreply.github.com' };

function pull(number) {
  return {
    number, node_id: `PR_${number}`, state: 'open', labels: [{ name: 'queue-me' }], draft: false,
    base: { ref: 'main', repo: { name: 'lopper', owner: { login: 'octo' } } },
    head: { sha: `head-${number}`, ref: `queue-me-${number}`, repo: { full_name: 'octo/lopper' } },
  };
}

function harness(numbers, configure = () => {}) {
  const pulls = numbers.map(pull);
  configure(pulls);
  const baseSHA = pulls[0]?.base.sha ?? 'base-sha';
  const states = new Map(pulls.map(item => [item.number, {
    id: item.node_id, number: item.number, baseRefName: 'main', baseRefOid: baseSHA, headRefOid: item.head.sha,
    isDraft: false, state: 'OPEN', mergeable: 'MERGEABLE', mergeStateStatus: 'CLEAN', autoMergeRequest: null,
  }]));
  const byID = id => [...states.values()].find(state => state.id === id);
  const comments = new Map();
  const calls = { armed: [], merged: [], evidence: [], notices: [] };
  const github = {
    rest: {
      issues: {
        getLabel: async () => {},
        createComment: async ({ issue_number: number, body }) => { comments.set(number, [{ id: number, body, user: { type: 'Bot' } }]); },
        updateComment: async ({ comment_id: id, body }) => { comments.get(id)[0].body = body; },
      },
      pulls: { get: async ({ pull_number: number }) => ({ data: { ...pulls.find(item => item.number === number) } }) },
      repos: {
        get: async () => ({ data: { default_branch: 'main', full_name: 'octo/lopper' } }),
        getBranch: async () => ({ data: { commit: { sha: baseSHA } } }),
        compareCommitsWithBasehead: async () => ({ data: { status: 'ahead', total_commits: 1, commits: [{
          sha: 'head-commit', commit: { author: identity, committer: identity },
          author: { login: 'ben-ranford', type: 'User' }, committer: { login: 'ben-ranford', type: 'User' } }] } }),
      },
    },
    paginate: async (_method, input) => input.issue_number ? comments.get(input.issue_number) || [] : pulls,
    graphql: async (query, variables) => {
      if (query.includes('QueuePullState($owner')) return { repository: { pullRequest: { ...states.get(variables.number) } } };
      if (query.includes('QueuePullStateByID')) return { node: { ...byID(variables.pullRequestId) } };
      if (query.includes('DisableQueueAutoMerge')) {
        byID(variables.pullRequestId).autoMergeRequest = null;
        return { disablePullRequestAutoMerge: { pullRequest: { autoMergeRequest: null } } };
      }
      if (query.includes('ArmQueueAutoMerge')) {
        calls.armed.push(byID(variables.pullRequestId).number);
        return { enablePullRequestAutoMerge: { pullRequest: byID(variables.pullRequestId) } };
      }
      if (query.includes('MergeQueuedPull')) {
        calls.merged.push(byID(variables.pullRequestId).number);
        return { mergePullRequest: { pullRequest: { merged: true } } };
      }
      throw new Error(`unexpected GraphQL operation: ${query}`);
    },
  };
  const args = {
    github, context: { repo: { owner: 'octo', repo: 'lopper' }, eventName: 'workflow_dispatch', payload: {} },
    core: { notice: message => calls.notices.push(message) }, trustedPolicySHA: baseSHA,
    verifyEvidence: async input => { calls.evidence.push(input.pullNumber); return { headSHA: input.headSHA, baseSHA: input.baseSHA }; },
    revalidateEvidence: async () => {},
  };
  return { args, calls, comment: number => comments.get(number)?.[0]?.body || '' };
}

function refuse(t, numbers, message = 'CI audit paused: candidate changes trusted workflow source .github/workflows/ci.yml.') {
  t.mock.method(reuse, 'prepareCandidate', async input => {
    if (numbers.includes(input.pullNumber)) {
      const error = new Error(message);
      error.queuePauseMessage = message;
      throw error;
    }
    return { ticket: { snapshot: { pull_number: input.pullNumber }, intent: {} }, readiness: { state: 'READY', reasons: [] } };
  });
}

const paused = /Queue paused: the CI or reuse audit refused this pull request[^]*`CI audit paused: candidate changes trusted workflow source/;

test('a refused leader is paused and prepare selects its follower', async t => {
  const h = harness([10, 20]);
  refuse(t, [10]);
  const ticket = await runController.prepareQueue(h.args);
  assert.deepEqual(ticket, { snapshot: { pull_number: 20 }, intent: {}, predecessors: [10] });
  assert.match(h.comment(10), paused);
  assert.match(h.comment(10), /continue with the next queued pull request/);
  assert.deepEqual(h.calls.armed, []);
  assert.deepEqual(h.calls.merged, []);
});

test('a refused last queued pull is paused without a ticket', async t => {
  const h = harness([10]);
  refuse(t, [10]);
  assert.equal(await runController.prepareQueue(h.args), undefined);
  assert.match(h.comment(10), paused);
  assert.doesNotMatch(h.comment(10), /next queued pull request/);
  assert.deepEqual(h.calls.merged, []);
});

test('a non-pause preparation error still fails the queue run', async t => {
  const h = harness([10, 20]);
  t.mock.method(reuse, 'prepareCandidate', async () => { throw new Error('controller fault'); });
  await assert.rejects(runController.prepareQueue(h.args), /controller fault/);
});

test('advance verifies and merges only the prepared ticket and keeps the leader pause', async t => {
  const h = harness([10, 20]);
  refuse(t, [10]);
  const ticket = await runController.prepareQueue(h.args);
  const leader = h.comment(10);
  t.mock.restoreAll();
  await runController({ ...h.args, queueProof: { ticket } });
  assert.deepEqual(h.calls.evidence, [20]);
  assert.deepEqual(h.calls.merged, [20]);
  assert.equal(h.calls.armed.includes(10), false);
  assert.equal(h.comment(10), leader);
});

test('advance merges nothing when the queue ahead of the ticket changed or the ticket is malformed', async () => {
  const tickets = [
    { snapshot: { pull_number: 20 }, intent: {}, predecessors: [] },
    { snapshot: { pull_number: 20 }, intent: {}, predecessors: [10, 15] },
    { snapshot: { pull_number: 20 }, intent: {} },
    { snapshot: { pull_number: 30 }, intent: {}, predecessors: [10, 20] },
    { snapshot: { pull_number: '20' }, intent: {}, predecessors: [10] },
    { intent: {}, predecessors: [10] },
  ];
  // Each ticket gets an independent harness, so the runs need no ordering.
  await Promise.all(tickets.map(async ticket => {
    const h = harness([10, 20]);
    await runController({ ...h.args, queueProof: { ticket } });
    assert.deepEqual(h.calls.evidence, []);
    assert.deepEqual(h.calls.merged, []);
    assert.deepEqual(h.calls.armed, []);
    assert.match(h.calls.notices.join('\n'), /nothing was merged/);
  }));
});

test('a newly queued lower-numbered pull blocks the prepared ticket', async t => {
  const prepared = harness([10, 20]);
  refuse(t, [10]);
  const ticket = await runController.prepareQueue(prepared.args);
  t.mock.restoreAll();
  const h = harness([5, 10, 20]);
  await runController({ ...h.args, queueProof: { ticket } });
  assert.deepEqual(h.calls.merged, []);
  assert.deepEqual(h.calls.evidence, []);
});

test('candidate-controlled pause text stays inert in the status comment', async t => {
  const h = harness([10]);
  refuse(t, [10], 'CI audit paused: job `x`\n## @ben-ranford **owned** [link](https://evil.example)');
  await runController.prepareQueue(h.args);
  const body = h.comment(10);
  const code = body.indexOf('`');
  assert.equal((body.match(/`/g) || []).length, 2);
  assert.match(body.slice(code), /^`CI audit paused: job 'x' ## @ben-ranford \*\*owned\*\* \[link\]\(https:\/\/evil\.example\)`$/);
  assert.doesNotMatch(body.slice(0, code), /@ben-ranford/);
});

const STACK_BASE = 'a'.repeat(40);
const STACK_HEAD = 'b'.repeat(40);
const STACK_MERGE = 'c'.repeat(40);
const STACK_REQUEST = '01234567-89ab-4cde-8fab-0123456789ab';

function stackFixture(overrides = {}) {
  return {
    id: 3288042,
    number: 1903,
    position: 1,
    size: 2,
    base: { ref: 'main', sha: STACK_BASE },
    ...overrides,
  };
}

function pendingStackMerge(overrides = {}) {
  return {
    status: 'pending',
    details: {
      message: 'Merge request enqueued.',
      uuid: STACK_REQUEST,
      merge_method: 'squash',
      merge_action: 'default',
      expected_head_sha: STACK_HEAD,
      bypass_rules: false,
      ...overrides,
    },
  };
}

function stackMergeHarness({ stack = stackFixture(), responses = [] } = {}) {
  const h = harness([10, 11], ([leader]) => {
    leader.stack = stack;
    leader.base.sha = STACK_BASE;
    leader.head.sha = STACK_HEAD;
  });
  h.args.context.payload = { action: 'labeled', pull_request: pull(11) };
  const requests = [];
  let revalidations = 0;
  h.args.revalidateEvidence = async () => { revalidations++; };
  h.args.github.request = async (route, input) => {
    requests.push(route.split(' ')[0]);
    assert.equal(input.owner, 'octo');
    assert.equal(input.repo, 'lopper');
    assert.equal(input.pull_number, 10);
    if (route === 'PUT /repos/{owner}/{repo}/pulls/{pull_number}/merge-async') {
      assert.equal(h.calls.evidence.length, 1);
      assert.equal(revalidations, 2);
      assert.equal(input.sha, STACK_HEAD);
      assert.equal(input.merge_method, 'squash');
      assert.equal(input.merge_action, 'default');
      assert.equal(input.bypass_rules, false);
    } else {
      assert.equal(route, 'GET /repos/{owner}/{repo}/pulls/{pull_number}/merge-async/{uuid}');
      assert.equal(input.uuid, STACK_REQUEST);
    }
    assert.equal(h.calls.merged.length, 0);
    assert.doesNotMatch(h.comment(10), /GitHub accepted/);
    assert.ok(responses.length, 'unexpected asynchronous merge request');
    const response = responses.shift();
    if (response instanceof Error) throw response;
    return response;
  };
  return { ...h, requests };
}

function assertStackMergeRequests(h, methods) {
  assert.deepEqual(h.requests, methods);
  assert.deepEqual(h.calls.merged, []);
  assert.deepEqual(h.calls.armed, []);
}

function pendingConflict(options) {
  return Object.assign(new Error('request already pending'), {
    status: 409, response: { data: pendingStackMerge(options) },
  });
}

test('stacked merge tracks the exact request and waits for confirmation', async t => {
  const merged = { status: 200, data: { status: 'merged', details: { sha: STACK_MERGE } } };
  const pending = { status: 202, data: pendingStackMerge() };
  const enqueued = { status: 200, data: { status: 'enqueued' } };
  for (const [name, responses, expected] of [
    ['immediate merge', [merged], /GitHub accepted/],
    ['poll after acceptance', [pending, merged], /GitHub accepted/],
    ['resume after HTTP 409', [pendingConflict(), merged], /GitHub accepted/],
    ['enqueued', [pending, enqueued], /Stack merge is enqueued/],
    ['bounded wait', [pending, pending, pending, pending], /Stack merge is pending/],
  ]) await t.test(name, async () => {
    const methods = responses.map((_, index) => index === 0 ? 'PUT' : 'GET');
    const h = stackMergeHarness({ responses });
    await runController(h.args);
    assertStackMergeRequests(h, methods);
    assert.match(h.comment(10), expected);
    assert.match(h.comment(11), /Queued behind #10/);
  });
});

test('stacked merge refuses a changed pending request identity during polling', async () => {
  const h = stackMergeHarness({ responses: [
    { status: 202, data: pendingStackMerge() },
    { status: 200, data: pendingStackMerge({ uuid: 'fedcba98-7654-4321-8abc-0123456789ab' }) },
  ] });
  await assert.rejects(runController(h.args), /changed the pending merge request ID/);
  assertStackMergeRequests(h, ['PUT', 'GET']);
  assert.doesNotMatch(h.comment(10), /GitHub accepted/);
});

test('stacked merge refuses invalid stack geometry before submitting a request', async (t) => {
  for (const [name, stack] of [
    ['upper PR', stackFixture({ position: 2 })],
    ['missing position', stackFixture({ position: undefined })],
    ['malformed size', stackFixture({ size: 0 })],
    ['wrong base branch', stackFixture({ base: { ref: 'release', sha: STACK_BASE } })],
    ['stale base SHA', stackFixture({ base: { ref: 'main', sha: 'd'.repeat(40) } })],
  ]) await t.test(name, async () => {
    const h = stackMergeHarness({ stack });
    await assert.rejects(runController(h.args));
    assertStackMergeRequests(h, []);
    assert.doesNotMatch(h.comment(10), /GitHub accepted/);
  });
});

test('stack mutation between final REST checks cancels submission', async (t) => {
  for (const [name, stack] of [
    ['position', stackFixture({ position: 2 })],
    ['ID', stackFixture({ id: 3288043 })],
    ['number', stackFixture({ number: 1904 })],
    ['size', stackFixture({ size: 3 })],
    ['removed stack', null],
  ]) await t.test(name, async () => {
    const h = stackMergeHarness();
    const get = h.args.github.rest.pulls.get;
    let reads = 0;
    h.args.github.rest.pulls.get = async (input) => {
      const response = await get(input);
      if (++reads === 2) response.data.stack = stack;
      return response;
    };
    await assert.rejects(runController(h.args));
    assert.equal(reads, 2);
    assertStackMergeRequests(h, []);
    assert.doesNotMatch(h.comment(10), /GitHub accepted/);
  });
});

test('stacked merge refuses pending requests with incompatible options', async (t) => {
  for (const options of [
    { expected_head_sha: 'd'.repeat(40) },
    { merge_method: 'merge' },
    { merge_action: 'direct_merge' },
    { bypass_rules: true },
    { uuid: '../another-pr' },
  ]) await t.test(JSON.stringify(options), async () => {
    const h = stackMergeHarness({ responses: [pendingConflict(options)] });
    await assert.rejects(runController(h.args), /does not match the guarded squash request/);
    assertStackMergeRequests(h, ['PUT']);
    assert.doesNotMatch(h.comment(10), /GitHub accepted/);
  });
});

test('stacked merge refuses failed or malformed completion', async (t) => {
  for (const result of [
    { status: 'failed', details: { message: 'Required status checks failed' } },
    { status: 'merged', details: { message: 'claimed merged with no SHA' } },
    { status: 'unknown', details: { message: 'unknown result' } },
  ]) await t.test(result.status, async () => {
    const h = stackMergeHarness({ responses: [
      { status: 202, data: pendingStackMerge() },
      { status: 200, data: result },
    ] });
    await assert.rejects(runController(h.args), /did not confirm the asynchronous stack merge/);
    assertStackMergeRequests(h, ['PUT', 'GET']);
    assert.doesNotMatch(h.comment(10), /GitHub accepted/);
  });
});
