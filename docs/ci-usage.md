# CI and release workflow

This repository includes these GitHub Actions workflows:

- `.github/workflows/ci.yml`: runs checks on pull requests
- `.github/workflows/queue-me.yml`: serializes pull requests carrying the `queue-me` label, verifies the next pull request in priority order contains current `main` with canonical PR-unique commit identity, and requests an exact-head guarded squash merge only after fresh Sonar, review, suppression, and repository checks pass
- `.github/workflows/release.yml`: release-please-backed stable release workflow. On pushes to `main`, it creates or updates a release PR from Conventional Commits; when that release PR is merged, it creates a draft semver GitHub release, publishes assets, publishes images, optionally publishes the VS Code extension, publishes the draft release, updates the GitHub Action floating tags, and then updates the Homebrew tap with:
  - Linux/Windows artifacts from Ubuntu (cross-compiled with `zig`)
  - Darwin artifact from macOS (native arch)
  - GHCR multi-arch image (`linux/amd64`, `linux/arm64`) tagged with the release tag and `latest`
- `.github/workflows/release-orchestration.yml`: reusable workflow invoked by `release.yml` and `rolling.yml` to build release artifacts and publish GHCR images
- `.github/workflows/release-source-ci.yml`: read-only reusable workflow that validates the exact promoted source before stable or rolling artifact production starts
- `.github/workflows/rolling.yml`: on merge to `main`, publishes a rolling prerelease with Linux/Windows/Darwin build artifacts plus source bundle assets, updates GHCR `rolling`, and updates Homebrew tap formula `lopper-rolling`
- `.github/workflows/docker-ghcr.yml`: manual-only fallback to build/push the GHCR image on demand
- `.github/workflows/memory-profiles.yml`: scheduled/manual alloc-space profiling for the watched hotspot packages (`dotnet`, `rust`, `analysis`, `golang`) with uploaded artifacts and a workflow summary
- `.github/workflows/codeql.yml`: CodeQL for Go, and for JavaScript/TypeScript limited to `extensions/vscode-lopper`, on pull requests, pushes to `main`, and a weekly schedule
- `.github/workflows/dependency-review.yml`: dependency review on pull requests
- `.github/workflows/scorecard.yml`: OpenSSF Scorecard with SARIF upload to code scanning, on pushes to `main`, branch-protection changes, and a weekly schedule

Homebrew tap automation:

- The stable release workflow updates `ben-ranford/homebrew-tap` `Formula/lopper.rb` from the new semver tag.
- The rolling workflow updates `ben-ranford/homebrew-tap` `Formula/lopper-rolling.rb` from the latest rolling tag.
- The tap update step validates with `brew audit --strict --online`, `brew install --build-from-source`, and `brew test lopper` before push.
- Set repository secret `HOMEBREW_TAP_TOKEN` (with write access to `ben-ranford/homebrew-tap`) to enable automatic tap updates.

Stable release automation:

- Release versioning and changelog generation are configured in `release-please-config.json` and tracked in `.release-please-manifest.json`.
- The Go project release notes are generated into the root `CHANGELOG.md`; the VS Code extension keeps its own `extensions/vscode-lopper/CHANGELOG.md`.
- Before updating the release PR, trusted tooling compares the `go.mod` minimum and the extension’s `engines.vscode` requirement with the previous stable tag. Changes get explicit compatibility notes even when the original commit is omitted from the changelog. Repeated refreshes update those notices without duplicating them.
- The current stable version is also synced into `extensions/vscode-lopper/package.json` and `extensions/vscode-lopper/package-lock.json` by the release-please PR.
- Manual `workflow_dispatch` runs accept only a release tag/version, normalize it to the semver tag, validate the tag ref, resolve `refs/tags/<tag>` through the GitHub API, and derive the release source SHA from that immutable tag commit.
- Manual retries only rebuild an existing GitHub release for the selected tag. The workflow reuses the existing published or draft release metadata and fails instead of creating a missing release.
- Release commits should use Conventional Commit prefixes: `fix:` for patch fixes, `preview:` for opt-in feature work that remains on the current patch line, `feat:` for graduated features and minor releases, and any non-preview type with a breaking-change marker (for example `feat!:` or `fix!:`) or a `BREAKING CHANGE:` footer for major releases.
- Release Please includes `preview:` commits under **Preview Features**. Its default versioning treats that custom type as patch, while the separate `feat(flags): graduate ...` PR requests the minor bump.
- CI rejects breaking-change markers, Release Please override/nested-commit directives, and non-preview release-note subjects in preview PR commit messages and descriptions so a preview squash commit cannot escape the patch line.
- Stable releases also publish the first-party action version refs. The release tag, such as `v1.7.0`, is the exact action ref; the workflow force-updates `v1` and `v1.7` to the same release commit for standard GitHub Actions major/minor pinning.
- Set repository secret `RELEASE_PLEASE_TOKEN` to a PAT with contents and pull request write access so release-please-created PRs can trigger normal CI. If it is not configured, the workflow falls back to `MAIN_SYNC_PAT` and then `GITHUB_TOKEN`.

## PR verification performance

