'use strict';

// Only load this module and its provenance adapter from the protected snapshot.
// CI artifacts and job names remain untrusted evidence, never executable code.
const https = require('node:https');
const { assertForkProducer } = require('./suppression_provenance.js');

const WORKFLOW_PATH = '.github/workflows/ci.yml';
const MAX_ARCHIVE_BYTES = 8 * 1024 * 1024;
const TIMEOUT_MS = 15000;
const PAGE_SIZE = 100;
const { JOB_NAME: stableLocator, artifactStepID } = require('./reuse_suppression_locator');
const LOCATOR_PREFIX = 'suppression-artifact-';
const PRODUCER_JOB = 'verify-checks';
const ARTIFACT_WINDOW_FAILURE = 'Suppression provenance: artifact is outside the selected producer attempt';
const STACK_DEPTH = 16;
const NONTERMINAL = new Set(['queued', 'in_progress', 'waiting', 'pending', 'requested']);

class EvidenceError extends Error {}

class CIDeferred extends Error {
  constructor(snapshot, reason, run) {
    super(`Reuse suppression: CI verification deferred (${reason})`);
    this.code = 'REUSE_CI_DEFERRED';
    this.deferred = Object.freeze({
      version: 2, snapshot, reason, runId: run?.id ?? null, runAttempt: run?.run_attempt ?? null,
    });
  }
}

function requireEvidence(condition, message) {
  if (!condition) throw new EvidenceError(`Reuse suppression: ${message}`);
}

function positiveID(value) {
  return Number.isSafeInteger(value) && value > 0;
}

function inputs(context, snapshot) {
  const fields = ['version', 'repository', 'repository_id', 'head_repository_id', 'pull_number', 'base', 'head', 'base_ref', 'policy_source'];
  requireEvidence(snapshot && Object.keys(snapshot).length === fields.length && fields.every((key) => Object.hasOwn(snapshot, key)), 'invalid snapshot fields');
  requireEvidence(snapshot.version === 2, 'invalid snapshot version');
  const repo = context?.repo;
  requireEvidence(['owner', 'repo'].every((key) => typeof repo?.[key] === 'string' && /^[A-Za-z0-9_.-]+$/.test(repo[key])), 'invalid repository');
  requireEvidence(snapshot.repository === `${repo.owner}/${repo.repo}`, 'repository mismatch');
  requireEvidence(['repository_id', 'head_repository_id', 'pull_number'].every((key) => positiveID(snapshot[key])), 'invalid snapshot IDs');
  requireEvidence(['head', 'base', 'policy_source'].every((key) => typeof snapshot[key] === 'string' && /^[a-f0-9]{40}$/.test(snapshot[key])), 'invalid snapshot commits');
  requireEvidence(typeof snapshot.base_ref === 'string' && snapshot.base_ref.length > 0, 'invalid base ref');
  return { repo: { owner: repo.owner, repo: repo.repo }, snapshot: Object.freeze({ ...snapshot }) };
}

async function collectPages(method, parameters, key, maximum) {
  const result = [];
  let expected;
  for (let page = 1; page <= Math.ceil(maximum / PAGE_SIZE); page += 1) {
    const { data } = await method({ ...parameters, per_page: PAGE_SIZE, page });
    requireEvidence(Number.isSafeInteger(data?.total_count) && data.total_count >= 0 && data.total_count <= maximum, 'invalid or excessive result count');
    expected ??= data.total_count;
    requireEvidence(expected === data.total_count, 'result count changed during pagination');
    const entries = data[key];
    requireEvidence(Array.isArray(entries) && entries.length <= PAGE_SIZE, 'invalid result page');
    result.push(...entries);
    requireEvidence(result.length <= expected, 'inconsistent result count');
    if (result.length === expected) return result;
    requireEvidence(entries.length === PAGE_SIZE, 'incomplete result page');
  }
  throw new EvidenceError('Reuse suppression: pagination limit reached');
}

function matchingPull(run, snapshot) {
  const pulls = run.pull_requests;
  requireEvidence(Array.isArray(pulls) && pulls.length > 0, 'producer has no pull request association');
  const matches = pulls.filter((pull) => pull.number === snapshot.pull_number);
  requireEvidence(matches.length <= 1, 'ambiguous pull request association');
  return matches[0];
}

