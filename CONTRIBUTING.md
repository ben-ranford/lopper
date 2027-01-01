# Contributing

Thanks for contributing to Lopper.

## Development setup

Requirements:

- Go `1.27.5` or newer (required by `go.mod`; upgrade older installations or allow Go to download the required toolchain)
- `zig` (required for cross-CGO release builds)
- `shellcheck` (required for `make ci`)
- Ruby (required for automation integrity YAML/JSON checks in `make ci`)
- Node.js 22.12 or newer (required for automation integrity, inline suppression checks, and VS Code extension tests)
- `golangci-lint` (optional for faster local runs; `make lint` auto-runs a pinned version)
- `gostyle` (optional for faster local runs; `make lint` auto-runs a pinned version)
- `actionlint` (optional for faster local runs; `make actionlint` auto-runs a pinned version)
- `govulncheck` (optional for faster local runs; `make vuln-check` auto-runs a pinned version)

From the root of a new clone, install the toolchain and the managed pre-commit hook:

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

The scripts package runs isolated subprocess fixtures with 16 parallel test slots,
independently of `GOMAXPROCS`. An explicit `go test -parallel` setting takes
precedence. Fixtures retain their own working directories and home directories,
and reuse the caller's standard Go build cache instead of rebuilding a fresh
cache for each normal, race and coverage run.
Hosted OS smoke and VS Code smoke jobs key their Go caches separately, allowing
each workload to retain its own compiler artifacts.

The VS Code smoke harness repairs a download cleanup defect in the locked
`@vscode/test-electron` 3.1.0 before importing it. Failed decompressors are closed
and reaped before a retry. The repair checks the dependency version and exact
affected source; review and retire it when upgrading to a fixed upstream version.
`make lint` uses golangci-lint's `--allow-serial-runners` to wait for its shared
global lock when another runner is active. It keeps the common temporary-directory
namespace and all lint checks; lock waiting has no fixed deadline, while the
configured analysis timeout still applies after acquisition.

`make hooks-install` installs or refreshes the managed hook in the repository's shared Git metadata, including upgrading an older installation. Every commit checks staged whitespace and Go formatting, then runs the applicable verification lane in a temporary worktree containing the exact staged snapshot (full `make ci` on unclassified changes); any applicable failure blocks the commit. Install the CI prerequisites above before using the hook. This executes the staged Makefile and scripts, so install and commit only in a checkout you trust. Unstaged edits are excluded, HEAD-based gates see the staged snapshot as a new commit, and the temporary worktree is removed afterward. Your branch and index are not changed. The installed hook snapshot stays fixed between explicit installations. Installation is the trust decision for that snapshot. At runtime, the Bash hook inventories main and linked checkouts using system Git, rejects selected Git/gofmt/make paths (including every symlink hop) inside any checkout, and carries a PATH without checkout directories into staged CI. External Homebrew and version-manager installations remain supported. Inventory errors fail closed; stale foreign worktree registrations are excluded without pruning them. Hook-owned Git commands disable pagers, filesystem monitors, and repository hooks. These guarantees cover hook-selected tools, not sandboxing the staged Makefile or scripts. `make hooks-uninstall` removes only Lopper's managed `core.hooksPath` setting. It deletes the managed snapshot after confirming no live worktree references it; if inspection is ambiguous or fails, it retains the snapshot. Cleanup also retains the snapshot when `HOME` differs from the account home, that home cannot be determined, or `XDG_CONFIG_HOME` selects a custom root, since those environments can hide durable global hook references.
A refresh with changed hook contents creates a complete executable in a new
directory under the shared `lopper-hooks` directory. Python 3 is required.
The installer changes the local Git configuration under Git's config lock
after it verifies the previous selection. A Git process that already selected
the previous directory can still run its hook. An unchanged refresh keeps the
current path. Refresh writes its selection after any shared config includes.
If a worktree setting overrides the shared selection before publication,
refresh stops and preserves the shared config. If Git reports an override
after publication, refresh reports that it updated the shared selection
and that the worktree uses a different hook. The worktree setting and both
executables remain intact. On POSIX, a completed generation
preserves traversal for users of
the shared hook directory and retains the previous hook's read and execute
permissions.

Uninstall removes managed entries from the shared repository-local config
when that config selects a managed path. If the last local entry is a custom
path, the earlier entries stay in place. Each worktree retains its own
explicit settings. After a refresh, repeated uninstall keeps the previous
generations available to processes that already selected them. Legacy cleanup
checks for concurrent publication under Git's config lock before removing the
old executable. It retains the executable if configuration or the audited
hook changed during inspection.

A first installation stages the complete hook before publishing it. If activation
fails, the installer rolls back its own configuration change when possible and
retains a usable hook if it cannot confirm the rollback.