PR runs share a concurrency group per workflow and PR number. New pushes, body/title
edits, and label changes cancel superseded runs. Manual dispatches run independently.
The verification summaries and PR report publisher stop when the workflow is cancelled.
For an active run, each summary still requires every dependency to succeed. The queue
and protected reuse check require evidence from the latest PR run.
Metadata triggers remain enabled because regression proof and memory approval depend
on the current PR title, body, and labels. See GitHub's
[concurrency documentation](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#concurrency).

### Parallel verification

The complete verification path retains all checks and invocations, including coverage inside the Makefile
and the later workflow coverage pass. Each build channel has two independent jobs:

| Job | Work |
| --- | --- |
| `verify-tests` / `verify-rolling-tests` | Normal and leak tests, including tagged variants and Python checks (`make ci-tests`) |
| `verify-checks` / `verify-rolling-checks` | Every remaining Makefile CI gate (`make ci-checks`), including race tests, security, benchmarks, build, and coverage |

Linux PR regression proof, memory approval, demo checks, lopper reports, and the
second coverage pass remain in `verify-checks`. Both coverage thresholds and report
publication permissions are unchanged. For positively classified non-code-only changes, applicable steps run within the same job identities; see the [change matrix](../CONTRIBUTING.md#which-checks-run). `verify` and `verify (rolling)` retain their
check names and aggregate the corresponding checks and tests jobs.
The primary `verify` check also requires `regression-proof-windows` on
`windows-latest`, `regression-proof-darwin` on `macos-26`, and
`native-windows-hook-cleanup` on `windows-latest`, each with the same event SHA
and no persisted checkout credentials. When runtime verification is applicable, the native job runs the fixed 16-case
drive/UNC cleanup integration suite and uploads a run/attempt-bound receipt with
its raw test streams, even when setup or cleanup fails. Both aggregates block
when the native job fails, is cancelled, or is skipped.
If a helper fails after the subject tests finish, inspect the owner stderr in the
receipt for the helper name. A collected nonzero exit includes up to 512 bytes
of quoted helper stderr when available.
For share teardown, `SMB share has current users` means the server reported a
nonzero count. `SMB share user count unavailable` means the fixture could not
read a valid count. In either case it retains the share.

For an explicit native Windows fixture root, choose a new directory below an existing local NTFS parent. Before allocation the Windows fixture reads the evidence directory and each existing ancestor of the proposed location by handle. It compares their volume serial numbers and file IDs. The new leaf has no file ID until it exists. Distinct siblings can share a parent. Missing identity information or different drive letters with the same volume serial stop selection before the owner writes the fixture.

Before setup, its self-test exercises the allocator's fixed predicates with
simulated SMB observations and isolated local scratch; it does not provision a
share. Cleanup retains the allocation unless repeated share, current-user,
open-file, client-connection, ACL, and marker-only inventory observations all
pass. These observations are snapshots: the run/attempt-unique share and
current-SID-only access premise still excludes other same-SID actors during
teardown. The helper removes only its authenticated marker and uses a
nonrecursive directory removal; it never force-closes SMB users or recursively
deletes an unexpected child.
They fail if any required execution job fails, is cancelled, or is skipped.
The primary aggregate forwards the exact report artifact ID to the existing
publication job. On hosted pull requests, `verify` also downloads that current-run
artifact and validates suppression tracking with read-only API access. Aggregate
jobs do not check out repository code or execute downloaded artifacts.

Every execution job checks out the same event SHA into its own runner. Go already
parallelizes compilation and packages, so no blanket `make -j` or overlapping test
modes are introduced within a runner. Benchmarks run sequentially in the checks
job. Runtime Python artifact checks run in each execution workspace, including a
final test-workspace check after failures. Local and release `make ci` retain the
original complete prerequisite order.

`Regression-Test: ./package::TestName` declarations keep the same format. CI locates
each exact test function and evaluates its Go filename and build constraints with
the `regressionproof` tag using fixed hosted Linux/Windows amd64 (`amd64.v1`)
and Darwin arm64 (`arm64.v8.0`), gc and cgo enabled contexts. This keeps routing
identical on all hosts. Tests available on Linux run there, followed by Windows
and Darwin for platform-specific declarations. Missing, ambiguous, or unsupported
declarations fail. Each selected proof must compile on the base, fail there, then
pass on the head; a missing or skipped test outcome fails. The tool's ordinary local
invocation still attempts every declaration; `--target-os linux`,
`--target-os windows` and `--target-os darwin` select the corresponding CI partition and require a native
runner whenever that partition contains tests. Native Windows proof uses the hosted
Git for Windows installation at `C:\Program Files\Git\cmd\git.exe` with a sanitized
environment. The Windows job resolves the active Go root after setup; the tool
accepts its absolute executable only under the hosted Go cache on `C:` or `D:`.
It permits setup-go's `C:` to `D:` junction for the identical version and architecture,
and rejects missing executables and unrelated redirected paths.

The two extra test jobs raise the workflow's simultaneously runnable execution jobs
from seven to nine (four verification jobs, two OS smoke jobs, two VS Code smoke
jobs, and Homebrew); native Windows regression proof adds one further job.
Aggregate/report jobs follow their producers. This bounded
split avoids creating one runner job per Makefile target; account-wide runner
limits and concurrent PRs still affect queue time. See GitHub's
[runner specifications](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)
and [concurrency limits](https://docs.github.com/en/actions/reference/limits#job-concurrency-limits-for-github-hosted-runners).

Go module/compiler caches for verification now include `go.sum`, `Makefile`, and
`ci.yml` in their dependency inputs, separating them from smaller smoke caches and
invalidating them when CI tool definitions change. Trusted full-source release CI
uses matching inputs to warm the verification cache from default-branch runs.
Test-only jobs use `ci-tests.yml` instead of `ci.yml` to keep their cache separate.
They install no unused linter/security binaries. `setup-go` caches module downloads
and compiled Go output; it does not cache installed `$GOPATH/bin` binaries.

Five successful runs on September 8–9, 2026 took 25:54–28:48 for `verify` and
22:42–24:06 for `verify (rolling)`. In
[run 34346480732](https://github.com/ben-ranford/lopper/actions/runs/34346480732),
normal/leak tests occupied about 9:16 of the serial path, race tests 5:44, and the
later coverage pass 4:13. That normal/leak work can now overlap remaining checks;
no post-change speedup is assumed. Compare queue time, execution time, cache
restore/save overhead, and total runner minutes on subsequent PR runs before
increasing parallelism further.

## Pull request verification queue

`.github/workflows/queue-me.yml` provides a repository-hosted queue for the default branch without requiring GitHub's organization-only merge queue feature. Apply the `queue-me` label to any open, non-draft pull request targeting `main`. Add either `high-priority` or `security` to move a queued PR ahead of all regular entries. Within each group, lower PR numbers go first. For example, if #12 and #15 have priority, they precede regular entries #3 and #8. Having both labels gives no extra priority. Removing the last priority label restores normal ordering. Priority alone never queues a PR or waives any checks.

The controller treats `queue-me` as merge intent and audits PR-unique commits for matching canonical user author and committer identity. It first disables retained GitHub auto-merge requests for every labeled PR, then independently audits every intended CI/platform job, exact-head Sonar evidence, every review-thread page, and active suppressions across the complete source tree. A squash merge requires a fresh `MERGEABLE`/`CLEAN` result and the exact audited head. Ordinary PRs use the GraphQL `expectedHeadOid` guard. Existing ruleset requirements remain authoritative; no bypass is requested. While checks or evidence are pending, auto-merge stays disabled. For a stale same-repository branch, it requests GitHub's guarded branch update with the observed head SHA; GitHub merges the current base into that branch rather than rewriting its existing commits. The queue does not merge until a later run observes the updated head and reruns the identity audit and every evidence check. A generated update merge commit is accepted only when it is signed, GitHub identifies the queue App as its author and `web-flow` as its committer, and a branch activity records that exact commit SHA as pushed by the queue App. Fork branches remain user-maintained. A merge or any other push to `main` causes the next eligible entry to be audited against the new exact base. Removing `queue-me` disables that pull request's auto-merge and advances the remaining queue.

For a GitHub stack, the controller can merge only the bottom PR targeting the current default branch. GitHub’s [asynchronous merge API](https://docs.github.com/rest/pulls/pulls#merge-a-pull-request-asynchronously) includes open PRs below the selected PR, so the controller rechecks stack identity, position, base and head before submitting a squash request with rule bypass disabled. It polls the returned request ID up to three times. A pending or enqueued request keeps followers waiting. A later run can resume a matching pending request after repeating the checks. Only a confirmed merge with a commit SHA counts as success. Removing the label prevents future submissions, but cannot cancel an asynchronous request already accepted by GitHub.

Renovate pull requests from this repository have a narrow identity exception. The PR must be opened by the Renovate bot account, and each bot commit must have the exact Renovate author identity and a valid verified signature. The committer must be Renovate or GitHub's `web-flow` signing identity. The audit checks the linked account IDs as well as the raw Git identities; a branch name or dependency label does not grant this exception. A GitHub signature alone does not prove Renovate submitted a commit. The queue also requires each bot commit SHA to match a push, force-push, or branch-creation record by Renovate on that exact branch, within the latest 100 branch activities. Missing activity evidence pauses the PR. Other bot commits and unverified Renovate commits remain blocked, and human commits still need matching canonical user identities. A stale same-repository Renovate branch is updated by GitHub only after this provenance check.

The workflow uses `pull_request_target`. Preparation downloads the controller and its queue helpers from the exact trusted `github.workflow_sha` through GitHub's Contents API and executes them from runner temporary storage. The separate analysis, suppression and final advance jobs check out only that immutable protected revision with credentials not persisted, and require it to equal the selected current main. Candidate code is never checked out for execution by the write-capable jobs. The suppression audit reads the complete candidate Git tree, then requests immutable blob object IDs in GraphQL batches limited to 50 blobs and 4 MiB of expected content. Each response must identify the requested object, match its tree size, report complete content, and round-trip as UTF-8 without loss; binary data or a non-lossless text representation uses the exact REST blob object with canonical base64 and size validation. Every tracked blob is accounted for without archive export transformations, extraction, or candidate execution. Candidate detector edits and reported artifacts cannot bless their own gate. API writes use a repository-scoped GitHub App installation token so label, comment, and branch-update events can start normal CI without the recursive-workflow restrictions of `GITHUB_TOKEN`.

Configure the controller once:

1. Enable **Allow squash merging** under **Settings > General > Pull Requests**. The controller always uses squash merges.
2. Preserve existing required checks, current-base, review, and resolved-conversation rules. Persistent GitHub auto-merge is no longer used to wait for checks.
3. Create and install a GitHub App on this repository with repository permissions `Contents: Read and write`, `Issues: Read and write`, `Pull requests: Read and write`, and `Workflows: Read and write`. The Workflows permission lets queued maintenance pull requests update files under `.github/workflows`.
4. Add the App's client ID as repository variable `QUEUE_APP_CLIENT_ID`.
5. Add its private key as repository secret `QUEUE_APP_PRIVATE_KEY`.
6. Run the `queue me` workflow manually once. This creates any missing `queue-me` and `high-priority` labels and reports an empty queue successfully.

If the App configuration is absent, the workflow exits successfully with a notice and performs no writes. Draft queue leaders, stale fork leaders, branch-update failures, and identity-audit failures pause the queue and update one sticky status comment on the blocking pull request. A stale same-repository leader is skipped while GitHub performs its branch update; the next synchronize run must pass the canonical author/committer audit before fresh merge evidence is collected. The controller never requests reviews; ordinary review and stale-approval policy remains owned by the repository ruleset.

Validate the no-credential path locally with `act workflow_dispatch -W .github/workflows/queue-me.yml --job prepare --strict`; it must report the inactive-controller notice, skip token creation and API writes, and complete successfully.

The workflow reconciles main pushes, target-PR lifecycle events, external check/status events, completion of `ci` or `windows runtime`, and a ten-minute schedule (delivery may be delayed by GitHub). Review-thread resolution has no native Actions event; the schedule or a manual run from main retries after a review is resolved. Candidate-context review workflows are deliberately not privileged wake-ups. Removing the label cancels intent, and live label/open/draft/head/base state is reread immediately before merging. A retargeted PR is also disarmed by the next reconciliation. No retained request survives a successful reconciliation with invalid evidence.

CI admission is independent of GitHub's required-context summary: `CLEAN` alone does not prove that every platform passed. The trusted controller maps the following workflows and jobs, and requires each selected workflow and every job to complete successfully:

| Workflow | Expected jobs |
| --- | --- |
| `.github/workflows/ci.yml` | `verify-checks`, `verification checks (rolling)`, `verify-tests / tests`, `verify-rolling-tests / tests`, `regression-proof-windows`, `native-windows-hook-cleanup`, `regression-proof-darwin`, `verify`, `verify (rolling)`, `os-smoke (ubuntu-latest)`, `os-smoke (macos-26)`, `vscode-smoke (ubuntu-latest)`, `vscode-smoke (macos-26)`, `homebrew-tap-verify`, `publish-pr-reports`, `suppression-evidence` with a current-attempt `suppression-artifact-<artifact ID>` step |
| `.github/workflows/windows-runtime.yml` | `runtime-cancellation` |

The audit fully enumerates exact-head PR workflow runs and chooses the newest matching run generation and its current attempt, even when that generation failed or is pending. An older successful run cannot replace it. Historical cancellations from superseded generations do not block a newer complete success. Jobs are never combined across run IDs; a partial rerun may retain successful jobs only from the same immutable run. Missing, failed, pending, canceled, skipped, duplicate, or inconsistent selected evidence holds admission. Rerun the affected current PR workflow after resolving a failure; use **Re-run all jobs** when attempt evidence is incomplete or ambiguous. A manual `workflow_dispatch` run cannot replace the PR event proof.

Applying `queue-me` itself starts new CI. The controller reads the complete relevant PR event timeline and requires CI creation strictly after the latest label/title/body/reopen/base/force-push intent timestamp. Same-second ordering is ambiguous and holds. This prevents a still-visible earlier green run from satisfying a newly queued request while its replacement is being scheduled. Windows does not rerun on labels and remains bound to the exact recorded head/base pair. Generic PR update timestamps and controller comments are not used as evidence of a new CI generation. Removing and reapplying the label creates a fresh queue intent when scheduling evidence is missing.

Workflow IDs, paths, repository identities, exact PR pair, job attempts and platform labels are checked against trusted policy. Candidate CI, reusable-workflow scope-classifier and Act helper blobs must match the protected definitions. The CI reusable-workflow revision must identify the expected synthetic merge parents; Windows does not expose an equivalent top-level workflow source SHA, so its proof combines the recorded PR pair with matching immutable workflow content. Missing fork associations hold rather than guessing. CI workflow changes require reviewed protected-policy integration; retaining job names while changing their steps cannot bless a candidate. Intent is read before and after each CI audit. All CI/intent evidence is collected again after the other audits and after the final PR-state read before merging. Public Actions API errors or rate limits hold admission.

The queue first disarms retained requests and emits a selected head/base/intent ticket. Separate read-only jobs run the protected shared reuse analyzer and suppression provenance verifier from the immutable protected base. Analysis must report detector exit zero. The suppression receipt must identify the same current CI run, attempt and strictly parsed artifact locator; a zero count alone is insufficient. The final writer consumes only those same-run job outputs, requires both jobs to succeed, and repeats the shared live policy review, artifact producer and exact-pair validation. Failed, skipped or canceled upstream jobs, changed queue intent, nonzero detectors, forged receipts, stale pairs and withdrawn policy signoffs all hold the queue. Queue admission dependencies themselves are policy paths requiring an exact-revision agent signoff when changed.

Only preparation and final advance obtain the existing queue App token. Analysis and artifact parsing never run with that write token or ambient write permissions. The final shared validator receives a separate read-only token, a bounded JSON document and a minimal environment; its API adapter rejects write requests and it executes no candidate code. This queue integration does not publish `reuse-check`; that status workflow and required-context activation retain their separate approval and protected-target proof gates.

Sonar admission requires a successful check from the trusted SonarQube Cloud App on the exact head, a matching Sonar PR analyzed commit and analysis time, zero active or waived issues (only historical `FIXED` issues are allowed), zero hotspots, and an `OK` current PR quality gate. Accepted/false-positive issues and reviewed hotspots do not count as zero. The controller rereads the check, suite, analysis, and inventories to reject changing or pending evidence. It repeats this full audit during final evidence revalidation, including after the last PR-state read, and requires the stable receipt to match the initial audit. Another PR’s project-wide compute task is not evidence for or against this candidate. Public GitHub and Sonar API failures, limits, missing evidence, or mismatched analysis identity produce an actionable hold. A usual audit makes four unauthenticated GitHub requests; fork PRs whose check associations are empty require two additional live PR identity reads. The public request allowance can delay retries. Complete or rerun the candidate’s existing Sonar analysis, then run `queue me` from main or wait for reconciliation; no empty commit or credential change is needed. This is current PR admission evidence, not an authenticated history of every compute task.

GitHub can record a fork check suite after the SonarQube App reports that analysis finished. The verifier accepts this timestamp order only for a completed, successful run and suite with empty PR associations, a matching suite ID, and a verified live fork PR on the same head and base. The verifier confirms the timestamps and fork evidence again before admitting the PR. Same-repository checks still require suite creation by the start of the run. [GitHub Checks API](https://docs.github.com/en/rest/checks/runs#create-a-check-run)

For a same-repository PR, compare the latest Sonar run's start and completion with the suite's creation and update times. The suite must span the run, and the Sonar analysis date must match the run's start. A second successful run can reuse the first suite ID. If GitHub still reports the earlier suite update time, leave the PR queued. Wait for publication and retry the queue audit. If GitHub accepts a rerequest for the Sonar check, it queues the suite and notifies the SonarQube Cloud App. The App decides whether to rerun analysis. A retry offered in SonarQube Cloud is a separate option. Request at most one retry and wait for both the run and the suite to publish current evidence before rerunning the queue audit. [GitHub Checks API](https://docs.github.com/en/rest/checks/runs#rerequest-a-check-run)

If the same head remains held, record the two check IDs, suite ID, head and base SHAs, and Sonar analysis date for the provider. A subsequent substantive PR update starts a fresh verification cycle on its own head. In #2007, the second analysis on the original head retained stale suite times. The next code change received a fresh suite that spanned the run and passed the complete audit. [Original timing evidence](https://github.com/ben-ranford/lopper/issues/2023) · [Recovered check](https://github.com/ben-ranford/lopper/runs/143674986714)

The suppression audit scans existing as well as newly added source and configuration, including ShellCheck directives. Tracking metadata is not a waiver. Proven literal detector fixtures remain data; executable fixtures and candidate allowlists are not blanket exemptions. Marker-bearing Python formatted strings with replacement fields also hold for review because comments inside those fields can affect executable expressions; ordinary literals and escaped-brace-only fixtures remain data. Unknown marker-bearing syntax or configuration exclusions produce an actionable ambiguity hold. Repository-wide cleanup and disposition of existing fixture exclusions are separate work, so the controller may correctly hold otherwise green PRs until that policy is settled.

Every retry collects evidence again after base/head changes. GitHub atomically checks the expected head and its own merge requirements; CI scheduling, Sonar, metadata events, and controller-fetched review evidence are separate observations, so a state change in the final read-to-merge interval is not an atomic transaction. Fresh rereads narrow that interval, and disabling persistent auto-merge prevents an unverified later head from inheriting an armed request. The workflow does not expand App permissions, repository settings, or credential access.

## Example pipeline

Equivalent minimal job:

```yaml
name: ci
on: [pull_request]
jobs:
  verify:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1
        with:
          fetch-depth: 0
      - uses: actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e
        with:
          go-version-file: go.mod
      - run: sudo apt-get update && sudo apt-get install -y shellcheck
      - run: make tools-install
      - run: echo "$(go env GOPATH)/bin" >> "$GITHUB_PATH"
      - run: make ci
      - run: make demos-check
  os-smoke:
    strategy:
      matrix:
        os: [ubuntu-latest, macos-26]
    runs-on: ${{ matrix.os }}
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1
      - uses: actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e
        with:
          go-version-file: go.mod
      - run: make smoke
```

On pull requests, `ci.yml` also runs lopper delta analysis against the PR base and posts/updates a bot comment.
SonarCloud's repository integration reports its quality gate independently; `ci.yml` does not publish a custom SonarQube PR comment.
For edited workflows, use the [change-aware Act helper](../CONTRIBUTING.md#which-checks-run):

```bash
python3 scripts/check_changed_workflows_act.py \
  --base "$(git merge-base origin/main HEAD)" --head "$(git rev-parse HEAD)"
```

The helper plans changed workflows and simulates applicable Linux jobs using a
pinned multi-platform image, native host architecture, synthetic events and no
live token. Docker-unavailable local execution is reported explicitly; the
hosted simulation remains required for workflow changes. GitHub's hosted
macOS, Windows and protected proof paths still establish actual native behavior.
Run the complete `make ci` suite for full local PR metadata evidence.


## First-party GitHub Action

Lopper ships the `Scan with Lopper` composite GitHub Action at the repository root. The action downloads a pinned Lopper release binary, builds Lopper arguments from named inputs, and supports the same CI outputs used by the CLI: threshold-gated analysis, JSON baselines, PR-comment markdown, SARIF, preview dashboard mode, and preview base/head PR review mode.

Pin both the action ref and the `version` input for fully reproducible CI. The default `version: action` uses the matching concrete action tag when the workflow references a full release tag such as `v1.7.0`; when the workflow references a floating action tag such as `v1` or `v1.7`, it resolves the newest stable Lopper release in that series; otherwise it resolves the latest stable release. The action intentionally does not expose a raw `extra-args` passthrough, so shell values are never re-parsed by `eval` or another shell.

The action supports Linux, macOS and Windows runners on amd64 and arm64. On Windows it uses Git for Windows Bash, downloads the published ZIP, and installs `lopper.exe`; the analysis step invokes that exact installed binary. Windows runners need Git Bash with `cygpath`. When `unzip` is unavailable, the installer uses Python 3 to extract the executable and three runtime hooks. Floating versions require Python 3 (`python3`, or `python` on Windows). Paths containing spaces are supported.

The required hosted `windows-2025` proof job verifies the floating and fixed Windows installer paths against published releases. It authenticates the pinned provider source before running `setup-python`. Before provisioning the provider, it verifies the runner's completed CPython 3.15.3 x64 cache entry and checks the interpreter version. The provider then builds and joins each permitted proof process to its owner, checks provider custody before and after, and runs the Windows installer tests plus the PR regression proof. This is a hosted native Windows check; local cross-compilation does not replace it.

The standard release workflow publishes the semver action ref and updates the floating action refs with every stable release.

Preview action modes are explicitly gated:

- `mode: dashboard` requires `enable-feature: action-dashboard-mode-preview`
- `mode: pr-review` requires `enable-feature: dependency-surface-pr-review-preview`

`mode: pr-review` accepts `pr-base` and `pr-head` as full immutable commit SHAs and does not infer merge bases. It creates detached temporary worktrees with Git hooks disabled and does not run package-manager or runtime test commands.

```yaml
- uses: ben-ranford/lopper@v1.9.0
  with:
    version: v1.9.0
    mode: pr-review
    repo: .
    pr-base: ${{ github.event.pull_request.base.sha }}
    pr-head: ${{ github.event.pull_request.head.sha }}
    pr-review-format: markdown
    pr-review-output: .artifacts/lopper-pr-review.md
    pr-fail-on-regression: 'true'
    enable-feature: dependency-surface-pr-review-preview,dependency-identity-preview
```

### Pull request comment workflow

Put the report marker alone on the first line of the rendered body. The publisher updates the first bot comment that starts with that exact line and deletes later matches in GitHub’s listing order. A quotation of the marker elsewhere in a comment stays intact. Setting `enabled` to `false` removes all matching comments. The repository uses this action for memory, dependency delta, coverage, and both feature flag reports.

```yaml
name: lopper-pr
on:
  pull_request:

permissions:
  contents: read
  issues: write
  pull-requests: write

jobs:
  lopper:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1
        with:
          fetch-depth: 0

      - name: Prepare base report workspace
        env:
          BASE_REF: ${{ github.event.pull_request.base.ref }}
        run: |
          mkdir -p .artifacts
          git fetch --no-tags --depth=1 origin "${BASE_REF}"
          git worktree add --detach .artifacts/base "origin/${BASE_REF}"

      - name: Generate base report
        uses: ben-ranford/lopper@v1.7.0
        with:
          version: v1.7.0
          repo: .artifacts/base
          language: all
          top: '20'
          format: json
          output: .artifacts/lopper-base.json

      - name: Remove base report workspace
        if: ${{ always() }}
        run: git worktree remove --force .artifacts/base || true

      - name: Generate PR comment report
        id: lopper
        continue-on-error: true
        uses: ben-ranford/lopper@v1.7.0
        with:
          version: v1.7.0
          repo: .
          language: all
          top: '20'
          baseline: .artifacts/lopper-base.json
          format: pr-comment
          output: .artifacts/lopper-pr-comment.md
          threshold-fail-on-increase: '0'
          enable-feature: reachability-vulnerability-prioritization-preview
          advisory-source: security/lopper-advisories.yml
          threshold-reachable-vulnerability-priority: high

      - name: Render Lopper PR comment
        id: render_comment
        if: ${{ always() }}
        uses: actions/github-script@373c709c69115d41ff229c7e5df9f8788daa9553
        with:
          script: |
            const fs = require('node:fs');

            const marker = '<!-- lopper-pr-report -->';
            const reportPath = '.artifacts/lopper-pr-comment.md';
            const body = fs.existsSync(reportPath)
              ? `${marker}\n${fs.readFileSync(reportPath, 'utf8').trim()}`
              : `${marker}\n## Lopper\n\nLopper did not produce a PR report.`;

            fs.writeFileSync(require('node:path').join(process.env.RUNNER_TEMP, 'lopper-comment.md'), body, { flag: 'wx' });

      - name: Sync Lopper PR comment
        if: ${{ always() && steps.render_comment.outcome == 'success' }}
        uses: ben-ranford/lopper/.github/actions/sync-pr-comment@faf433277e6a360cdf3cedb240e7b18f4acfa114
        with:
          pull-number: ${{ github.event.pull_request.number }}
          marker: '<!-- lopper-pr-report -->'
          body-file: ${{ runner.temp }}/lopper-comment.md

      - name: Enforce Lopper threshold
        if: ${{ steps.lopper.outcome == 'failure' }}
        run: exit 1
```

`advisory-source` points at a local JSON or YAML file in the checked-out
workspace and requires
`enable-feature: reachability-vulnerability-prioritization-preview`. It does not
fetch a network vulnerability database. When
`threshold-reachable-vulnerability-priority` is set above `off`, Lopper fails on
reachable advisory findings at or above that priority; in baseline mode it gates
only on newly introduced reachable findings. Version-unevaluable advisory matches
also fail closed for every non-`off` reachable-vulnerability threshold so blank,
malformed, or unsupported version metadata stays actionable instead of being
treated as safe.

### SARIF code-scanning workflow

```yaml
name: lopper-code-scanning
on:
  pull_request:
  push:
    branches: [main]

permissions:
  contents: read
  security-events: write

jobs:
  lopper:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1

      - name: Generate Lopper SARIF
        uses: ben-ranford/lopper@v1.7.0
        with:
          version: v1.7.0
          repo: .
          language: all
          top: '20'
          scope-mode: repo
          format: sarif
          output: lopper.sarif

      - name: Upload SARIF
        uses: github/codeql-action/upload-sarif@v3
        with:
          sarif_file: lopper.sarif
```

## Make targets used by CI

- `make build`: build local executable at `bin/lopper`
- `make lint`: run `golangci-lint` with `govet`, `unused`, `ineffassign`, `staticcheck`, `errcheck`, `gocritic`, `errorlint`, and `revive`
- `make actionlint`: validate GitHub Actions workflow syntax and expressions
- `make shellcheck`: validate tracked shell scripts and git hooks
- `make mod-check`: enforce `go mod tidy -diff` and `go mod verify`
- `make dup-check`: require zero production Go function-clone pairs against the empty `.github/duplication-baseline.json`. Every existing or new pair blocks, independently of changed-line percentages. Protected and candidate policies must both have empty families and exceptions; initial seeds and `--propose-baseline` cannot authorize findings. `DUPLICATION_BASELINE` and `DUPLICATION_TOKEN_THRESHOLD` are explicit protected inputs. `DUPLICATION_MAX` remains available only for the legacy added-line report. `DUPLICATION_BASE` explicitly selects a ref/SHA; otherwise the runner uses CI's immutable `BASE_SHA`, then the PR target (`GITHUB_BASE_REF` / `BASE_REF`), then local `origin/main`. Comparison refs support ASCII letters, digits, underscores, dots, slashes, and hyphens, beginning with a letter, digit, or underscore; use a commit SHA for other names or expressions. Unsupported, missing or unrelated bases fail with recovery instructions, never a `HEAD~1` fallback.
- This change supplies the analyzer and ordinary CI coverage only; it adds no standalone duplication publisher or write permission. #1612's separately reviewed combined `reuse-check` controller owns protected source selection, exact prospective-merge analysis, policy review and status publication. That caller invokes this checker directly and combines its result with the strict helper detector; it does not consume a `duplication-verify` check. Ordinary PR-owned CI cannot establish that its own checker source is trusted. The combined controller is now installed on protected `main`, and `reuse-check` is required from Actions integration `15368`. The [dated activation and exact-transition evidence](reuse-enforcement.md#activation-and-minimal-settings-delta) records the six-check configuration and its limits. Remaining lifecycle, real-fork and any future native merge-group proof remain tracked in #1612.
- The duplication runner requires `DUPL_VERSION` to be a full lowercase commit SHA and `GO` to name a Go executable without embedded flags. It installs the pinned detector into a temporary directory, checks both installation and detector exit status, and rejects detector diagnostics (including parse failures that dupl reports with exit status zero). Every plumbing record must reference existing in-repository Go files and valid line ranges; incomplete clone groups and truncated/malformed output fail. Spaces, native absolute paths and relative slash/backslash paths are supported; control characters, ambiguous colon records and paths outside the repository are rejected.
- The occurrence gate always scans the complete selected source and reports every production pair, including unchanged files. Only the optional legacy added-line report skips scanning when no Go lines changed; its no-match result means zero duplicated added lines. Neither path treats failed analysis as clean. Binary Go diffs are unsupported and fail. The pinned detector and threshold remain unchanged; the legacy percentage limit is still 3%, and includes changed `goleak_test.go` files without a path exclusion.
- Go files within `testdata`, `fixtures`, `test-fixtures` and `__fixtures__` directories belong to fixture scope, shared with the source-size report, and do not enter the production function index. Their detector records are still validated and retained when connecting clone groups: two production functions linked through fixture members still form a blocking production pair. Fixture files remain visible in the report's fixture source counts.
- Dup checker is pinned to immutable revision `DUPL_VERSION=f008fcf5e62793d38bda510ee37aab8b0c68e76c`.
- `make suppression-check`: fail closed when staged, working-tree, or branch-added source lines introduce inline suppression markers such as `nosonar`, `nosec`, `nolint`, `noqa`, `eslint-disable`, `ts-ignore`, `ts-expect-error`, and coverage-bypass comments unless each new exception includes tracking metadata. Set `SUPPRESSION_TRACKING_OUTPUT` to emit bounded JSON records for a trusted issue-publication job.
- `make safeio-read-check`: reject production zero-limit safeio reads unless a documented temporary compatibility exception is allowlisted. See [Safe I/O read bounds](safeio-read-bounds.md).
- `make automation-integrity`: fail when GitHub Actions use mutable action refs, workflows use unapproved runners, automation examples lose JSON or mutation-guard contracts, release config is not parseable, or checked-in automation scripts fail syntax checks. This target requires Ruby, Node.js, Python 3, and POSIX shell tools; its runner allowlist is `ubuntu-latest`, `ubuntu-24.04-arm`, `macos-26`, `macos-26-intel`, `windows-latest`, and `windows-2025`.
- `make format-check`: fail if `gofmt` changes are needed
- `make security`: run `gosec`
- `make vuln-check`: run `govulncheck`
- `make test-leaks`: run `go test ./...` with `goleak` enabled to catch leaked goroutines
- `make test-race`: run `go test -race ./...`
- `make bench-mem`: run the curated memory benchmark suite with `-benchmem`
- `make bench-gate`: compare curated memory benchmark deltas against a base ref (defaults: `MEMORY_BENCH_BASE=origin/main`, `MEMORY_BENCH_MAX_BYTES_PCT=15`, `MEMORY_BENCH_MAX_ALLOCS_PCT=10`)
- `make cov`: run tests with coverage profile and enforce both minimum total coverage (`COVERAGE_MIN`, default `98`) and minimum per-package coverage (`COVERAGE_PACKAGE_MIN`, default `98`), excluding helper-only packages such as `internal/testutil`, `internal/testsupport`, and the local CI helper tool `tools/benchdelta`
- `make smoke`: run cross-OS smoke checks (`mod-check + test-race + build`)
- `make ci`: `automation-integrity + format-check + mod-check + lint + actionlint + shellcheck + dup-check + suppression-check + security + vuln-check + test + test-leaks + test-race + bench-gate + build + cov`
- `make mem-profiles`: capture package-focused alloc-space summaries for the watched hotspot packages and write them under `.artifacts/memory-profiles/`
- `make toolchain-check`: verify required cross toolchain binaries plus `shellcheck`
- `make toolchain-install`: install required OS toolchains (`go`, `zig`, `shellcheck`) on macOS/Linux
- `make tools-install`: install pinned Go-based CI tools locally (`golangci-lint`, `gostyle`, `gosec`, `actionlint`, `govulncheck`)
- `make setup`: bootstrap toolchain + module download + readiness checks
- `make release VERSION=<tag>`: build release archives in `dist/` (host platform by default)

Inline suppression tracking:

- For process substitution and case terminators, the scanner uses the `.bash`, `.ksh`, or `.zsh` extension. A `.sh` file can select one of these dialects through a direct `/bin` or `/usr/bin` shebang or `/usr/bin/env` followed by the shell name. Other `.sh` files use the portable case terminator `;;` outside expanding here-documents. Bash 4 and later support `;&` and `;;&`. The ksh93 and zsh dialects support `;&`, and zsh also supports `;|`. All three recognize `<(...)` and `>(...)` as process substitutions. Bash and zsh can attach adjacent text to the substitution word. In ksh93 the closing parenthesis ends the word, so an adjacent unquoted `#` begins a comment. Within an expanding here-document, process substitution uses the conservative scan.
- In Bash 3.2 and 5.3, an attached hash in an assignment such as `items=(day)#text` is part of the value. The scanner applies this rule to Bash and plain `.sh` files for compatibility with macOS `/bin/sh`. It recognizes unquoted variable names, optional numeric indices and `+=` in an assignment position. A space or list separator before the hash starts a comment. In zsh 5.9 and ksh93 the attached hash starts a comment. An explicit dash shebang selects the conservative boundary rule because dash rejects array assignment syntax.
- For shell files, an unquoted `time` in command position can introduce a pipeline. The scanner recognizes a single unquoted `-p` after `time` for Bash and portable `.sh` input. For ksh and zsh it recognizes the bare keyword. Quoting, escaping, and external command arguments keep their usual word boundaries.
- New inline analysis suppressions must include same-line metadata: `rationale=<why this exception is needed>; owner=<GitHub handle or team>; remove-when=<specific removal condition>`.
- `make suppression-check` defaults to read-only detection. It validates the metadata and, when `SUPPRESSION_TRACKING_OUTPUT` is set, writes a bounded `lopper-inline-suppressions-v1` JSON artifact whose fingerprint is stable across ordinary line moves while retaining the current line as display metadata. Successful clean scans explicitly write an empty `suppressions` array. Requested evidence is cleared before scanning and published atomically only after success; a missing or unrelated branch base fails instead of leaving stale evidence or silently skipping the scan.
- GitHub Actions jobs that execute PR-controlled code must not provide issue-write credentials to `make ci` or `make suppression-check`. The repository CI `verify-checks` job uploads the bounded suppression artifact as tokenless detection evidence, and the separate trusted `.github/workflows/inline-suppression-tracking.yml` workflow recomputes authoritative records from the PR diff before using `issues: write` to create or update one tracking issue per suppression fingerprint.
- Trusted manual callers may set `SUPPRESSION_TRACKING_MODE=track` with an authenticated `gh` CLI to create or update issues directly. Read-only CI, release, and rolling validation should keep the default detection mode.
- Existing suppressions outside the current diff remain governed by the existing diff-scoped check and are not backfilled by this gate.
- Suppression verification runs inside the required `verify` job in `.github/workflows/ci.yml`, after both verification shards succeed. It consumes the exact artifact ID from the current run's `verify-checks` producer, bounds-checks the report, requires explicit valid suppression evidence, independently checks the PR diff, and waits within a shared deadline for matching trusted tracking issues. A clean diff cannot compensate for a missing or malformed producer document. The job performs no checkout and has only read permissions. Manual dispatch and local ACT runs skip this PR-only check.
- The repository ruleset requires `verify`; the former standalone `suppression-verify` context was not required. Consolidation makes ordinary suppression failures fail `verify`, but its `pull_request` workflow definition is PR-editable: a malicious PR can change or delete its own validator. A required check name alone does not establish trusted workflow provenance. Issue creation remains isolated in the base-sourced `inline-suppression-tracking.yml` workflow; the read-only verifier does not provide tamper-proof merge enforcement.
- The separate [trusted suppression provenance adapter](suppression-provenance.md) validates exact producer identity and recomputes findings with base-owned code. The adapter supplies no standalone check; its installed protected caller publishes required `reuse-check`. [#1606 closed](https://github.com/ben-ranford/lopper/issues/1606#issuecomment-5971166507) on its recorded late-CI and provenance control, while broader lifecycle and fork acceptance remain separate.

Coverage artifacts:

- `.artifacts/coverage.out`: `go test` coverage profile
- `.artifacts/coverage-total.txt`: total percentage used by CI gating
- `.artifacts/coverage-packages.txt`: per-package coverage percentages emitted by the coverage gate
- `.artifacts/coverage-package-failures.txt`: packages that fell below the per-package minimum, formatted for CI comments
- `.artifacts/bench-base.out`: benchmark output captured from the base ref
- `.artifacts/bench-head.out`: benchmark output captured from the current ref
- `.artifacts/memory-bench-summary.md`: markdown summary posted to PRs
- `.artifacts/memory-bench-status.txt`: exit status from the memory benchmark gate (`0` pass, `1` regression, `2` execution/parsing error)
- `.artifacts/memory-profiles/<timestamp>/`: watched-package alloc-space summaries, raw profiles, and logs

Memory benchmark approval:

- PR CI runs the memory benchmark delta gate in report-only mode and comments the summary on the PR.
- Regressions are still blocked unless a maintainer applies the `memory-approved` label.
- Newly added benchmarks are reported but not gated until the same benchmark name exists on both the base and head refs, which keeps first-rollout noise manageable.

The report-package move needs two policy PRs.

1. Review both source snapshots. In the first policy PR, record their normalized
   tree identities in `.github/benchmark-transition.json` version 1 and merge it
   into protected `main`.
2. Rebase the report PR onto that merge. Verify that it retains the version 1
   certificate and the reviewed report tree. Keep this commit on a separate
   branch so it remains reachable when the report PR moves again. Dispatch
   **Protected report benchmark qualification** from that `main` revision with
   the full report commit SHA.
3. Review the authenticated stable and rolling artifacts and the results from
   the independent verifier. In the second policy PR, update the certificate to
   version 2. Keep both normalized tree identities. Record the measured commit
   SHAs, run and artifact IDs, artifact and toolchain digests, runner profiles,
   tracked workload inputs, harness fingerprints and effective `GODEBUG` defaults.
4. Rebase the report PR onto the merged version 2 certificate. Keep the branch
   from step 2. Check that ordinary PR CI reports the protected qualification
   on both channels and passes the usual allocation thresholds. A change to
   either tracked tree outside the certificate requires fresh source review and
   qualification. A changed runner profile requires fresh measurements.

See the [report startup qualification guide](../scripts/testdata/report_startup/README.md)
for the hosted measurement and verification details.

On pull requests, if the coverage gate fails, CI posts/updates a PR comment with total coverage and any packages that fell below the per-package minimum.
The 98% minimum is intentionally enforced in both `Makefile` and CI workflow config for the combined gate and the per-package gate to keep local and CI behavior aligned.

Cross-compilation uses `zig cc` for CGO targets.
Current cross-CGO release targets are Linux and Windows.
For Darwin artifacts, build on a macOS runner with native architecture.

To build multiple platforms:

```bash
make release VERSION=vX.Y.Z PLATFORMS="linux/amd64 darwin/arm64 windows/amd64"
```

Install toolchain support with:

```bash
make toolchain-install
```

## Renovate review policy

`renovate.json` keeps review-sensitive settings local. The Renovate contract tests
reject `extends` at every level because inherited presets can add update blocks
or package rules that the local JSON checks cannot inspect. The hosted app is
not pinned to the version of a local CLI, so resolving a preset with a pinned
CLI would not prove the configuration used by the next hosted run.

The mutable `config:recommended` preset is intentionally removed. Existing local
settings remain: dependency labels, fixture exclusions, human review, Go module
tidying, Go toolchain grouping, VSCE grouping, and custom version managers. This
stops inheriting the preset's dashboard enablement, semantic commit rules,
monorepo and recommended groups, replacement and workaround rules, additional
changelog links, and age/confidence column selection. Useful inherited behavior
can return as explicit reviewed settings; do not restore the preset to obtain it.
This contract covers repository configuration, not unobservable hosted-app or
organization settings.

See Renovate's [recommended preset](https://docs.renovatebot.com/presets-config/#configrecommended)
and [hosted app version policy](https://docs.renovatebot.com/mend-hosted/hosted-apps-config/#renovate-version).

### Platform-specific regression declarations

`Regression-Test: ./package::TestName [darwin]` explicitly requests the required
`regression-proof-darwin` job on `macos-26` (native arm64). Optional platform values
are `linux`, `windows` and `darwin`; unsupported values fail PR metadata validation.
A package/test identity may appear only once, including declarations with different
platform suffixes. Without a suffix, routing retains Linux priority, then Windows, then Darwin, based
on the declared test's filename and build constraints. Linux and Windows proof
jobs remain native amd64. Explicit metadata must agree with source constraints;
Darwin amd64 and other unsupported architecture combinations fail routing.

Each matching runner compiles the overlaid base package, requires the named test
to fail on base, and requires it to pass on head. Missing tests, compile failures
and skipped tests cannot establish proof. Verified output identifies the native
runner OS/architecture, declaration, base commit and `base=fail head=pass` outcomes.
A default local invocation honors explicit platform requirements. The `verify`
aggregate requires the Darwin job to succeed, including when that job has no
matching declarations, so another runner cannot silently omit a Darwin proof.

The Darwin job shares the Linux proof job's trusted Node provisioning and
verification steps. Both native fixture tests and proof execution use the captured
compiler and Go root with automatic toolchain downloads and ambient Go settings
disabled. Windows consumers likewise use the captured compiler and root.
