# Threshold Tuning Guide

This guide explains how to tune `lopper` threshold behavior for CI quality gates and report noise levels.

## What each threshold does

- `fail_on_increase_percent`: fails the command when `wasteIncreasePercent` is greater than this value.
- `low_confidence_warning_percent`: emits warning in `--language all` mode when adapter confidence is below this value.
- `min_usage_percent_for_recommendations`: controls when low-usage recommendations are emitted for dependencies.
- `removal_candidate_weight_usage`: relative weight for removal-candidate usage signal.
- `removal_candidate_weight_impact`: relative weight for removal-candidate impact signal.
- `removal_candidate_weight_confidence`: relative weight for removal-candidate confidence signal. This uses `dependencies[].reachabilityConfidence.score` in v2; `removalCandidate.confidence` remains as the compatibility alias in report output.
- `license_deny`: SPDX deny list used for license policy checks.
- `license_fail_on_deny`: fail CI when denied licenses are detected.
- `license_include_registry_provenance`: opt-in JS/TS registry provenance heuristics (default local-only).
- `reachable_vulnerability_priority`: fail CI when reachable local advisory findings meet or exceed this reachability-weighted priority (`off`, `low`, `medium`, `high`, or `critical`).

Default values:

- `fail_on_increase_percent: -1` (disabled)
- `low_confidence_warning_percent: 40`
- `min_usage_percent_for_recommendations: 40`
- `removal_candidate_weight_usage: 0.50`
- `removal_candidate_weight_impact: 0.30`
- `removal_candidate_weight_confidence: 0.20`
- `reachable_vulnerability_priority: off`
- `license_deny: []`
- `license_fail_on_deny: false`
- `license_include_registry_provenance: false`

Validation ranges:

- `fail_on_increase_percent` is `-1` (disabled) or `>= 0`
- `low_confidence_warning_percent` in `[0, 100]`
- `min_usage_percent_for_recommendations` in `[0, 100]`
- `reachable_vulnerability_priority` is one of `off`, `low`, `medium`, `high`, or `critical`
- `removal_candidate_weight_*` values must be `>= 0`
- At least one removal-candidate weight must be greater than `0`

## Ways to set thresholds

Use a built-in profile to generate a loader-ready config without copying YAML from this guide:

```bash
lopper profile apply balanced \
  --enable-feature threshold-profiles
```

Write a starter repo config:

```bash
lopper profile apply strict \
  --enable-feature threshold-profiles \
  --output .lopper.yml
```

`profile apply` refuses to overwrite an existing output file. Pass `--force` only when you intentionally want to replace it:

```bash
lopper profile apply noise-reduction \
  --enable-feature threshold-profiles \
  --output .lopper.yml \
  --force
```

`threshold-profiles` is a stable feature flag and is enabled by default in every build channel. The legacy `threshold-profiles-preview` name remains accepted in v2.0.0 for compatibility and rollback testing.

Use CLI flags for per-run overrides:

```bash
lopper analyse --top 20 \
  --repo . \
  --language all \
  --threshold-fail-on-increase 2 \
  --threshold-low-confidence-warning 35 \
  --threshold-min-usage-percent 45 \
  --enable-feature reachability-vulnerability-prioritization-preview \
  --advisory-source security/lopper-advisories.yml \
  --threshold-reachable-vuln-priority high \
  --license-deny GPL-3.0-only,AGPL-3.0-only \
  --license-fail-on-deny \
  --license-provenance-registry \
  --score-weight-usage 0.50 \
  --score-weight-impact 0.30 \
  --score-weight-confidence 0.20
```

Use repo config for team defaults (`.lopper.yml`, `.lopper.yaml`, or `lopper.json` in repo root):

```yaml
thresholds:
  fail_on_increase_percent: 2
  low_confidence_warning_percent: 35
  min_usage_percent_for_recommendations: 45
  license_deny:
    - GPL-3.0-only
    - AGPL-3.0-only
  license_fail_on_deny: true
  license_include_registry_provenance: false
  reachable_vulnerability_priority: high
  removal_candidate_weight_usage: 0.50
  removal_candidate_weight_impact: 0.30
  removal_candidate_weight_confidence: 0.20
advisories:
  source: security/lopper-advisories.yml
features:
  enable:
    - reachability-vulnerability-prioritization-preview
```

