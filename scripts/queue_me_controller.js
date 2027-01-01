'use strict';

const COMMENT_MARKER = '<!-- queue-me-controller -->';
const DEFAULT_QUEUE_LABEL = 'queue-me';
const PRIORITY_LABEL = 'high-priority';
const MAX_GITHUB_COMMENT_BODY_LENGTH = 60000;
const MAX_QUEUE_IDENTITY_FAILURES = 10;
const MAX_QUEUE_IDENTITY_FAILURE_LENGTH = 240;
const MAX_QUEUE_IDENTITY_COMMITS = 500;
const COMMENT_TRUNCATION_NOTICE = '\n\n_Status message truncated to fit GitHub comment limits._';

function labelName(label) {
  return typeof label === 'string' ? label : label?.name;
}

function hasLabel(pull, queueLabel) {
  return (pull.labels || []).some((label) => labelName(label) === queueLabel);
}

function queuePriority(pull) {
  return Number(hasLabel(pull, PRIORITY_LABEL) || hasLabel(pull, 'security'));
}

function sortQueuedPulls(pulls) {
  return [...pulls].sort((left, right) =>
    queuePriority(right) - queuePriority(left) || left.number - right.number);
}

function isBranchCurrent(comparisonStatus) {
  return comparisonStatus === 'ahead' || comparisonStatus === 'identical';
}

function shortSHA(sha) {
  return typeof sha === 'string' ? sha.slice(0, 10) : 'unknown';
}

function safeError(error) {
  const message = error instanceof Error ? error.message : String(error);
  return message.replace(/[\r\n]+/g, ' ').replaceAll('`', "'").slice(0, 1200);
}

function safeCommentText(value, maxLength) {
  return String(value).replace(/[\r\n]+/g, ' ').replaceAll('`', "'").slice(0, maxLength);
}

function truncateCommentBody(body) {
  if (body.length <= MAX_GITHUB_COMMENT_BODY_LENGTH) {
    return body;
  }
  return `${body.slice(0, MAX_GITHUB_COMMENT_BODY_LENGTH - COMMENT_TRUNCATION_NOTICE.length)}${COMMENT_TRUNCATION_NOTICE}`;
}

function queuePauseError(message) {
  const error = new Error(message);
  error.queuePauseMessage = message;
  return error;
}

function isBotIdentity(identity) {
  const type = String(identity?.type || '').trim().toLowerCase();
  const login = String(identity?.login || '').toLowerCase();
  const name = String(identity?.name || '').toLowerCase();
  const email = String(identity?.email || '').toLowerCase();
  return (
    type === 'bot' ||
    login.endsWith('[bot]') ||
    name.endsWith('[bot]') ||
    email.includes('[bot]@') ||
    email === 'noreply@github.com'
  );
}

function githubLogin(identity) {
  const login = String(identity?.login || '').trim().toLowerCase();
  if (!login || isBotIdentity(identity)) {
    return '';
  }
  return login;
}

function sameCommitIdentity(commit) {
  const authorLogin = githubLogin(commit?.author);
  const committerLogin = githubLogin(commit?.committer);
  return authorLogin !== '' && authorLogin === committerLogin;
}

function isRenovateAccount(identity) {
  return identity?.login === 'renovate[bot]' &&
    identity?.type === 'Bot' && identity?.id === 29139614;
}

function isRenovatePull(pull) {
  const baseRepo = pull?.base?.repo;
  return isRenovateAccount(pull?.user) && Boolean(baseRepo?.owner?.login && baseRepo?.name) &&
    pull?.head?.repo?.full_name === `${baseRepo.owner.login}/${baseRepo.name}`;
}

function isRenovateGitIdentity(identity) {
  return identity?.name === 'renovate[bot]' &&
    identity?.email === '29139614+renovate[bot]@users.noreply.github.com';
}

function isVerifiedRenovateCommit(commit, pull) {
  if (!isRenovatePull(pull) || !isRenovateAccount(commit?.author) ||
      !isRenovateGitIdentity(commit?.commit?.author) ||
      commit?.commit?.verification?.verified !== true ||
      commit?.commit?.verification?.reason !== 'valid') {
    return false;
  }
  const committer = commit?.commit?.committer;
  return (isRenovateAccount(commit?.committer) && isRenovateGitIdentity(committer)) ||
    (commit?.committer?.login === 'web-flow' && commit?.committer?.type === 'User' &&
      commit?.committer?.id === 19864447 && committer?.name === 'GitHub' &&
      committer?.email === 'noreply@github.com');
}

function isQueueAppAccount(identity, queueAppSlug) {
  return Boolean(queueAppSlug) && identity?.login === `${queueAppSlug}[bot]` &&
    identity?.type === 'Bot';
}