function assertRunIdentity(run, workflow, snapshot) {
  requireEvidence(positiveID(run?.id) && positiveID(run.run_attempt), 'invalid producer ID or attempt');
  requireEvidence(run.workflow_id === workflow.id && run.path === WORKFLOW_PATH && run.name === 'ci', 'producer workflow mismatch');
  requireEvidence(run.event === 'pull_request' && run.head_sha === snapshot.head, 'producer event or head mismatch');
  requireEvidence(run.repository?.id === snapshot.repository_id && run.head_repository?.id === snapshot.head_repository_id, 'producer repository mismatch');
}

function assertSelectedIdentity(run, workflow, snapshot) {
  assertRunIdentity(run, workflow, snapshot);
  const pull = matchingPull(run, snapshot);
  requireEvidence(pull?.head?.sha === snapshot.head && pull.base?.sha === snapshot.base && pull.base?.ref === snapshot.base_ref &&
    pull.head?.repo?.id === snapshot.head_repository_id && pull.base?.repo?.id === snapshot.repository_id, 'producer pull request snapshot mismatch');
}

async function assertLiveSnapshot(github, repo, snapshot) {
  const { data: repository } = await github.rest.repos.get(repo);
  requireEvidence(repository?.id === snapshot.repository_id && typeof repository.full_name === 'string' &&
    repository.full_name.toLowerCase() === snapshot.repository.toLowerCase() &&
    typeof repository.default_branch === 'string', 'live repository mismatch');
  const { data: pull } = await github.rest.pulls.get({ ...repo, pull_number: snapshot.pull_number });
  requireEvidence(pull?.number === snapshot.pull_number && pull.state === 'open' &&
    pull.base?.sha === snapshot.base && pull.head?.sha === snapshot.head && pull.base?.ref === snapshot.base_ref &&
    pull.base?.repo?.id === snapshot.repository_id && pull.head?.repo?.id === snapshot.head_repository_id &&
    typeof pull.base.repo.full_name === 'string' &&
    pull.base.repo.full_name.toLowerCase() === snapshot.repository.toLowerCase(), 'live pull request snapshot mismatch');
  const { data: target } = await github.rest.git.getRef({ ...repo, ref: `heads/${snapshot.base_ref}` });
  requireEvidence(target?.object?.sha === snapshot.base, 'protected target changed');
  if (repository.default_branch === snapshot.base_ref) {
    requireEvidence(snapshot.policy_source === snapshot.base, 'protected policy changed');
  } else {
    const { data: policy } = await github.rest.git.getRef({ ...repo, ref: `heads/${repository.default_branch}` });
    requireEvidence(policy?.object?.sha === snapshot.policy_source, 'protected policy changed');
    await assertStackParent(github, repo, snapshot, repository.default_branch);
  }
}

async function assertStackParent(github, repo, snapshot, defaultBranch) {
  requireEvidence(snapshot.head_repository_id === snapshot.repository_id, 'stack head must belong to the protected repository');
  const parents = await openParents(github, repo);
  const seen = new Set([snapshot.pull_number]);
  let target = { ref: snapshot.base_ref, sha: snapshot.base };
  for (let depth = 0; depth < STACK_DEPTH; depth += 1) {
    // Only the direct target is bound to an exact SHA; ancestors prove the chain to the default branch is live.
    const matches = parents.filter(pull => pull.state === 'open' && !seen.has(pull.number) &&
      pull.head?.ref === target.ref && (target.sha === null || pull.head?.sha === target.sha) &&
      pull.head?.repo?.id === snapshot.repository_id && pull.base?.repo?.id === snapshot.repository_id);
    requireEvidence(matches.length === 1, 'stack requires one unique live open parent');
    if (matches[0].base?.ref === defaultBranch) return;
    seen.add(matches[0].number);
    target = { ref: matches[0].base?.ref, sha: null };
  }
  throw new EvidenceError('Reuse suppression: stack exceeds its supported depth');
}

async function openParents(github, repo) {
  const result = [];
  for (let page = 1; page <= 100; page += 1) {
    const { data } = await github.rest.pulls.list({ ...repo, state: 'open', per_page: 100, page });
    requireEvidence(Array.isArray(data) && data.length <= 100, 'invalid parent inventory');
    result.push(...data);
    if (data.length < 100) return result;
  }
  throw new EvidenceError('Reuse suppression: parent inventory exceeded its bound');
}

