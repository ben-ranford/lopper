'use strict';

const { setTimeout: delay } = require('node:timers/promises');

const MERGE_ROUTE = '/repos/{owner}/{repo}/pulls/{pull_number}/merge-async';
const REQUEST_ID = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const MAX_POLLS = 3;

// The async endpoint also merges open PRs below the requested PR. Only the
// bottom of a stack can be authorized by a single queue ticket.
function assertStackBase(pull, input) {
  const { stack, base } = pull;
  if (stack?.position !== 1 || ![stack.id, stack.number, stack.size].every(
    value => Number.isSafeInteger(value) && value > 0,
  )) {
    throw new Error('Only the bottom pull request of a valid stack can be merged.');
  }
  if (pull.number !== input.pullNumber || base?.sha !== input.baseSHA ||
      stack.base?.ref !== input.baseRef || stack.base?.sha !== input.baseSHA) {
    throw new Error('Stack base does not match the audited branch and revision.');
  }
}

function pendingId(details, head) {
  if (typeof details?.uuid !== 'string' || !REQUEST_ID.test(details.uuid) ||
      details.expected_head_sha !== head || details.merge_method !== 'squash' ||
      details.merge_action !== 'default' || details.bypass_rules !== false) {
    throw new Error('Pending stack merge does not match the guarded squash request.');
  }
  return details.uuid;
}

async function requestMerge(github, target, sha) {
  try {
    const { data } = await github.request(`PUT ${MERGE_ROUTE}`, {
      ...target, sha, merge_method: 'squash', merge_action: 'default', bypass_rules: false,
    });
    return data;
  } catch (error) {
    // A previous run can still be processing. Only follow the same request.
    if (error.status !== 409 || error.response?.data?.status !== 'pending') throw error;
    return error.response.data;
  }
}

async function mergeStackBase(input, original, current) {
  assertStackBase(original, input);
  assertStackBase(current, input);
  if (current.stack.id !== original.stack.id || current.stack.number !== original.stack.number ||
      current.stack.size !== original.stack.size) {
    throw new Error('Stack identity changed during the queue audit.');
  }

  const { github, owner, repo, pullNumber, headSHA } = input;
  const target = { owner, repo, pull_number: pullNumber };
  const result = await requestMerge(github, target, headSHA);
  if (result?.status !== 'pending') return mergeOutcome(result);

  const uuid = pendingId(result.details, headSHA);
  for (let attempt = 0; attempt < MAX_POLLS; attempt++) {
    if (attempt > 0) await delay(1000);
    const { data } = await github.request(`GET ${MERGE_ROUTE}/{uuid}`, { ...target, uuid });
    if (data?.status !== 'pending') return mergeOutcome(data);
    if (pendingId(data.details, headSHA) !== uuid) {
      throw new Error('GitHub changed the pending merge request ID.');
    }
  }
  return 'pending';
}

function mergeOutcome(result) {
  if (result?.status === 'enqueued') return 'enqueued';
  const sha = result?.details?.sha;
  if (result?.status !== 'merged' || typeof sha !== 'string' || !/^[0-9a-f]{40}$/.test(sha)) {
    throw new Error('GitHub did not confirm the asynchronous stack merge.');
  }
  return 'merged';
}

module.exports = { mergeStackBase };