function isQueueBranchUpdateCommit(commit, pull, queueAppSlug) {
  const baseRepo = pull?.base?.repo;
  const appLogin = `${queueAppSlug}[bot]`;
  const rawAuthor = commit?.commit?.author;
  const rawCommitter = commit?.commit?.committer;
  const appEmailSuffix = `+${appLogin}@users.noreply.github.com`;
  const appEmailPrefix = typeof rawAuthor?.email === 'string' &&
    rawAuthor.email.endsWith(appEmailSuffix)
    ? rawAuthor.email.slice(0, -appEmailSuffix.length)
    : '';
  return Boolean(
    queueAppSlug && baseRepo?.owner?.login && baseRepo?.name &&
    pull?.head?.repo?.full_name === `${baseRepo.owner.login}/${baseRepo.name}` &&
    Array.isArray(commit?.parents) && commit.parents.length >= 2 &&
    isQueueAppAccount(commit.author, queueAppSlug) &&
    /^\d+$/.test(appEmailPrefix) && rawAuthor?.name === appLogin &&
    commit?.committer?.login === 'web-flow' && commit?.committer?.type === 'User' &&
    commit?.committer?.id === 19864447 && rawCommitter?.name === 'GitHub' &&
    rawCommitter?.email === 'noreply@github.com' &&
    commit?.commit?.verification?.verified === true &&
    commit?.commit?.verification?.reason === 'valid',
  );
}

function commitIdentityFailure(commit, pull, queueAppSlug) {
  const author = commit?.commit?.author || {};
  const committer = commit?.commit?.committer || {};
  const authorName = String(author.name || '').trim();
  const authorEmail = String(author.email || '').trim();
  const committerName = String(committer.name || '').trim();
  const committerEmail = String(committer.email || '').trim();
  const sha = shortSHA(commit?.sha);

  if (!authorName || !authorEmail || !committerName || !committerEmail) {
    return `${sha}: author and committer metadata must both be present`;
  }
  if (isVerifiedRenovateCommit(commit, pull)) {
    return '';
  }
  if (isQueueBranchUpdateCommit(commit, pull, queueAppSlug)) {
    return '';
  }
  if (isBotIdentity(commit?.author) || isBotIdentity(author)) {
    return `${sha}: author is a bot identity`;
  }
  if (isBotIdentity(commit?.committer) || isBotIdentity(committer)) {
    return `${sha}: committer is a bot identity`;
  }
  const authorLogin = githubLogin(commit?.author);
  const committerLogin = githubLogin(commit?.committer);
  if (!authorLogin || !committerLogin) {
    return `${sha}: cannot prove canonical author and committer GitHub identity`;
  }
  if (!sameCommitIdentity(commit)) {
    return `${sha}: author and committer identities differ`;
  }
  return '';
}

function queueIdentityFailureMessage(failures) {
  const shownFailures = failures
    .slice(0, MAX_QUEUE_IDENTITY_FAILURES)
    .map((failure) => safeCommentText(failure, MAX_QUEUE_IDENTITY_FAILURE_LENGTH));
  const omitted = failures.length - shownFailures.length;
  let omittedSummary = '';
  if (omitted > 0) {
    const omittedFailureNoun = omitted === 1 ? 'failure' : 'failures';
    omittedSummary = `; ${omitted} additional commit identity ${omittedFailureNoun} omitted`;
  }
  return `Queue identity audit failed: PR-unique commits must use the same canonical user author and committer identity or a verified Renovate identity on a same-repository Renovate pull request. Found ${failures.length} failing commit${failures.length === 1 ? '' : 's'}; showing ${shownFailures.length}: ${shownFailures.join('; ')}${omittedSummary}.`;
}

function assertCanonicalCommitIdentity(comparison, pull, queueAppSlug) {
  const commits = comparison?.commits || [];
  if (comparison?.total_commits > commits.length) {
    throw queuePauseError(
      `Queue identity audit failed: GitHub returned ${commits.length} of ${comparison.total_commits} PR-unique commits, so the queue cannot prove canonical author and committer identity.`,
    );
  }
  const failures = commits.map((commit) =>
    commitIdentityFailure(commit, pull, queueAppSlug),
  ).filter(Boolean);
  if (failures.length > 0) {
    throw queuePauseError(queueIdentityFailureMessage(failures));
  }
  if (comparison?.total_commits > MAX_QUEUE_IDENTITY_COMMITS) {
    throw queuePauseError(
      `Queue identity audit failed: ${comparison.total_commits} PR-unique commits exceeds the ${MAX_QUEUE_IDENTITY_COMMITS}-commit audit limit.`,
    );
  }
}

async function ensureQueueLabel(github, owner, repo, name, color, description) {
  try {
    await github.rest.issues.getLabel({ owner, repo, name });
  } catch (error) {
    if (error?.status !== 404) {
      throw error;
    }
    await github.rest.issues.createLabel({
      owner,
      repo,
      name,
      color,
      description,
    });
  }
}

