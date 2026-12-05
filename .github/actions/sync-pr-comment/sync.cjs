'use strict';

const { readFile } = require('node:fs/promises');

function booleanInput(value, name) {
  if (value === 'true') return true;
  if (value === 'false') return false;
  throw new Error(`Invalid ${name} input`);
}

function hasMarkerOnFirstLine(body, marker) {
  return body === marker || body.startsWith(marker + '\n') || body.startsWith(marker + '\r\n');
}

async function readInputs(inputs) {
  const pullNumber = Number(inputs.COMMENT_PULL_NUMBER);
  if (!Number.isSafeInteger(pullNumber) || pullNumber < 1) {
    throw new Error('Invalid pull request number');
  }
  const marker = inputs.COMMENT_MARKER;
  if (typeof marker !== 'string' || !marker.trim()) throw new Error('A comment marker is required');
  if (/[\r\n]/.test(marker)) throw new Error('The comment marker must be a single line');
  const enabled = booleanInput(inputs.COMMENT_ENABLED, 'enabled');
  const checkOpen = booleanInput(inputs.COMMENT_CHECK_OPEN, 'check-open');
  const body = enabled ? await readFile(inputs.COMMENT_BODY_FILE, 'utf8') : '';
  if (enabled && !hasMarkerOnFirstLine(body, marker)) {
    throw new Error('The comment body must start with its marker on a line of its own');
  }

  return { pullNumber, marker, enabled, checkOpen, body };
}

async function isPullOpen(github, repo, pullNumber, info) {
  const { data } = await github.rest.pulls.get({ ...repo, pull_number: pullNumber });
  if (data.state === 'open') return true;
  const reason = data.merged || data.merged_at ? 'was merged' : 'was not open';
  info(`Pull request #${pullNumber} ${reason} before comment mutation; skipping.`);
  return false;
}

async function matchingComments(github, issue, marker) {
  const comments = await github.paginate(github.rest.issues.listComments, { ...issue, per_page: 100 });
  return comments.filter(comment =>
    comment.user?.type === 'Bot' && typeof comment.body === 'string' && hasMarkerOnFirstLine(comment.body, marker)
  );
}

async function removeComment(issues, repo, id, listMatches) {
  try {
    await issues.deleteComment({ ...repo, comment_id: id });
  } catch (error) {
    // Another publisher can remove the same duplicate after pagination.
    if (error.status !== 404 || (await listMatches()).some(comment => comment.id === id)) throw error;
  }
}

async function syncComment(github, repo, inputs, info = console.info) {
  const { pullNumber, marker, enabled, checkOpen, body } = await readInputs(inputs);
  const issue = { ...repo, issue_number: pullNumber };
  const issues = github.rest.issues;
  const listMatches = () => matchingComments(github, issue, marker);
  let matches = await listMatches();
  const canWrite = () => !checkOpen || isPullOpen(github, repo, pullNumber, info);

  if (enabled && !matches.length) {
    if (!await canWrite()) return;
    await issues.createComment({ ...issue, body });
    matches = await listMatches();
    if (matches.length < 2) return;
  }
  if (enabled) {
    if (!await canWrite()) return;
    const first = matches.shift();
    await issues.updateComment({ ...repo, comment_id: first.id, body });
  }
  await matches.reduce(async (previous, duplicate) => {
    if (!await previous || !await canWrite()) return false;
    await removeComment(issues, repo, duplicate.id, listMatches);
    return true;
  }, Promise.resolve(true));
}

module.exports = { syncComment };