function requireCurrentEpoch(run, previous) {
  requireEvidence(run.id > previous.id || (run.id === previous.id && run.run_attempt >= previous.run_attempt), 'producer epoch regressed');
}

function requireSuccessfulProducer(current, selected, previous, snapshot) {
  requireCurrentEpoch(current, selected);
  if (previous) requireCurrentEpoch(current, previous);
  const pending = NONTERMINAL.has(current.status) && current.conclusion === null;
  requireEvidence(pending || (current.status === 'completed' && current.conclusion === 'success'), 'latest producer is not successful');
  const knownSuccessful = [selected, previous].some((prior) => prior?.id === current.id &&
    prior.run_attempt === current.run_attempt && prior.status === 'completed' && prior.conclusion === 'success');
  requireEvidence(!(pending && knownSuccessful),
    'successful producer became nonterminal without a new attempt');
  if (current.run_attempt > selected.run_attempt ||
      (previous && (current.id !== previous.id || current.run_attempt !== previous.run_attempt))) {
    throw new CIDeferred(snapshot, 'superseded', current);
  }
  if (pending) throw new CIDeferred(snapshot, 'pending', current);
}

async function latestProducer(github, repo, snapshot, previous) {
  await assertLiveSnapshot(github, repo, snapshot);
  const { data: workflow } = await github.rest.actions.getWorkflow({ ...repo, workflow_id: 'ci.yml' });
  requireEvidence(positiveID(workflow?.id) && workflow.path === WORKFLOW_PATH && workflow.name === 'ci', 'unexpected CI workflow');
  requireEvidence(!previous || workflow.id === previous.workflow_id, 'CI workflow changed');
  // GitHub caps filtered workflow-run searches at 1,000 results. Fail if the
  // complete set cannot be inspected rather than falling back to older evidence.
  const runs = await collectPages(github.rest.actions.listWorkflowRuns, { ...repo, workflow_id: 'ci.yml', head_sha: snapshot.head, event: 'pull_request' }, 'workflow_runs', 1000);
  let selected;
  const seen = new Set();
  for (const run of runs) {
    assertRunIdentity(run, workflow, snapshot);
    requireEvidence(!seen.has(run.id), 'duplicate producer run');
    seen.add(run.id);
    if (!selected || run.id > selected.id) selected = run;
  }
  if (!selected) {
    requireEvidence(!previous, 'producer disappeared during verification');
    throw new CIDeferred(snapshot, 'registration');
  }
  const forkWithoutAssociation = (run) => snapshot.head_repository_id !== snapshot.repository_id &&
    Array.isArray(run.pull_requests) && run.pull_requests.length === 0;
  // The inventory can omit fork associations. Bind the selected run using its
  // authenticated detail response before accepting its status or artifacts.
  if (!forkWithoutAssociation(selected)) assertSelectedIdentity(selected, workflow, snapshot);
  if (previous) requireEvidence(selected.id >= previous.id, 'producer epoch regressed');
  const { data: current } = await github.rest.actions.getWorkflowRun({ ...repo, run_id: selected.id });
  assertRunIdentity(current, workflow, snapshot);
  requireEvidence(current.id === selected.id, 'producer changed during selection');
  if (forkWithoutAssociation(current)) {
    await assertForkProducer(github, repo, current, {
      repoId: snapshot.repository_id, headRepoId: snapshot.head_repository_id, pullNumber: snapshot.pull_number,
      policySHA: snapshot.policy_source, baseSHA: snapshot.base, headSHA: snapshot.head,
    });
  } else {
    assertSelectedIdentity(current, workflow, snapshot);
  }
  requireSuccessfulProducer(current, selected, previous, snapshot);
  // Keep the selected generation immutable across adapter work and rereads.
  return Object.freeze({ ...current });
}

