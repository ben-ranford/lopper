# Feature Flags

Lopper uses feature flags when a behavior needs to merge before it is ready to become a stable default.
Flags are registered in `internal/featureflags/features.json`, can be enabled by users, and are resolved differently for development, rolling, and release builds.

## Lifecycle States

| State | Meaning | Default behavior |
| --- | --- | --- |
| `preview` | Merged but still under validation, rollout, or API review. | Disabled in `dev` and `release` builds unless explicitly enabled. Enabled by default in `rolling` builds. |
| `stable` | Accepted as normal behavior for all supported users. | Enabled by default in every build channel. |

Preview flags with `explicitOnly: true` stay disabled by default in every build
channel, including rolling. Users can still enable them explicitly. The
graduation helper clears this restriction when promoting a flag to stable.

Merging an implementation PR does not by itself graduate a feature.
When a feature issue is targeted to a stable release, keep that issue open until its registry lifecycle changes from `preview` to `stable` and the behavior is ready to be a release default; do not split graduation into a second issue.

Stable releases can still ship preview features.
Those preview features stay default-off unless a release-specific lock enables them for that release.

## Feature Codes

Every registered feature has an immutable generated code such as `LOP-FEAT-0001`.
Use the helper to allocate codes instead of editing the number by hand:

```bash
make feature-flag NAME=example-preview DESCRIPTION="Short user-facing description"
```

or:

```bash
go run ./tools/featureflag add \
  --name example-preview \
  --description "Short user-facing description"
```

The helper appends a `preview` entry to `internal/featureflags/features.json`.
Codes are stable identifiers for config, release reports, and release locks:

```json
[
  {
    "code": "LOP-FEAT-0001",
    "name": "example-preview",
    "description": "Short user-facing description",
    "lifecycle": "preview"
  }
]
```

Do not renumber or recycle a feature code after it has shipped in any rolling or stable artifact.
Avoid renaming shipped features; if a name must change, keep the code and record the old name in `deprecatedNames`.

Validate the registry and release locks before opening a PR:

```bash
go run ./tools/featureflag validate
```

PRs that introduce opt-in behavior use `preview(scope): summary`, must add at least one new feature flag entry, and keep every new flag in the `preview` lifecycle.
Graduation PRs use `feat(flags): graduate ...` and promote an existing flag from `preview` to `stable`; this explicit title transition is what permits the next minor release.
The PR enforcement workflow keeps a sticky report on feature PRs and on any PR that violates the preview-lifecycle rule.

## User Activation

Preview flags can be enabled or disabled by code or name.
For `analyse`, `pr-review`, and `tui`, explicit CLI choices override the effective repository/policy-pack configuration for the same feature. Configuration overrides build-channel and release-lock defaults; unrelated feature choices retain their existing values. Names, immutable codes, and supported deprecated aliases identify the same feature.