When uninstalling an installation that has never been refreshed, Git removes
the managed and legacy entries in one configuration write. A failed write
stops cleanup. After checking references, cleanup moves the snapshot into a
private directory and checks its identity. If the entry changed, cleanup
restores a regular file when the destination is free. Otherwise, it reports
the recovery path and retains the entry there.

Cleanup audits every durable `core.hooksPath` value, including values hidden by higher-precedence overrides. It conservatively retains snapshots when system or global configuration contains relative hook paths or conditional includes, since other repositories may resolve those settings to the snapshot. Local and worktree conditional includes are evaluated in each owning worktree's context.
Staged whitespace validation requires Git 2.41 or newer, using native `--attr-source` with the tree produced by `git write-tree`. Unsupported Git fails closed rather than falling back to checkout attributes. Repository `.gitattributes` files, including nested overrides, come only from that staged tree; HEAD and unstaged working-tree attributes do not override it. Git's usual precedence remains: `info/attributes` overrides repository attributes, which override global and system attributes; `core.whitespace` supplies the default when no whitespace attribute overrides it. Local configuration and non-repository attributes remain trusted policy. The hook freezes a private index from the staged tree and reuses it for whitespace, formatting, and CI, preserving alternate-index and linked-worktree inputs without changing the caller's index or working files. Do not concurrently modify the committing index or policy configuration: the hook validates one captured tree, and cannot lock external changes through Git's eventual commit operation.

When amending, use `LOPPER_HOOK_AMEND=1 git commit --amend` so ancestry-based gates see the amended commit's original parents. Git does not tell pre-commit whether `--amend` was requested; without this explicit mode the snapshot models a new child of HEAD, so ancestry-based checks may differ from post-commit CI for a history rewrite.
The automation integrity gate requires Linux or macOS tooling with Ruby, Node.js, Python 3, and POSIX shell syntax support; Docker-based `act` runs should target Linux-backed jobs because hosted macOS runners are not available locally.
It also tracks newly introduced inline suppression markers in source files, so fix the underlying finding instead of adding `nosonar`, `nosec`, `nolint`, `noqa`, `eslint-disable`, `ts-ignore`, `ts-expect-error`, or coverage-bypass comments.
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
- Supported adapter pins: `cpp`, `dart`, `dotnet`, `elixir`, `go`, `js-ts`, `jvm`, `kotlin-android`, `php`, `python`, `ruby`, `rust`, `swift`, `powershell` (preview-gated by `powershell-adapter-preview`)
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
6. Open a pull request and complete the [pull request template](.github/PULL_REQUEST_TEMPLATE.md). In the validation section, list each local command, its result, and the full commit SHA it covers from `git rev-parse HEAD`. Update that evidence when you push a new revision. Wait for the required hosted checks on the proposed merge and address review comments before merging. GitHub may ask a maintainer to approve a workflow run from a fork. [GitHub Actions approval guidance](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/approve-runs-from-forks)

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
- Rolling builds enable every registered flag by default.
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

Native Windows hook-cleanup validation uses Git for Windows Bash, native Git and the bundled `stat`/`xargs` tools. The focused command is `go test -tags=lopper_native_windows -json -count=1 -timeout=10m ./scripts -run '^TestHooksCleanupNativeWindows$'`. Its drive and UNC cases require actual Windows execution; cross-compilation and POSIX spelling fixtures do not establish this behavior. UNC fixtures require an isolated runner-local SMB share: `LOPPER_NATIVE_SMB_LOCAL` names its local directory and `LOPPER_NATIVE_SMB_UNC` its `\\localhost\<share>` path. Provision the share for only the test account and remove it after the suite; do not use a production share. Missing provisioning fails the suite. The tests alter only their own repositories and child directories, leave global Git configuration unchanged, and require ambiguous references to retain the managed snapshot. The integrated CI job provisions and audits its fixture; missing evidence fails the job. Native behavior is accepted only when the hosted Windows run reports all sixteen drive/UNC child cases without skips.

This opt-in integration build tag keeps ordinary Windows package tests independent of SMB provisioning. The dedicated native job must audit every case; omitted tags, missing fixtures and empty test selections fail acceptance. Supply absolute independently provisioned `LOPPER_NATIVE_GIT` and `LOPPER_NATIVE_BASH` paths with Git Bash’s genuine bundled utilities on the trusted child PATH. Keep the actual account HOME and durable Git configuration. Only a protected current-account NTFS directory and current-account share are supported. Commands use the existing Windows Job Object owner; fixture deletion is deferred to the independent outer owner if command cleanup cannot prove quiescence. The workflow preserves setup, owner, teardown and receipt evidence for review. A real hosted Windows pass is still required to establish native execution behavior.