function locatorID(job, run) {
  requireEvidence(typeof job.name === 'string', 'invalid job name');
  if (job.name !== stableLocator && !job.name.startsWith(LOCATOR_PREFIX)) return undefined;
  const match = /^suppression-artifact-([1-9]\d*)$/.exec(job.name);
  const id = job.name === stableLocator ? artifactStepID(job) : match && Number(match[1]);
  requireEvidence(positiveID(id), 'invalid artifact locator');
  requireEvidence(job.run_id === run.id && job.run_attempt === run.run_attempt && job.head_sha === run.head_sha, 'locator producer mismatch');
  requireEvidence(job.status === 'completed' && job.conclusion === 'success', 'artifact locator is not successful');
  return id;
}

function jobTime(value) {
  const time = typeof value === 'string' ? Date.parse(value) : Number.NaN;
  requireEvidence(Number.isFinite(time), 'invalid producer job time');
  return value;
}

// A partial rerun carries successful jobs and their artifact into the new
// attempt, so the artifact window is bound to the jobs this attempt lists as
// its producer and locator rather than to the attempt's own start time.
async function artifactLocator(github, repo, run) {
  const jobs = await collectPages(github.rest.actions.listJobsForWorkflowRunAttempt, { ...repo, run_id: run.id, attempt_number: run.run_attempt }, 'jobs', 10000);
  const locators = jobs.filter((job) => locatorID(job, run) !== undefined);
  requireEvidence(locators.length === 1, 'missing or ambiguous artifact locator');
  const producers = jobs.filter((job) => job.name === PRODUCER_JOB);
  requireEvidence(producers.length === 1, 'missing or ambiguous artifact producer job');
  const [producer] = producers;
  const [locator] = locators;
  requireEvidence(producer.run_id === run.id && producer.run_attempt === run.run_attempt && producer.head_sha === run.head_sha &&
    producer.status === 'completed' && producer.conclusion === 'success', 'artifact producer job is not successful');
  const window = { windowStart: jobTime(producer.started_at), windowEnd: jobTime(producer.completed_at) };
  const completed = Date.parse(window.windowEnd);
  requireEvidence(Date.parse(window.windowStart) <= completed && completed <= Date.parse(jobTime(locator.completed_at)), 'invalid producer job window');
  return { artifactId: locatorID(locator, run), window };
}

function signedArchiveURL(location) {
  let url;
  try {
    url = new URL(location);
  } catch {
    throw new EvidenceError('Reuse suppression: invalid artifact redirect');
  }
  const allowedHost = ['.blob.core.windows.net', '.githubusercontent.com'].some((suffix) => url.hostname.endsWith(suffix));
  requireEvidence(url.protocol === 'https:' && allowedHost && !url.username && !url.password && !url.port && !url.hash, 'untrusted artifact redirect');
  return url;
}

function readArchive(response, resolve, reject) {
  const declared = response.headers['content-length'];
  if (declared !== undefined && (!/^\d+$/.test(declared) || Number(declared) > MAX_ARCHIVE_BYTES)) {
    response.destroy();
    reject(new EvidenceError('Reuse suppression: excessive archive size'));
    return;
  }
  const chunks = [];
  let size = 0;
  response.on('data', (chunk) => {
    size += chunk.length;
    if (size > MAX_ARCHIVE_BYTES) {
      response.destroy();
      reject(new EvidenceError('Reuse suppression: excessive archive size'));
      return;
    }
    chunks.push(chunk);
  });
  response.on('end', () => {
    if (size === 0 || (declared !== undefined && size !== Number(declared))) {
      reject(new EvidenceError('Reuse suppression: incomplete archive'));
    } else {
      resolve(Buffer.concat(chunks, size));
    }
  });
}

function requestArtifact(url, headers, redirect, get = https.get) {
  return new Promise((resolve, reject) => {
    const request = get(url, { headers, timeout: TIMEOUT_MS }, (response) => {
      response.on('error', () => reject(new EvidenceError('Reuse suppression: artifact response failed')));
      response.on('aborted', () => reject(new EvidenceError('Reuse suppression: artifact response aborted')));
      if (redirect && response.statusCode === 302) {
        const location = response.headers.location;
        resolve(location);
        response.destroy();
      } else if (!redirect && response.statusCode === 200) {
        readArchive(response, resolve, reject);
      } else {
        response.destroy();
        reject(new EvidenceError('Reuse suppression: unexpected artifact response'));
      }
    });
    request.on('error', () => reject(new EvidenceError('Reuse suppression: artifact request failed')));
    request.on('timeout', () => request.destroy(new Error('artifact request timeout')));
    // An absolute deadline also bounds peers that keep an idle timeout alive.
    const deadline = setTimeout(() => {
      request.destroy();
      reject(new EvidenceError('Reuse suppression: artifact deadline exceeded'));
    }, TIMEOUT_MS);
    request.on('close', () => clearTimeout(deadline));
  });
}