async function pullState(github, owner, repo, number) {
  const result = await github.graphql(
    `query QueuePullState($owner: String!, $repo: String!, $number: Int!) {
      repository(owner: $owner, name: $repo) {
        pullRequest(number: $number) {
          id
          number
          baseRefName
          baseRefOid
          headRefOid
          isDraft
          state
          mergeable
          mergeStateStatus
          autoMergeRequest {
            enabledAt
            mergeMethod
          }
        }
      }
    }`,
    { owner, repo, number },
  );
  return result.repository.pullRequest;
}

function assertExpectedBaseState(state, expectedBaseRefName, expectedBaseRefOid) {
  if (state.baseRefName !== expectedBaseRefName) {
    throw new Error(
      `Pull request base changed from ${expectedBaseRefName} to ${state.baseRefName || 'unknown'} while advancing the queue.`,
    );
  }
  if (state.baseRefOid !== expectedBaseRefOid) {
    throw new Error(
      `Pull request base ${expectedBaseRefName} moved from ${shortSHA(expectedBaseRefOid)} to ${shortSHA(state.baseRefOid)} while advancing the queue.`,
    );
  }
}

async function revalidateBranchUpdate({
  github,
  owner,
  repo,
  pullNumber,
  defaultBranch,
  defaultBranchSHA,
  queueLabel,
  expectedHeadSHA,
  requireSameRepository = true,
}) {
  const [{ data: pull }, { data: branch }] = await Promise.all([
    github.rest.pulls.get({ owner, repo, pull_number: pullNumber }),
    github.rest.repos.getBranch({ owner, repo, branch: defaultBranch }),
  ]);
  if (pull.state !== 'open' || pull.draft || !hasLabel(pull, queueLabel)) {
    throw new Error(`Pull request #${pullNumber} is no longer eligible for the ${queueLabel} queue.`);
  }
  if (pull.base?.ref !== defaultBranch) {
    throw new Error(
      `Pull request base changed from ${defaultBranch} to ${pull.base?.ref || 'unknown'} before updating its branch.`,
    );
  }
  if (requireSameRepository && pull.head?.repo?.full_name !== `${owner}/${repo}`) {
    throw new Error(`Pull request #${pullNumber} no longer has a same-repository branch to update.`);
  }
  if (pull.head?.sha !== expectedHeadSHA) {
    throw new Error(
      `Pull request head moved from ${shortSHA(expectedHeadSHA)} to ${shortSHA(pull.head?.sha)} before updating its branch.`,
    );
  }
  if (branch.commit.sha !== defaultBranchSHA) {
    throw new Error(
      `Default branch ${defaultBranch} moved from ${shortSHA(defaultBranchSHA)} to ${shortSHA(branch.commit.sha)} before updating the pull request branch.`,
    );
  }
  return pull;
}

async function syncStatusComment(
  github,
  owner,
  repo,
  number,
  body,
  { createIfMissing = true } = {},
) {
  const comments = await github.paginate(github.rest.issues.listComments, {
    owner,
    repo,
    issue_number: number,
    per_page: 100,
  });
  const existing = comments.find(
    (comment) =>
      comment.user?.type === 'Bot' &&
      typeof comment.body === 'string' &&
      comment.body.includes(COMMENT_MARKER),
  );
  const nextBody = truncateCommentBody(`${COMMENT_MARKER}\n${body}`);
  if (existing?.body === nextBody) {
    return;
  }
  if (existing) {
    await github.rest.issues.updateComment({
      owner,
      repo,
      comment_id: existing.id,
      body: nextBody,
    });
    return;
  }
  if (!createIfMissing) {
    return;
  }
  await github.rest.issues.createComment({
    owner,
    repo,
    issue_number: number,
    body: nextBody,
  });
}

function followerStatusBody(leaderNumber, { conflictSkipped = false } = {}) {
  const orderingSummary = conflictSkipped
    ? 'Earlier queued pull requests that are not yet eligible are retried after their branches or the base branch change.'
    : 'PRs labeled `high-priority` or `security` go first. Each group advances in ascending PR number order.';
  return `## Queue status\n\nQueued behind #${leaderNumber}. ${orderingSummary}`;
}

function syncFollowerStatuses({
  github,
  owner,
  repo,
  followers,
  leaderNumber,
  eventQueueEntry,
  eventAction,
  conflictSkipped = false,
  disableFollowers = false,
}) {
  // Serialize each follower's mutations: disable its auto-merge before
  // publishing its position, and stop the queue refresh on the first error.
  // Concurrent mutations can also exhaust GitHub's secondary rate limit.
  return followers.reduce((previous, follower) => previous.then(async () => {
    if (disableFollowers) {
      await disableAutoMerge(github, owner, repo, follower.number);
    }
    await syncStatusComment(
      github,
      owner,
      repo,
      follower.number,
      followerStatusBody(leaderNumber, { conflictSkipped }),
      {
        createIfMissing:
          eventQueueEntry?.number === follower.number && eventAction === 'labeled',
      },
    );
  }), Promise.resolve());
}