Local advisory ingestion is gated by
`reachability-vulnerability-prioritization-preview`. `advisories.source` points
to a local JSON or YAML advisory file and resolves relative to the config file.
Use one document per file. Put all YAML advisory entries in that document.
YAML comments and trailing whitespace are allowed. Lopper does not fetch a
proprietary or network vulnerability database for this gate. The finding
priority combines local advisory severity with reachability confidence, runtime
usage correlation, and static import/export evidence.

You can also pass an explicit local config path:

```bash
lopper analyse --top 20 --repo . --config path/to/lopper.yml
```

Use reusable policy packs in config:

```yaml
policy:
  packs:
    - ./policies/org-defaults.yml
    - ./policies/team-overrides.yml
thresholds:
  fail_on_increase_percent: 2
```

The `--config` value and every policy-pack reference must be local files. HTTP and HTTPS URLs are disabled for both, including pinned URLs. Download and review a config or pack before referencing its local path.

Policy precedence is deterministic:

`CLI > repo config > imported policy packs > defaults`

## Recommended tuning profiles

| Profile | Use when | `fail_on_increase_percent` | `low_confidence_warning_percent` | `min_usage_percent_for_recommendations` | `removal_candidate_weight_usage` | `removal_candidate_weight_impact` | `removal_candidate_weight_confidence` |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `strict` | You want faster regression detection and are okay with more warnings. | 1 | 55 | 60 | 0.60 | 0.25 | 0.15 |
| `balanced` | You want stable signal without over-triggering. | 2 | 40 | 40 | 0.50 | 0.30 | 0.20 |
| `noise-reduction` | Your repository currently produces too many warnings or recommendations. | 5 | 25 | 25 | 0.35 | 0.25 | 0.40 |

Use `lopper profile apply NAME --enable-feature threshold-profiles` to print the exact YAML for any profile.

## How to verify effective values

Table output includes an `Effective thresholds` section.

JSON output includes `effectiveThresholds`:

```bash
lopper analyse --top 20 --repo . --language all --format json | jq '.effectiveThresholds'
```

The full merged policy is available as `effectivePolicy` (sources, thresholds, and removal-candidate weights):

```bash
lopper analyse --top 20 --repo . --language all --format json | jq '.effectivePolicy'
```

`effectivePolicy.mergeTrace` records which source supplied each effective field, so you can see whether a value came from CLI flags, repo config, imported policy packs, or defaults.

## CI usage notes

- If `fail_on_increase_percent` is above `0`, you need `--baseline PATH` for compare mode.
- If `license_fail_on_deny` is enabled, CI exits non-zero when denied licenses appear, and baseline comparison highlights `newDeniedLicenses`.
- If `reachable_vulnerability_priority` is not `off`, CI exits non-zero when
  reachable advisory findings meet or exceed that priority. With a baseline,
  only `baselineComparison.newReachableVulnerabilities` are gated; without a
  baseline, current reachable findings are gated. Matches marked
  `versionStatus: "unevaluable"` are an explicit fail-closed exception here:
  they regress for every non-`off` threshold because Lopper could not confirm
  the installed version is safe.
- You can use immutable keyed snapshots instead of a raw file path:
  - Save baseline: `--baseline-store DIR --save-baseline` (defaults key to `commit:<sha>`)
  - Save labeled baseline: add `--baseline-label LABEL`
  - Compare baseline: `--baseline-store DIR --baseline-key KEY`
- The TUI summary also accepts `--baseline`, `--baseline-store`, and `--baseline-key` to show compare-mode deltas in the interactive view.
- Legacy alias `--fail-on-increase` is supported and maps to `--threshold-fail-on-increase`.
- Avoid defining the same threshold key twice in config (for example both top-level and under `thresholds`) because that returns a validation error.
