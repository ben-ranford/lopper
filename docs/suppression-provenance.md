# Trusted suppression provenance

Issue #1606 requires both reliable producer scheduling and trusted verification.
The required CI aggregate already waits for its producer and downloads that
producer's exact current-run artifact ID. It does not search by artifact name
across runs or start a separate artifact-wait deadline before production finishes.

This same-run handoff replaces the timestamp correlation raised in #1749. The
aggregate reads its producer's result through `needs.verify-checks.result` and
its exact artifact locator through `needs.verify-checks.outputs.pr_report_artifact_id`.
A failed or cancelled producer fails the aggregate's first gate without searching
for another same-head run. The remaining tracking-issue wait shares an 18-minute,
30-second deadline from the verify job's first step, leaving 90 seconds before the
aggregate's 20-minute timeout to report the result.

The protected adapter takes its independently authenticated run ID and attempt
from its caller. Producer `created_at` and PR `updated_at` do not select that run;
artifact timestamps still validate the selected attempt's evidence window. Tests
cover current and stale outcomes on either side of a consumer start timestamp,
including a different run with identical head and timestamps. These are local
acceptance proofs of the existing implementation, not a new hosted handoff or a
claim that PR-editable workflow code is trusted.

The producer now writes explicit v1 evidence even for a clean scan. Aggregate
`verify` rejects missing, malformed, oversized or symlinked evidence before its
independent diff checks. For Go, Ruby, JavaScript, TypeScript, C, C++ and Rust,
the aggregate reads the classifier from the exact pull request base commit.
It applies that classifier to GitHub's complete source blobs and checks the
marked lines against GitHub's diff. The read-only aggregate has no checkout.
These checks are still in PR-editable workflow code.

The C and C++ scan receives source paths and content without compiler flags.
For `.c` and `.h`, it keeps modern preprocessing-number tokens when the
following character token closes. It checks the older C interpretation when
the next apostrophe would open an unterminated token. It also recognizes
legacy trigraph continuations inside ordinary quoted literals and retains
physical line numbers. A block comment uses a trigraph continuation in its
closing delimiter when the modern scan finds no close. A valid modern close
takes precedence when the dialect cannot be determined from the source path.
Within a plain C string on one line, the scanner can use a complete legacy
escape where the modern reading leaves an open quote. It keeps the modern
reading for complete string tokens.
For C sources and headers that use legacy spellings, the queue checks
unresolved quoted spans with its existing independent comment walk. Complete
tokens keep their lexical classification. Compiler-mode selection for files
with more than one valid interpretation is tracked in #2107.

## Read-only adapter

`scripts/suppression_provenance.js` exports `verifySuppressionProvenance` for an
immutable, trusted caller. The caller supplies an authenticated GitHub client,
repository context, the exact producer artifact ID and downloaded archive bytes,
and this independently established expected snapshot:

```javascript
const expected = {
  repoId,
  headRepoId,
  pullNumber,
  headSHA,
  baseSHA,
  runId,
  runAttempt,
};
await verifySuppressionProvenance({ github, context, expected, artifactId, archive });
```

Do not take these identities from artifact contents or candidate-controlled
configuration. Both the adapter and its invocation must come from the reviewed,
immutable trusted source selected by the enforcement workflow. The adapter cannot
prove its own caller or protect a workflow that can omit the call.

The adapter checks GitHub's producer run, workflow, pull request and artifact
metadata against that snapshot. Only a completed successful pull-request run of
the repository's `ci.yml` workflow is eligible. The artifact must match the exact
run and head, repository identities, expected name and digest, and be unexpired.
An old completion or newer attempt cannot substitute for the selected run. The
[#1817 lifecycle repair](https://github.com/ben-ranford/lopper/pull/1817) defers an
authenticated newer CI attempt without returning a receipt. Invalid artifact
bytes, terminal failures and same-attempt success-to-pending contradictions still
fail; the later successful attempt must supply fresh protected verification.

The archive is bounded data. It is never extracted or executed. The reader accepts
only the known regular report files, rejects duplicate or unsafe entries and
requires explicit valid suppression evidence. Any recorded suppression fails the
strict policy; tracking metadata is not an exception.

The adapter retrieves `scripts/inline_suppression_tracker.js` through GitHub at the
exact expected base SHA and runs its existing read-only recomputation against
GitHub's diff. Candidate source, artifact-supplied code and issue-author names are
not trusted implementations. This recomputation detects suppressions omitted from
the producer document. The PR snapshot and producer attempt are checked again
before success. Temporary trusted source is removed after use.

Detection scope remains the base detector's recognized markers on changed lines.
The current detector does not recognize ShellCheck directives or inspect every
unchanged file. A repository-wide zero-suppression policy, including ShellCheck
and legitimate test-fixture handling, needs the broader queue-policy audit.

The current base exposes recomputation under `testables`; the adapter uses that
existing export without changing the tracker or duplicating its lexer. A future
export rename must update the trusted caller and adapter together.

## Activation boundary

This adapter has no workflow trigger, check publisher, credentials or repository
settings mutations. It is invoked by the protected reuse controller and queue
consumer described in [reuse enforcement](reuse-enforcement.md). Do not restore the deleted
standalone suppression polling workflow or create a competing check publisher.
Binding a check name merely to the shared GitHub Actions App does not identify
which workflow supplied it.

The selected review policy is explicit agent review and signoff bound to the exact
head and base, using the existing authenticated identity.
[#1606 closed](https://github.com/ben-ranford/lopper/issues/1606#issuecomment-5971166507)
on the recorded late-CI completion and protected artifact-provenance control.
The broader #1612 acceptance work remains separate, including real-fork proof
and automatic lifecycle recovery. Local fixtures and green PR CI do not establish
those remaining cases, and the existing non-atomic status-correction limitation
remains documented in [reuse enforcement](reuse-enforcement.md).

Relevant GitHub contracts: [artifact metadata and download API](https://docs.github.com/en/rest/actions/artifacts),
[workflow-run metadata](https://docs.github.com/en/rest/actions/workflow-runs), and
[required status-check sources](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets#require-status-checks-to-pass-before-merging).