async function disableAutoMerge(github, owner, repo, number) {
  const state = await pullState(github, owner, repo, number);
  if (!state?.id || !Object.hasOwn(state, 'autoMergeRequest')) {
    throw new Error('Cannot prove whether automatic merge is disabled.');
  }
  if (state.autoMergeRequest === null) {
    return;
  }
  const result = await github.graphql(
    `mutation DisableQueueAutoMerge($pullRequestId: ID!) {
      disablePullRequestAutoMerge(input: { pullRequestId: $pullRequestId }) {
        pullRequest { number autoMergeRequest { enabledAt } }
      }
    }`,
    { pullRequestId: state.id },
  );
  if (result?.disablePullRequestAutoMerge?.pullRequest?.autoMergeRequest !== null) {
    throw new Error('GitHub did not confirm automatic merge revocation.');
  }
}

async function verifyBranchActivityProvenance(
  github,
  pull,
  commits,
  isTrustedActor,
  missingRefMessage,
  missingActivityMessage,
) {
  if (commits.length === 0) {
    return;
  }
  if (!pull.head.ref) {
    throw queuePauseError(missingRefMessage);
  }
  const ref = `refs/heads/${pull.head.ref}`;
  const { data: activities } = await github.request('GET /repos/{owner}/{repo}/activity', {
    owner: pull.base.repo.owner.login,
    repo: pull.base.repo.name,
    ref,
    per_page: 100,
    direction: 'desc',
  });
  const trustedHeads = new Set((Array.isArray(activities) ? activities : [])
    .filter((activity) => activity?.ref === ref && isTrustedActor(activity?.actor) &&
      ['push', 'force_push', 'branch_creation'].includes(activity?.activity_type))
    .map((activity) => activity.after));
  if (commits.some((commit) => !commit.sha || !trustedHeads.has(commit.sha))) {
    throw queuePauseError(missingActivityMessage);
  }
}

async function verifyRenovateProvenance(github, pull, commits) {
  const renovateCommits = commits.filter((commit) => isVerifiedRenovateCommit(commit, pull));
  await verifyBranchActivityProvenance(
    github,
    pull,
    renovateCommits,
    isRenovateAccount,
    'Queue identity audit failed: missing Renovate branch reference.',
    'Queue identity audit failed: cannot prove Renovate pushed every bot commit from the latest 100 branch activities. Ask Renovate to rebase this pull request.',
  );
}

async function verifyQueueBranchUpdateProvenance(github, pull, commits, queueAppSlug) {
  const updateCommits = commits.filter((commit) =>
    isQueueBranchUpdateCommit(commit, pull, queueAppSlug),
  );
  await verifyBranchActivityProvenance(
    github,
    pull,
    updateCommits,
    (actor) => isQueueAppAccount(actor, queueAppSlug),
    'Queue identity audit failed: missing pull request branch reference for queue update provenance.',
    'Queue identity audit failed: cannot prove GitHub recorded the queue App pushing every branch-update commit from the latest 100 branch activities.',
  );
}

async function verifyHeadForQueue(
  github,
  pull,
  defaultBranchSHA,
  queueAppSlug,
) {
  const comparisonRequest = {
    owner: pull.base.repo.owner.login,
    repo: pull.base.repo.name,
    basehead: `${defaultBranchSHA}...${pull.head.sha}`,
    per_page: 100,
  };
  const { data: firstComparison } = await github.rest.repos.compareCommitsWithBasehead({
    ...comparisonRequest,
    page: 1,
  });
  if (firstComparison.total_commits > MAX_QUEUE_IDENTITY_COMMITS) {
    throw queuePauseError(
      `Queue identity audit failed: ${firstComparison.total_commits} PR-unique commits exceeds the ${MAX_QUEUE_IDENTITY_COMMITS}-commit audit limit.`,
    );
  }
  const commits = [...(firstComparison.commits || [])];
  let page = 2;
  while (commits.length < firstComparison.total_commits) {
    const { data: comparisonPage } = await github.rest.repos.compareCommitsWithBasehead({
      ...comparisonRequest,
      page,
    });
    page += 1;
    commits.push(...(comparisonPage.commits || []));
    if (!comparisonPage.commits?.length) {
      break;
    }
  }
  const comparison = { ...firstComparison, commits };
  assertCanonicalCommitIdentity(comparison, pull, queueAppSlug);
  await verifyRenovateProvenance(github, pull, commits);
  await verifyQueueBranchUpdateProvenance(github, pull, commits, queueAppSlug);
  if (isBranchCurrent(comparison.status)) {
    return { headSHA: pull.head.sha, needsCurrentBase: false };
  }
  return { headSHA: pull.head.sha, needsCurrentBase: true };
}

async function mergeNow(github, pullRequestId, expectedHeadOid) {
  return github.graphql(
    `mutation MergeQueuedPull($pullRequestId: ID!, $expectedHeadOid: GitObjectID!) {
      mergePullRequest(input: {
        pullRequestId: $pullRequestId
        expectedHeadOid: $expectedHeadOid
        mergeMethod: SQUASH
      }) {
        pullRequest { number merged mergedAt }
      }
    }`,
    { pullRequestId, expectedHeadOid },
  );
}

