# Contributing

Start with a focused branch from current `main`. Report bugs and propose features using the [issue templates](https://github.com/ben-ranford/lopper/issues/new/choose). Report security vulnerabilities [privately](SECURITY.md).

## Development setup

Requirements:

- Go 1.26 or newer for setup (the build toolchain is pinned in [go.mod](go.mod); allow Go to download the pinned toolchain if your installation is older)
- `zig` (required for cross-CGO release builds)
- `shellcheck` (required for `make ci`)
- Python 3 (required for hooks and CI checks)
- Ruby (required for automation integrity YAML/JSON checks in `make ci`)
- Node.js 22.12 or newer (required for automation integrity, inline suppression checks, and VS Code extension tests)
- `golangci-lint` (optional for faster local runs; `make lint` auto-runs a pinned version)
- `gostyle` (optional for faster local runs; `make lint` auto-runs a pinned version)
- `actionlint` (optional for faster local runs; `make actionlint` auto-runs a pinned version)
- `govulncheck` (optional for faster local runs; `make vuln-check` auto-runs a pinned version)

On Linux or macOS, install the toolchain and managed pre-commit hook from the root of a new clone:

```bash
make setup
make hooks-install
git config --get core.hooksPath
test -x "$(git config --get core.hooksPath)/pre-commit"
```

For a new installation, Git prints a path ending in `lopper-hooks`. After a refresh, Git can print a snapshot directory below that path. The final command checks that the selected hook is executable.

If `origin` points to your fork, set the [fork validation base](#fork-validation-base) first. Run these checks before committing and rerun them if the revision changes before you push.

```bash
make ci
make demos-check
```

`make ci` requires at least 98% total Go coverage and at least 98% coverage for each package in the coverage profile. `make cov-check` writes the package results to `.artifacts/coverage-packages.txt`.

`make ci` also checks automation integrity, detects goroutine leaks, and compares memory benchmarks. The comparison uses `origin/main` by default. `make demos-check` verifies the demo assets. Run `make demos` and include regenerated assets when that check identifies an update.

Run `make demos-check` separately from the hook. Record the local results in the pull request.

The managed pre-commit hook checks staged whitespace and Go formatting, then runs the applicable verification lane against the exact staged tree. Any applicable failure blocks the commit. Install it only in a trusted checkout because it executes the staged Makefile and scripts. Unstaged files are excluded.

### Which checks run

The managed hook classifies the exact staged commit against its parent.
Hosted PR CI classifies the exact proposed merge against its immutable base
and uses the classifier from that base, not a candidate-provided file list.

| Change | Verification |
| --- | --- |
| Documentation-only Markdown | Documentation contracts, demo and release-note consistency, suppression evidence |
| Runtime Go code only | Code checks, tests and native smoke; no unrelated workflow lint or native Action installer proof |
| Isolated peripheral workflow only | Automation integrity, Action lint, workflow contracts and changed-workflow Act validation |
| First-party Action implementation only | Workflow checks, Action tests and actual native Windows installer proof |
| Mixed, shared build/test inputs, verification/protected-proof/release policy, new workflows or uncertain scope | Full verification |

Manual dispatches, missing or mismatched exact pairs, and a base without the
scope policy fall back to full verification. A base without the trusted Act helper
retains full hosted verification without executing candidate-provided Act code. Fix PR regression declarations,
protected suppression and reuse checks, required job identities and branch
protection remain in place. Skipped coverage/benchmarks are not measured
passes. The full `make ci` target is always available and the existing PR
metadata declaration still requires an actual full local pass.

For changed workflows the hook and hosted CI run the Act helper against the
exact staged/merge range. The managed hook uses the trusted staged checkout;
it is not a replacement for GitHub's native security or approval policy.
Act validates each edited workflow's plan, dry-runs the reviewed ordinary Linux workflows,
and executes the Linux verification test lane when either CI workflow
changes. It uses synthetic events, an isolated checkout and no real token;
the host Docker socket and workflow host-volume/privileged options are not
exposed to containers. Protected, publishing, dynamic, native and reusable workflows without a direct
test event are planned only; hosted protected and Windows/macOS checks
remain authoritative. On a developer machine with no Act or local Linux
Docker engine, the helper prints the missing local coverage and hosted CI
must still run the applicable simulation. Install Act from its official
distribution; do not supply personal tokens for this helper.

To run the same change-aware helper independently:

```bash
python3 scripts/check_changed_workflows_act.py \
  --base "$(git merge-base origin/main HEAD)" --head "$(git rev-parse HEAD)"
```

Use Git 2.41 or newer and Python 3 for the managed hook. For amend commits, use `LOPPER_HOOK_AMEND=1 git commit --amend` so ancestry-based checks see the original parents. Do not change the index or policy configuration concurrently. See [managed hooks and CI implementation details](docs/contributor-checks.md) for installation, refresh, cleanup, and validation boundaries.

The full local gate requires Linux or macOS; use focused Go tests on Windows and hosted native Windows checks for platform-specific behavior. Docker-based `act` runs should target Linux-backed jobs.
Automation integrity also tracks newly introduced inline suppression markers in source files, so fix the underlying finding instead of adding `nosonar`, `nosec`, `nolint`, `noqa`, `eslint-disable`, `ts-ignore`, `ts-expect-error`, or coverage-bypass comments.
Shell here-document text is read as input data for the inline-comment tracker.
Comments inside executable command substitutions still count. The scanner joins
escaped newlines in unquoted bodies and reports comments at their original lines.
The queue also checks the destination of here-document input and holds
interpreter input or input whose use it cannot establish.
If an inline suppression is unavoidable, the same added line must include `rationale=<why this exception is needed>; owner=<GitHub handle or team>; remove-when=<specific removal condition>`, and CI must be able to create or update the linked GitHub tracking issue.
If a change intentionally increases the tracked memory benchmarks beyond the configured thresholds, note that in the PR and ask a maintainer to apply the `memory-approved` label.

## VS Code Extension

The VS Code extension adds editor diagnostics and hover context across supported Lopper adapters, plus safe JS/TS quick fixes on top of the local `lopper` CLI.

- Extension ID: `BenRanford.vscode-lopper`
- Command: `Lopper: Refresh Diagnostics`
- Adapter mode: `lopper.language` with `auto` by default. `auto` follows the active or saved editor when possible, including Android Gradle Kotlin/Java modules and merged adapter matches, or you can pin a specific adapter.
- Supported adapter pins: `cpp`, `dart`, `dotnet`, `elixir`, `go`, `js-ts`, `jvm`, `kotlin-android`, `php`, `python`, `ruby`, `rust`, `swift`, `powershell` (stable; `powershell-adapter`)
- Binary resolution order: `LOPPER_BINARY_PATH`, `lopper.binaryPath`, workspace `bin/lopper`, `PATH`, then managed download from GitHub releases
- Quick fixes: deterministic JS/TS subpath rewrites when `lopper` reports a safe codemod suggestion

Local extension workflow:

```bash
make build
make vscode-extension-install
make vscode-extension-test
make vscode-extension-package
```

Extension smoke tests run in GitHub Actions on macOS and Linux with `@vscode/test-electron`.

Refresh terminal demos:

```bash
make demos
```

Capture watched-package memory profiles:

```bash
make mem-profiles
```

## Workflow

1. Create a branch for your change.
2. Add or update tests, docs, and demo assets when behavior, flags, or workflows change.
3. Run the [local checks](#development-setup) before committing.
4. Keep commits focused and descriptive.
5. Before requesting review from a fork, refresh the [fork validation base](#fork-validation-base), rerun the local checks, and push the updated branch.
6. Open a pull request and complete the [pull request template](.github/PULL_REQUEST_TEMPLATE.md). In the validation section, list each local command, its result, and the full commit SHA it covers from `git rev-parse HEAD`. Update that evidence when you push a new revision. Add an appropriate PR label. Wait for the required hosted checks on the proposed merge and address review comments before merging. Apply `queue-me` only when ready to merge; see the [queue policy](docs/ci-usage.md#pull-request-verification-queue). GitHub may ask a maintainer to approve a workflow run from a fork. [GitHub Actions approval guidance](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/approve-runs-from-forks)

### Fork validation base

Add the project remote once in your fork checkout.

```bash
git remote add upstream https://github.com/ben-ranford/lopper.git
```

On your topic branch, fetch the upstream base and use its commit for the memory, duplication, and suppression checks. Run the following commands in the shell you will use for validation and commits. The managed hook inherits these settings.

```bash
git fetch upstream main
lopper_base=$(git rev-parse --verify 'refs/remotes/upstream/main^{commit}')
export MEMORY_BENCH_BASE="$lopper_base" DUPLICATION_BASE="$lopper_base" SUPPRESSION_BASE="$lopper_base"
git merge "$lopper_base"
```

Resolve any merge conflicts before running the local checks.

## Feature flagging

Use a feature flag when new work should merge before it is ready to become a stable default.
This includes user-visible behavior changes, risky adapter heuristics, release workflow changes, new default policies, or features that need rolling-channel validation before broad release.
Small refactors, tests, and documentation-only changes usually do not need flags unless they change shipped behavior.

Feature flags are documented in `docs/feature-flags.md`.
Contributor rules:

- Generate the code with `make feature-flag NAME=... DESCRIPTION=...`; do not hand-allocate or recycle `LOP-FEAT-NNNN` codes.
- New flags start as `preview`.
- Merging the implementation PR is not graduation.
- Rolling builds enable registered flags by default, except explicit-only previews.
- Stable release builds enable `stable` flags by default and may enable specific `preview` flags through `internal/featureflags/release_locks.json`.
- Release locks are release-specific default-on decisions; they do not change the lifecycle to `stable`.
- The stable release workflow stamps `firstStableRelease` after a flag first ships in a semver release; it records shipping history and does not change lifecycle or graduation eligibility.
- Graduation requires a separate PR that changes the registry lifecycle to `stable` and states the rollout evidence.
- Use `make feature-flag-graduate FEATURE=...` locally, or run `graduate-feature.yml`, to prepare a graduation PR.
- New preview implementations use `preview(scope): summary`, add at least one new feature flag entry, and keep every new entry `preview`.
- Graduation PRs use `feat(flags): graduate ...` and change at least one existing flag from `preview` to `stable`.
- PRs that add, lock, or graduate a feature flag must run `go run ./tools/featureflag validate`.

Reviewers should ask for a flag when the change changes default user behavior but lacks enough evidence for immediate stable rollout.
Reviewers should ask for a release lock instead of graduation when a release should publish a preview feature default-on for that release only.

## Commit style and releases

Stable releases are prepared by release-please from Conventional Commits merged to `main`.
Pull request titles are validated in CI and become the default squash commit title, so the PR title must use the same Conventional Commit format.
Use `fix(scope): summary` for bug fixes; do not use `bug:` for new PRs.
The release-please config still treats historical `bug:` commits as Bug Fixes so already-merged fixes are not stranded outside the next patch release.

Use these commit types for changes that should appear in release notes:

- `fix(scope): summary` for patch releases.
- `docs(scope): summary` for documentation-only patch releases.
- `refactor(scope): summary` for refactoring patch releases.
- `perf(scope): summary` for performance patch releases.
- `preview(scope): summary` for opt-in feature work that stays on the current patch release line.
- `feat(flags): graduate ...` for feature graduation and the resulting minor release.
- `type(scope)!: summary` or a `BREAKING CHANGE:` footer for major releases.

Do not use breaking-change markers, `Release-As` footers, commit override directives, or nested commit blocks on `preview` PRs. Because squash bodies include branch commit messages, branch commit subjects must also avoid the non-preview release-note types `feat`, `fix`, `bug`, `perf`, `docs`, `refactor`, and `revert`; use `preview`, `test`, `build`, `ci`, or `chore` as appropriate. Preview work stays default-off and patch-versioned until a separate graduation PR uses `feat(flags)`.

Use non-release types such as `test`, `ci`, `build`, or `chore` when the change should not by itself create a release PR.
Good scopes include `release`, `ci`, `vscode`, `js`, `jvm`, `go`, `report`, `ui`, `runtime`, and `homebrew`.

PR descriptions are also validated before merge.
Keep every heading from `.github/PULL_REQUEST_TEMPLATE.md`, fill every risk field with a concrete value such as `None` or `N/A`, and check every checklist item once it has been considered.
Generated release-please PRs keep their release-generated changelog body, but their title still has to use `chore(main): release x.y.z`.

Release preparation automatically documents changes to the minimum Go version in `go.mod` and the VS Code engine requirement against the previous stable tag, including changes introduced by `chore` commits.

Before merging a generated release PR, audit every shipped component against the previous stable tag rather than relying only on the generated root changelog. For the VS Code extension:

- Review `git diff --name-status <previous-tag>..HEAD -- extensions/vscode-lopper` and the corresponding commit log for source, manifest, and dependency changes.
- Add a dated entry for the release version to `extensions/vscode-lopper/CHANGELOG.md` whenever the extension version changes. Summarize every user-visible behavior change and shipped dependency update; development-only dependency changes do not need user-facing notes.
- Verify that `extensions/vscode-lopper/package.json`, the root package in `extensions/vscode-lopper/package-lock.json`, and the newest extension changelog entry all use the release version.

## Adapter docs checklist

If you add a new language adapter, update the contributor-facing docs and user-facing metadata in the same change:

- `docs/extensibility.md`: add the adapter to `Current adapters` and keep the "Adding a new adapter" checklist current.
- `internal/cli/usage.go`: update every `--language` list and the supported adapter IDs help text.
- `extensions/vscode-lopper/package.json`: update `lopper.language` enum values, descriptions, and extension marketplace copy if the adapter changes extension support.
- `extensions/vscode-lopper/src/languageConfiguration.ts`: update editor inference and auto-refresh behavior for the new adapter.
- `extensions/vscode-lopper/README.md`: update the extension adapter-mode docs and any pinned adapter lists.
- `README.md`: update the root supported adapter lists only after the contributor/docs updates above are correct.

## What to include in PRs

- Problem statement and intended behavior
- What changed and why
- List each local test command and its result, including `make ci`, `make demos-check`, the [local Linux checks and tests](docs/ci-usage.md), and manual commands or fixtures.
- Documentation updates for user-facing behavior, flags, workflow changes, and examples
- Feature flag lifecycle, release-lock, and graduation notes when the PR adds or changes flagged behavior
- Performance notes when memory benchmark deltas are intentional, including whether `memory-approved` is needed
- Backward compatibility notes (if any)

If your change impacts CLI behavior, flags, workflows, or documented examples, refresh the relevant docs and demo GIFs with `make demos` and include regenerated assets.

Use the PR template in `.github/PULL_REQUEST_TEMPLATE.md`.

## Security and conduct

Report vulnerabilities privately, as described in [SECURITY.md](SECURITY.md).
Community participation follows the [Contributor Covenant 2.1](CODE_OF_CONDUCT.md).

## Reporting bugs and requesting features

Use issue templates:

- Bug report: `.github/ISSUE_TEMPLATE/bug_report.yml`
- Feature request: `.github/ISSUE_TEMPLATE/feature_request.yml`

Please include reproduction steps and environment details for bugs.

## Project structure (high level)

- `cmd/lopper`: CLI entrypoint
- `internal/cli`: argument parsing and CLI shell
- `internal/analysis`: adapter orchestration and report merge
- `internal/lang/*`: language adapters
- `internal/report`: report model, formatting, baseline math
- `internal/ui`: TUI summary/detail
- `internal/runtime`: runtime trace parsing and annotation

Duplication comparisons fail if the intended target or scanner results are
incomplete. Fetch the target branch and sufficient history, then run
`make dup-check DUPLICATION_BASE=origin/<target>` for a local non-main comparison.
See [CI duplication checks](docs/ci-usage.md) for base selection and supported paths.

Collection normalization contracts and canonical owners are documented in
[Collection helper contracts](docs/collection-helpers.md).

When reusing repository fixtures or Git setup in tests, follow the
[test fixture helper contracts](docs/test-fixture-helpers.md) and preserve each
regression's permission, output, and failure boundaries.

Repository size and advisory test-clone reports are available with
`make --silent source-size-report DUPLICATION_BASE=origin/main`. See
[the methodology and helper ownership guidance](docs/source-size-report.md).

### Protected policy and stacked comparisons

Protected reuse snapshots, analysis results and protected suppression receipts use
version 2. `policy_source` (P) is the authenticated default-branch executable and
policy revision. The actual target B, child H and prospective merge M are data;
parent branch scripts, detector settings and baseline allowances are never adopted
as executable policy. The candidate inline-suppression report remains version 1.
A non-default target is eligible for stacked reuse analysis only when the child
head is in this repository and the target is the head of one unique open
same-repository PR whose chain of open parents reaches the default branch within
16 levels; branch names grant nothing. Parent closure/deletion or policy movement
revokes existing evidence even when new success is no longer eligible. Queue merge
admission remains main-only and requires P=B. See
[stacked gate maintenance](docs/stacked-gate-maintenance.md) for the revocation prerequisites.

See [native Windows hook validation](docs/contributor-checks.md#native-windows-hook-validation) for the dedicated drive and UNC integration suite.
