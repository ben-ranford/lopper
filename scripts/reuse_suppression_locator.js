'use strict';

const JOB_NAME = 'suppression-evidence';
const PREFIX = 'suppression-artifact-';

// The successful validation step carries the artifact ID while the job keeps a
// stable check name across cancellation and reruns. Ignore setup and teardown.
function artifactStepID(job) {
  if (!Array.isArray(job.steps)) return undefined;
  const markers = job.steps.filter((step) => typeof step?.name === 'string' && step.name.startsWith(PREFIX));
  if (markers.length !== 1) return undefined;
  const [step] = markers;
  if (step.status !== 'completed' || step.conclusion !== 'success' ||
      !Number.isSafeInteger(step.number) || step.number <= 0) return undefined;
  const id = Number(step.name.slice(PREFIX.length));
  return Number.isSafeInteger(id) && id > 0 && step.name === PREFIX + id ? id : undefined;
}

module.exports = { JOB_NAME, artifactStepID };