async function submitGuardedMerge(input, pullRequestId, pull, branchGuard) {
  if (pull.stack != null) {
    // Only the final advance job has the protected checkout and can submit a merge.
    const { mergeStackBase } = require('./queue_me_stack');
    const current = await revalidateBranchUpdate(branchGuard);
    return mergeStackBase(input, pull, current);
  }
  const merged = await mergeNow(input.github, pullRequestId, input.headSHA);
  if (merged?.mergePullRequest?.pullRequest?.merged !== true) {
    throw new Error('GitHub did not confirm the guarded squash merge.');
  }
  return 'merged';
}

async function reconcileEventPull({
  github,
  context,
  owner,
  repo,
  queueLabel,
  defaultBranch,
  eventPull,
}) {
  if (!eventPull || context.eventName !== 'pull_request_target') {
    return;
  }
  if (
    context.payload.action === 'unlabeled' &&
    context.payload.label?.name === queueLabel
  ) {
    await disableAutoMerge(github, owner, repo, eventPull.number);
    await syncStatusComment(
      github,
      owner,
      repo,
      eventPull.number,
      `## Queue status\n\nRemoved from \`${queueLabel}\`; automatic merge is disabled.`,
    );
    return;
  }
  if (!hasLabel(eventPull, queueLabel) || eventPull.base?.ref === defaultBranch) {
    return;
  }
  await disableAutoMerge(github, owner, repo, eventPull.number);
  await syncStatusComment(
    github,
    owner,
    repo,
    eventPull.number,
    `## Queue status\n\nQueue paused: the base changed to \`${eventPull.base?.ref || 'unknown'}\`. Automatic merge is disabled because \`${queueLabel}\` pull requests must target \`${defaultBranch}\`.`,
  );
}

async function verifyQueueCI(input, expectedIntent) {
  const { collectCIIntent } = require('./queue_me_ci_intent');
  const { verifyCI } = require('./queue_me_ci');
  const intent = await collectCIIntent(input);
  if (expectedIntent && JSON.stringify(intent) !== JSON.stringify(expectedIntent)) {
    throw new Error('Queue intent changed before CI revalidation; retry with fresh evidence.');
  }
  let ci;
  let waiting;
  try {
    ci = await verifyCI({ ...input, ciNotBefore: intent.ciNotBefore });
  } catch (error) {
    if (!require('./queue_me_ci').isWaiting(error)) throw error;
    waiting = error;
  }
  const currentIntent = await collectCIIntent(input);
  if (JSON.stringify(currentIntent) !== JSON.stringify(intent)) {
    throw new Error('Queue or metadata intent changed while auditing CI; retry with fresh evidence.');
  }
  if (waiting) throw waiting;
  return { intent, ci };
}

async function verifyQueueEvidence(input) {
  const { verifySuppressions } = require('./queue_me_suppressions');
  const { verifyReviews } = require('./queue_me_reviews');
  const { verifySonar } = require('./queue_me_sonar');
  const ci = await verifyQueueCI(input);
  const { verifySharedReuse } = require('./queue_me_reuse');
  const sharedReuse = await verifySharedReuse(input, ci);
  const suppressions = await verifySuppressions(input);
  await verifyReviews(input);
  const sonar = await verifySonar(input);
  const reviews = await verifyReviews(input);
  return { headSHA: input.headSHA, baseSHA: input.baseSHA, ci, suppressions, sonar, reviews, sharedReuse };
}

async function revalidateQueueEvidence(input, evidence) {
  const ci = await verifyQueueCI(input, evidence.ci.intent);
  if (JSON.stringify(ci.intent) !== JSON.stringify(evidence.ci.intent)) {
    throw new Error('Queue intent changed during the audit; retry with fresh evidence.');
  }
  require('./queue_me_ci').assertUnchangedCI(evidence.ci.ci, ci.ci);
  const { verifyReviews } = require('./queue_me_reviews');
  await verifyReviews(input);
  const { verifySharedReuse } = require('./queue_me_reuse');
  const sharedReuse = await verifySharedReuse(input, ci);
  if (JSON.stringify(sharedReuse) !== JSON.stringify(evidence.sharedReuse)) {
    throw new Error('Shared reuse review or producer evidence changed; retry with fresh evidence.');
  }
  const { verifySonar } = require('./queue_me_sonar');
  if (JSON.stringify(await verifySonar(input)) !== JSON.stringify(evidence.sonar)) {
    throw new Error('Sonar analysis or inventory changed during the audit; retry with fresh evidence.');
  }
  const { collectCIIntent } = require('./queue_me_ci_intent');
  if (JSON.stringify(await collectCIIntent(input)) !== JSON.stringify(ci.intent)) {
    throw new Error('Queue intent changed during shared reuse validation; retry with fresh evidence.');
  }
}