Interactive Stave launches also support a personal preview preference, below
CLI and repository/policy choices but above defaults. This is dedicated UI
consent, not a global feature settings system. See [personal preview choice](stave-tui-preview.md#personal-preview-choice)
for eligibility, storage, `--ui-preference=stave|legacy|ask`, and recovery.

For example:

```bash
lopper analyse lodash \
  --repo . \
  --enable-feature LOP-FEAT-0001
```

```bash
lopper analyse lodash \
  --repo . \
  --disable-feature example-preview
```

Repo config uses a `features` section:

```yaml
features:
  enable:
    - LOP-FEAT-0001
```

With `features.enable: [LOP-FEAT-0001]` in config, `--disable-feature LOP-FEAT-0001` temporarily disables that feature for one invocation. Conversely, `features.disable: [LOP-FEAT-0001]` with `--enable-feature LOP-FEAT-0001` enables it. These CLI overrides do not edit configuration files. The same precedence applies to `lopper pr-review --base <sha> --head <sha>`.

Within either config or CLI arguments, enabling and disabling the same feature is still an error, including through different names or codes. Unknown references and conflicts in effective configuration remain errors even when a CLI choice would override them. Deprecated aliases still produce warnings when their configuration choice is overridden.

Policy-pack traversal and list semantics are unchanged: later packs and local configuration replace an explicitly supplied enable or disable list, and an explicit empty list clears its inherited values before CLI choices are applied.

### Command configuration coverage

| Command | Repository feature configuration | Explicit feature CLI overrides |
| --- | --- | --- |
| `analyse`, `pr-review` | Discovered config or `--config`, including policy packs | Yes; CLI wins per feature |
| `tui`, bare `lopper` | Discovered config under the selected repository; `tui --config` accepts absolute or repository-relative paths | Yes for `tui`; bare `lopper` uses the current repository |
| `dashboard` | Repository `features` are not loaded for activation; its `--config` selects dashboard configuration | Yes |
| `baseline`, `advisory`, `profile` | Repository `features` are not loaded for activation | Yes on their supported operations |
| `mcp` server startup | Repository `features` are not loaded for server activation | Yes; controls server startup features |
| MCP tool calls | Analysis, codemod apply, and baseline save load repository/policy-pack features; `list_languages` does so when `repoPath` or `configPath` is supplied. Dashboard baseline save does not load repository features. | Tool arguments `enableFeatures` and `disableFeatures` are combined with config; opposing choices produce a conflict rather than overriding config |
| `features` | Reports build/channel/release defaults, not repository configuration | No enable/disable overrides |

TUI discovery uses `.lopper.yml`, `.lopper.yaml`, then `lopper.json`. Invalid discovered files and missing explicit paths fail before the UI starts. Config support does not introduce prompts or write preferences. For Stave, an effective config enable counts as explicit consent just like `--enable-feature`; defaults alone never select the preview. See [Stave activation and rollback](stave-tui-preview.md).

Stable features may keep deprecated legacy names for one major release boundary.
When a stable feature drops a `-preview` suffix, use the stable name in docs, examples, release reports, and manifests; keep the old preview name in `deprecatedNames` so existing config and explicit rollback commands continue to resolve.

Use `lopper features` to inspect the resolved defaults for a channel:

```bash
lopper features --format table
lopper features --format json --channel rolling
lopper features --format json --channel release --release v1.4.2
```

## v1.8 Stable Defaults

Use these stable names in v1.8 and later. The deprecated compatibility names remain accepted for existing configuration and explicit rollback commands.

| Code | Stable name | Deprecated compatibility name |
| --- | --- | --- |
| `LOP-FEAT-0014` | `python-runtime-capture` | `python-runtime-capture-preview` |
| `LOP-FEAT-0016` | `python-codemod-suggestions` | `python-codemod-suggestions-preview` |
| `LOP-FEAT-0018` | `python-runner-profiles` | - |
| `LOP-FEAT-0019` | `baseline-store-discovery` | `baseline-store-discovery-preview` |
| `LOP-FEAT-0020` | `vscode-preview-capability-parity` | - |

`LOP-FEAT-0013`, `LOP-FEAT-0015`, and `LOP-FEAT-0017` remain preview. They are enabled by default in rolling builds; dev and release defaults follow the [build channel rules](#build-channels).

## Preview flags introduced in v1.8.3

These features remain preview-only. Consult the resolved feature catalog for build-channel defaults and release locks:

| Code | Name |
| --- | --- |
| `LOP-FEAT-0021` | `dependency-identity-preview` |
| `LOP-FEAT-0022` | `advisory-osv-sync-preview` |
| `LOP-FEAT-0023` | `vulnerability-exceptions-vex-preview` |
| `LOP-FEAT-0024` | `spdx-sbom-export-preview` |
| `LOP-FEAT-0025` | `dashboard-cyclonedx-portfolio-preview` |
| `LOP-FEAT-0026` | `remediation-routing-summaries-preview` |
| `LOP-FEAT-0027` | `action-dashboard-mode-preview` |
| `LOP-FEAT-0028` | `dependency-surface-pr-review-preview` |

<a id="v2-stable-alias-migration"></a>

## Stable aliases and compatibility

Use the stable names below for current builds. The deprecated preview names remain accepted and emit deprecation guidance when used as explicit CLI feature overrides.

| Legacy preview name | Stable name |
| --- | --- |
| `dart-source-attribution-preview` | `dart-source-attribution` |
| `lockfile-drift-ecosystem-expansion-preview` | `lockfile-drift-ecosystem-expansion` |
| `swift-carthage-preview` | `swift-carthage` |
| `powershell-adapter-preview` | `powershell-adapter` |
| `go-vendored-provenance-preview` | `go-vendored-provenance` |
| `baseline-provenance-runtime-context-preview` | `baseline-provenance-runtime-context` |
| `vscode-multi-root-workflows-preview` | `vscode-multi-root-workflows` |
| `mcp-server-preview` | `mcp-server` |
| `threshold-profiles-preview` | `threshold-profiles` |
| `dashboard-remote-repos-preview` | `dashboard-remote-repos` |
| `python-runtime-trace-preview` | `python-runtime-trace` |
| `mcp-mutation-tools-preview` | `mcp-mutation-tools` |

## Build Channels

Build channel controls default behavior before explicit user overrides:

- `dev`: stable flags are on, preview flags are off.
- `rolling`: stable and preview flags are on except explicit-only previews.
- `release`: stable flags are on; previews are off unless the release has a lock, and explicit-only previews never default on.

Release and rolling workflows set the build channel through build metadata.
Local builds default to `dev`.

## Release Locks

Release locks live in `internal/featureflags/release_locks.json`.
They make selected non-explicit-only preview features default-on for one release artifact without graduating the feature to `stable`.

Example:

```json
[
  {
    "release": "v1.4.2",
    "defaultOn": ["LOP-FEAT-0001"],
    "notes": {
      "LOP-FEAT-0001": "Preview shipped default-on for release validation."
    }
  }
]
```

`release` may include or omit the leading `v`.
`defaultOn` and `notes` keys may use feature codes or names, but codes are preferred in release locks because names can change.

Release locks are for release defaults only:

- They do not mark a feature stable.
- They do not affect rolling defaults or override an explicit-only preview.
- They do not replace user overrides. A user can still disable a locked preview feature explicitly.

Release-please prepares stable release PRs, but it does not infer feature stability.
Use the release PR as the final review point for any release lock that should make a preview feature default-on in that release.
If the feature should become a default in all later releases, graduate it with a separate registry lifecycle change.

Before merging a release lock, reviewers should confirm:

- the feature exists in `features.json`
- the feature is still `preview`
- the release tag matches the release being prepared
- the release notes explain why the preview is default-on
- `go run ./tools/featureflag validate` passes

## Release Reports

The release workflows generate a feature flag block for release notes.
Maintainers can preview the same output locally:

```bash
go run ./tools/featureflag report --channel rolling --release rolling-test
```

```bash
go run ./tools/featureflag report \
  --channel release \
  --release v1.4.2 \
  --previous-catalog .artifacts/previous-features.json
```

The report groups:

- stable flags enabled by default since the previous catalog, when provided
- preview flags available by opt-in
- preview flags enabled by rolling or locked default-on for a release
- newly added preview flags since the previous catalog, when provided

Release-please PRs also receive an automated sticky comment with the same release-channel feature flag report plus promotion guidance:

- edit `internal/featureflags/release_locks.json` to ship a preview flag default-on for that release only
- run `graduate-feature.yml` to open a dedicated PR that changes a flag from `preview` to `stable`

After a stable release publishes, the release workflow stamps `firstStableRelease` on any flags that shipped in that release for the first time. The stamp records shipping history only: release PR comments list every flag whose lifecycle remains `preview` as a graduation candidate, whether or not it has a stamp.

## Graduation

Graduation is a deliberate registry update from `preview` to `stable`.
Do it in a PR that names the evidence, not as an automatic side effect of merging the preview implementation.

Minimum evidence for graduation:

- the feature has shipped in rolling and its enabled behavior has been validated (explicit opt-in for explicit-only previews)
- tests cover the stable path and the disabled/compatibility path when one remains
- docs and examples describe the stable behavior
- no open Sonar, Copilot, or review issues remain for the feature
- release notes or PR notes identify whether any release lock should be removed or kept for historical release reporting

Use the local helper when preparing a graduation change by hand:

```bash
make feature-flag-graduate FEATURE=LOP-FEAT-0001
```

or:

```bash
go run ./tools/featureflag graduate --feature example-preview
```

Maintainers can also use the assisted workflow to open a graduation PR with the required evidence already in the body:

```bash
gh workflow run graduate-feature.yml \
  -f feature=LOP-FEAT-0001 \
  -f evidence="Rolling builds have shipped this enabled, tests cover the stable path, and docs are updated." \
  -f compatibility_notes="No breaking config changes; disable with --disable-feature if rollback is needed." \
  -f release_lock_notes="Remove future locks for this feature after the PR merges."
```

The workflow promotes the registry lifecycle to stable, clears `explicitOnly`,
and opens a PR.
It does not merge the PR, remove release locks automatically, or infer stability from release-please.
It defaults the graduation PR to the `v1.6.0` milestone and `target-series:1.6.x` label.
Use the optional `issue` and `milestone` inputs when the graduation belongs somewhere other than the current feature flagging rollout issue.

After graduation, future release builds enable the feature by default through `lifecycle: "stable"`.
Remove release locks for future releases when they are no longer needed.

## Process

1. Open or update the feature issue with the user impact, rollout risk, and acceptance criteria.
2. Decide whether the work needs a flag. User-visible behavior changes, risky heuristics, release workflow changes, new default policies, or incomplete features should be flagged.
3. Generate the feature code with `make feature-flag`.
4. Implement the behavior so `preview` is default-off in release builds but default-on in rolling builds.
5. Add CLI/config examples or docs when users can opt in.
6. Use release locks only when a stable release should turn on a preview feature before graduation.
7. Graduate in a later PR with `make feature-flag-graduate` or the `graduate-feature.yml` workflow when the evidence is strong enough for stable defaults.
8. Clean up obsolete preview code paths, release locks, and docs after graduation.
