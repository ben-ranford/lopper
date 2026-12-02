'use strict';

const { readFile } = require('node:fs/promises');

function booleanInput(value, name) {
  if (value === 'true') return true;
  if (value === 'false') return false;
  throw new Error(`Invalid ${name} input`);
}

async function readInputs(inputs) {
  const pullNumber = Number(inputs.COMMENT_PULL_NUMBER);
  if (!Number.isSafeInteger(pullNumber) || pullNumber < 1) {
    throw new Error('Invalid pull request number');
  }
  const marker = inputs.COMMENT_MARKER;
  if (!marker?.trim()) throw new Error('A comment marker is required');
  const enabled = booleanInput(inputs.COMMENT_ENABLED, 'enabled');
  const checkOpen = booleanInput(inputs.COMMENT_CHECK_OPEN, 'check-open');
  const body = enabled ? await readFile(inputs.COMMENT_BODY_FILE, 'utf8') : '';
  if (enabled && !body.includes(marker)) throw new Error('The comment body is missing its marker');

  return { pullNumber, marker, enabled, checkOpen, body };
}

async function isPullOpen(github, repo, pullNumber, info) {
  const { data } = await github.rest.pulls.get({ ...repo, pull_number: pullNumber });
  if (data.state === 'open') return true;
  const reason = data.merged || data.merged_at ? 'was merged' : 'was not open';
  info(`Pull request #${pullNumber} ${reason} before comment mutation; skipping.`);
  return false;
}

async function syncComment(github, repo, inputs, info = console.info) {
  const { pullNumber, marker, enabled, checkOpen, body } = await readInputs(inputs);
  const issue = { ...repo, issue_number: pullNumber };
  const issues = github.rest.issues;
  const comments = await github.paginate(issues.listComments, { ...issue, per_page: 100 });
  const matches = comments.filter(comment =>
    comment.user?.type === 'Bot' && typeof comment.body === 'string' && comment.body.includes(marker)
  );
  const canWrite = () => !checkOpen || isPullOpen(github, repo, pullNumber, info);

  if (enabled) {
    if (!await canWrite()) return;
    if (!matches.length) {
      await issues.createComment({ ...issue, body });
      return;
    }
    const first = matches.shift();
    await issues.updateComment({ ...repo, comment_id: first.id, body });
  }
  await matches.reduce(async (previous, duplicate) => {
    if (!await previous || !await canWrite()) return false;
    await issues.deleteComment({ ...repo, comment_id: duplicate.id });
    return true;
  }, Promise.resolve(true));
}

module.exports = { syncComment };