async function mergeVerifiedQueuedPull({
  github, owner, repo, candidate, defaultBranch, defaultBranchSHA, update,
  queueLabel, trustedPolicySHA, verifyEvidence, revalidateEvidence, queueProof,
}) {
  const input = {
    github, owner, repo, pullNumber: candidate.number,
    headSHA: update.headSHA, baseSHA: defaultBranchSHA,
    baseRef: defaultBranch, trustedPolicySHA, queueLabel, queueProof,
  };
  let evidence;
  try {
    evidence = await verifyEvidence(input);
    if (evidence?.headSHA !== update.headSHA || evidence?.baseSHA !== defaultBranchSHA) {
      throw new Error('Queue evidence does not match the audited head and base.');
    }
  } catch (error) {
    await disableAutoMerge(github, owner, repo, candidate.number);
    await syncStatusComment(github, owner, repo, candidate.number,
      `## Queue status\n\nQueue paused: exact-head evidence is not ready. Auto-merge remains disabled.\n\n\`${safeError(error)}\``);
    return;
  }
  try {
    await revalidateEvidence(input, evidence);
    const branchGuard = {
      github, owner, repo, pullNumber: candidate.number, defaultBranch,
      defaultBranchSHA, queueLabel, expectedHeadSHA: update.headSHA,
      requireSameRepository: false,
    };
    const pull = await revalidateBranchUpdate(branchGuard);
    const state = await pullState(github, owner, repo, candidate.number);
    if (state.headRefOid !== update.headSHA) {
      throw new Error(`Pull request head moved from ${shortSHA(update.headSHA)} to ${shortSHA(state.headRefOid)} while advancing the queue.`);
    }
    assertExpectedBaseState(state, defaultBranch, defaultBranchSHA);
    if (state.state !== 'OPEN' || state.isDraft || state.autoMergeRequest) {
      throw new Error('Pull request eligibility changed while collecting queue evidence.');
    }
    const auditSummary = `Head \`${shortSHA(update.headSHA)}\` contains current \`${defaultBranch}\` and passed the PR-unique commit identity audit, every intended CI/platform job, exact-head Sonar, review-thread, and suppression audits.`;
    if (state.mergeable !== 'MERGEABLE' || state.mergeStateStatus !== 'CLEAN') {
      await syncStatusComment(github, owner, repo, candidate.number,
        `## Queue status\n\n${auditSummary}\n\nWaiting for GitHub's existing repository requirements. Auto-merge remains disabled; every retry collects fresh evidence.`);
      return;
    }
    // Revalidate shared mutable review/producer/pair evidence at the last
    // supported boundary, after the ordinary final live eligibility reads.
    await revalidateEvidence(input, evidence);
    const outcome = await submitGuardedMerge(input, state.id, pull, branchGuard);
    if (outcome !== 'merged') {
      await syncStatusComment(github, owner, repo, candidate.number,
        `## Queue status\n\n${auditSummary}\n\nStack merge is ${outcome}. Waiting for GitHub to confirm completion.`);
      return;
    }
    await syncStatusComment(github, owner, repo, candidate.number,
      `## Queue status\n\n${auditSummary}\n\nGitHub accepted the exact-head guarded squash merge after all repository requirements passed.`);
  } catch (error) {
    // A writer may have manually enabled auto-merge during the audit. Never
    // leave a retained request behind when this run invalidates its evidence.
    await disableAutoMerge(github, owner, repo, candidate.number);
    await syncStatusComment(github, owner, repo, candidate.number,
      `## Queue status\n\nQueue paused before the guarded squash merge.\n\n\`${safeError(error)}\``);
    if (require('./queue_me_ci').isWaiting(error) || require('./queue_me_reuse').isDeferred(error)) return;
    throw error;
  }
}

// CI/reuse audit refusals pause this candidate like identity pauses; other errors still fail the run.
async function pauseRefusedCandidate(github, owner, repo, pullNumber, hasFollower, error) {
  if (!error?.queuePauseMessage) throw error;
  await disableAutoMerge(github, owner, repo, pullNumber);
  const retrySummary = hasFollower ? ' The queue will continue with the next queued pull request.' : '';
  // Pause text can embed candidate-controlled CI job names; keep it inert inside a code span.
  await syncStatusComment(github, owner, repo, pullNumber,
    `## Queue status\n\nQueue paused: the CI or reuse audit refused this pull request.${retrySummary}\n\n\`${safeCommentText(error.queuePauseMessage, 1200)}\``);
  return hasFollower;
}

// Advance may merge only the prepared ticket, and only when every queued pull ahead
// of it is exactly the set prepare already handled; otherwise it merges nothing.
function boundTicket(queued, ticket) {
  const { predecessors, ...proofTicket } = ticket;
  const index = queued.findIndex((pull) => pull.number === proofTicket.snapshot?.pull_number);
  const current = queued.slice(0, Math.max(index, 0)).map((pull) => pull.number);
  if (index < 0 || !Array.isArray(predecessors) || JSON.stringify(predecessors) !== JSON.stringify(current)) {
    return null;
  }
  return { number: queued[index].number, ticket: proofTicket };
}