async function downloadArchive(repo, artifactId, token, request = requestArtifact) {
  requireEvidence(typeof token === 'string' && token.length > 0 && !/[\r\n]/.test(token), 'missing artifact token');
  const url = new URL(`https://api.github.com/repos/${encodeURIComponent(repo.owner)}/${encodeURIComponent(repo.repo)}/actions/artifacts/${artifactId}/zip`);
  const location = await request(url, { Authorization: `Bearer ${token}`, Accept: 'application/vnd.github+json', 'User-Agent': 'lopper-reuse-verifier', 'X-GitHub-Api-Version': '2022-11-28' }, true);
  // Never forward the API credential to artifact storage, nor follow a second
  // redirect. A signed URL is data and is not included in any diagnostic.
  return request(signedArchiveURL(location), { 'User-Agent': 'lopper-reuse-verifier' }, false);
}

function receiptFor(snapshot, run, artifactId) {
  return { version: 2, policySHA: snapshot.policy_source, headSHA: snapshot.head, baseSHA: snapshot.base, runId: run.id, runAttempt: run.run_attempt, artifactId, suppressionCount: 0 };
}

function assertReceipt(receipt, expected) {
  const keys = Object.keys(expected);
  requireEvidence(receipt && Object.keys(receipt).length === keys.length && keys.every((key) => receipt[key] === expected[key]), 'adapter receipt mismatch');
}

// Dependency substitution exists only in this private test factory. Workflow
// callers cannot choose an adapter or downloader through their input object.
function createVerifier(loadVerifier = () => require('./suppression_provenance.js'), download = downloadArchive) {
  async function verifyReuseSuppression({ github, context, snapshot: supplied, token }) {
    try {
      const { repo, snapshot } = inputs(context, supplied);
      const run = await latestProducer(github, repo, snapshot);
      const { artifactId, window } = await artifactLocator(github, repo, run);
      const archive = await download(repo, artifactId, token);
      const expected = { policySHA: snapshot.policy_source, repoId: snapshot.repository_id, headRepoId: snapshot.head_repository_id, pullNumber: snapshot.pull_number, headSHA: snapshot.head, baseSHA: snapshot.base, runId: run.id, runAttempt: run.run_attempt, ...window };
      const adapter = loadVerifier();
      let receipt;
      try {
        receipt = await adapter({ github, context: { repo }, expected, artifactId, archive });
      } catch (error) {
        if (error?.message === ARTIFACT_WINDOW_FAILURE) throw new EvidenceError(ARTIFACT_WINDOW_FAILURE);
        if (typeof adapter.isDeferred !== 'function' || !adapter.isDeferred(error)) throw error;
        // Only the protected adapter's private type can request this reread.
        // A real artifact, source or adapter failure is never reclassified.
        requireEvidence(error.producer.workflow_id === run.workflow_id, 'CI workflow changed');
        requireCurrentEpoch(error.producer, run);
        const current = await latestProducer(github, repo, snapshot, error.producer);
        throw new CIDeferred(snapshot, error.reason, current);
      }
      assertReceipt(receipt, receiptFor(snapshot, run, artifactId));
      const current = await latestProducer(github, repo, snapshot, run);
      requireEvidence(JSON.stringify(await artifactLocator(github, repo, current)) === JSON.stringify({ artifactId, window }), 'artifact locator changed');
      return receipt;
    } catch (error) {
      if (error instanceof EvidenceError || error instanceof CIDeferred) throw error;
      throw new EvidenceError('Reuse suppression: evidence could not be verified');
    }
  }
  verifyReuseSuppression.isDeferred = (error) => error instanceof CIDeferred;
  return verifyReuseSuppression;
}

module.exports = createVerifier();
module.exports.testables = { createVerifier, collectPages, signedArchiveURL, requestArtifact, downloadArchive, MAX_ARCHIVE_BYTES };