async function advanceQueuedPull({
  github,
  owner,
  repo,
  candidate,
  defaultBranch,
  defaultBranchSHA,
  queueLabel,
  queueAppSlug,
  hasFollower,
  predecessors,
  trustedPolicySHA,
  verifyEvidence,
  revalidateEvidence,
  queueProof,
  onCandidate,
}) {
  if (candidate.draft) {
    await syncStatusComment(
      github,
      owner,
      repo,
      candidate.number,
      '## Queue status\n\nQueue paused: the next queued pull request is still a draft.',
    );
    return false;
  }
  let update;
  try {
    update = await verifyHeadForQueue(github, candidate, defaultBranchSHA, queueAppSlug);
  } catch (error) {
    await disableAutoMerge(github, owner, repo, candidate.number);
    const pauseMessage = error?.queuePauseMessage ||
      `GitHub could not compare this pull request with \`${defaultBranch}\` for the queue identity audit.`;
    const retrySummary = hasFollower
      ? ' The queue will continue with the next queued pull request.'
      : '';
    await syncStatusComment(
      github,
      owner,
      repo,
      candidate.number,
      `## Queue status\n\nQueue paused: ${pauseMessage}${retrySummary}\n\n\`${safeError(error)}\``,
    );
    return true;
  }
  if (update.needsCurrentBase) {
    if (candidate.head.repo?.full_name !== `${owner}/${repo}`) {
      await syncStatusComment(
        github,
        owner,
        repo,
        candidate.number,
        `## Queue status\n\nQueue paused: this pull request branch is behind \`${defaultBranch}\` and belongs to a fork, so the queue cannot update it. Update the branch in its source repository and the queue will retry the identity audit.`,
      );
      return true;
    }
    try {
      await revalidateBranchUpdate({
        github,
        owner,
        repo,
        pullNumber: candidate.number,
        defaultBranch,
        defaultBranchSHA,
        queueLabel,
        expectedHeadSHA: update.headSHA,
      });
      await github.rest.pulls.updateBranch({
        owner,
        repo,
        pull_number: candidate.number,
        expected_head_sha: update.headSHA,
      });
    } catch (error) {
      await disableAutoMerge(github, owner, repo, candidate.number);
      await syncStatusComment(
        github,
        owner,
        repo,
        candidate.number,
        `## Queue status\n\nQueue paused while updating this pull request branch with current \`${defaultBranch}\`.\n\n\`${safeError(error)}\``,
      );
      return true;
    }
    const retrySummary = hasFollower
      ? 'The queue will continue with the next queued pull request. This pull request will be retried after GitHub updates its head and the queue reruns the identity audit.'
      : 'The queue will retry after GitHub updates the head and reruns the identity audit.';
    await syncStatusComment(
      github,
      owner,
      repo,
      candidate.number,
      `## Queue status\n\nGitHub is updating this pull request branch with current \`${defaultBranch}\`. The queue will wait for the updated head to pass its identity audit before collecting fresh merge evidence. ${retrySummary}`,
    );
    return true;
  }
  if (onCandidate) {
    try {
      await onCandidate({ github, owner, repo, pullNumber: candidate.number,
        headSHA: update.headSHA, baseSHA: defaultBranchSHA, baseRef: defaultBranch,
        trustedPolicySHA, queueLabel }, predecessors);
    } catch (error) {
      return pauseRefusedCandidate(github, owner, repo, candidate.number, hasFollower, error);
    }
    return false;
  }
  await mergeVerifiedQueuedPull({
    github,
    owner,
    repo,
    candidate,
    defaultBranch,
    defaultBranchSHA,
    update,
    queueLabel,
    trustedPolicySHA,
    verifyEvidence,
    revalidateEvidence,
    queueProof,
  });
  return false;
}

async function disarmQueuedPulls(github, owner, repo, pulls, failures) {
  await pulls.reduce((previous, pull) => previous.then(async () => {
    try {
      await disableAutoMerge(github, owner, repo, pull.number);
    } catch (error) {
      failures.push(`#${pull.number}: ${safeError(error)}`);
    }
  }), Promise.resolve());
  if (failures.length) {
    throw new Error(`Queue reconciliation failed; no admission attempted. ${failures.join('; ')}`);
  }
}

async function runController({
  github,
  context,
  core,
  queueAppSlug = process.env.QUEUE_APP_SLUG,
  trustedPolicySHA = process.env.TRUSTED_CONTROLLER_REF,
  verifyEvidence = verifyQueueEvidence,
  revalidateEvidence = revalidateQueueEvidence,
  queueProof,
  onCandidate,
}) {
  const queueLabel = process.env.QUEUE_LABEL || DEFAULT_QUEUE_LABEL;
  const { owner, repo } = context.repo;
  const { data: repository } = await github.rest.repos.get({ owner, repo });
  const defaultBranch = repository.default_branch;
  const eventPull = context.payload.pull_request;
  const reconciliationFailures = [];
  await reconcileEventPull({
    github,
    context,
    owner,
    repo,
    queueLabel,
    defaultBranch,
    eventPull,
  }).catch((error) => {
    reconciliationFailures.push(`Event PR #${eventPull?.number}: ${safeError(error)}`);
  });

  const pulls = await github.paginate(github.rest.pulls.list, {
    owner,
    repo,
    state: 'open',
    sort: 'created',
    direction: 'asc',
    per_page: 100,
  });
  const labeled = pulls.filter((pull) => hasLabel(pull, queueLabel));
  // Revoke every retained request before any expensive audit, including
  // followers and retargeted PRs that no longer belong in this queue.
  await disarmQueuedPulls(github, owner, repo, labeled, reconciliationFailures);
  await ensureQueueLabel(github, owner, repo, queueLabel, '1D76DB',
    'Verify exact-head evidence and squash-merge in deterministic PR order');
  await ensureQueueLabel(github, owner, repo, PRIORITY_LABEL, 'D93F0B',
    'Move queued PRs ahead of regular entries without bypassing checks');
  const queued = sortQueuedPulls(labeled.filter((pull) => pull.base?.ref === defaultBranch));
  if (queued.length === 0) {
    core.notice(`No open ${defaultBranch} pull requests carry the ${queueLabel} label.`);
    return;
  }

  const eventQueueEntry = eventPull && queued.find((pull) => pull.number === eventPull.number);
  const { data: branch } = await github.rest.repos.getBranch({
    owner,
    repo,
    branch: defaultBranch,
  });

  if (!trustedPolicySHA || trustedPolicySHA !== branch.commit.sha) {
    await queued.reduce((previous, candidate) => previous.then(() =>
      syncStatusComment(github, owner, repo, candidate.number,
        '## Queue status\n\nQueue paused: trusted policy is not from the current default-branch revision. Auto-merge is disabled; retry from current main.')), Promise.resolve());
    return;
  }

  // Pulls the prepare job paused ahead of the ticket were disarmed above and keep their status comment.
  const bound = !onCandidate && queueProof?.ticket ? boundTicket(queued, queueProof.ticket) : undefined;
  if (bound === null) {
    core.notice('The prepared queue ticket no longer matches the queued pull requests ahead of it; nothing was merged.');
    return;
  }
  if (bound) queueProof = { ...queueProof, ticket: bound.ticket };
  for (const [index, candidate] of queued.entries()) {
    if (bound && candidate.number !== bound.number) continue;
    const shouldAdvance = await advanceQueuedPull({
      github,
      owner,
      repo,
      candidate,
      defaultBranch,
      defaultBranchSHA: branch.commit.sha,
      queueLabel,
      queueAppSlug,
      hasFollower: index + 1 < queued.length,
      predecessors: queued.slice(0, index).map((pull) => pull.number),
      trustedPolicySHA,
      verifyEvidence,
      revalidateEvidence,
      queueProof,
      onCandidate,
    });
    if (!shouldAdvance) {
      // Followers behind the selected (or paused-on-draft) candidate were
      // never individually visited by this loop, so their auto-merge and
      // status comment are synced exactly once here -- syncing the full
      // remaining suffix on every skipped candidate above would cost
      // O(queue length squared) GitHub API calls for a long queue with
      // several unready entries in a row.
      await syncFollowerStatuses({
        github,
        owner,
        repo,
        followers: queued.slice(index + 1),
        leaderNumber: candidate.number,
        eventQueueEntry,
        eventAction: context.payload.action,
        conflictSkipped: index > 0,
        disableFollowers: false,
      });
      return;
    }
  }

  core.notice('Every queued pull request is waiting for a clean queue identity audit after a base branch update.');
}

async function prepareQueue(options) {
  let ticket;
  await runController({ ...options, onCandidate: async (input, predecessors) => {
    const { prepareCandidate } = require('./queue_me_reuse');
    const prepared = await prepareCandidate(input);
    ticket = prepared.ticket && { ...prepared.ticket, predecessors };
    if (['WAITING', 'BLOCKED'].includes(prepared.readiness.state)) {
      const message = prepared.readiness.state === 'BLOCKED' ? 'Blocked by current CI.' : 'Waiting for current CI.';
      await syncStatusComment(input.github, input.owner, input.repo, input.pullNumber,
        `## Queue status\n\n${message} Auto-merge remains disabled.\n\n${prepared.readiness.reasons.join('\n\n')}`);
    }
  } });
  return ticket;
}

module.exports = runController;
module.exports.prepareQueue = prepareQueue;
module.exports.testables = {
  assertCanonicalCommitIdentity,
  commitIdentityFailure,
  hasLabel,
  isBranchCurrent,
  isBotIdentity,
  labelName,
  queueIdentityFailureMessage,
  safeError,
  shortSHA,
  sortQueuedPulls,
  truncateCommentBody,
  verifyHeadForQueue,
  verifyQueueEvidence,
};
