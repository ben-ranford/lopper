package cli

const usage = `Usage:
  lopper [--version] [tui]
  lopper tui [--repo PATH] [--config PATH] [--language auto|all|js-ts|python|cpp|jvm|kotlin-android|go|php|ruby|rust|dotnet|elixir|swift|dart|powershell] [--top N] [--filter TEXT] [--sort name|waste] [--page-size N] [--ui-preference stave|legacy|ask] [--snapshot PATH] [--baseline PATH] [--baseline-store DIR] [--baseline-key KEY]
  lopper analyse <dependency> [--repo PATH] [--scope-mode repo|package|changed-packages] [--format table|csv|json|sarif|pr-comment|cyclonedx-json] [--language auto|all|js-ts|python|cpp|jvm|kotlin-android|go|php|ruby|rust|dotnet|elixir|swift|dart|powershell] [--cache=true|false] [--cache-path PATH] [--cache-readonly] [--runtime-profile node-import|node-require|browser-import|browser-require] [--baseline PATH] [--baseline-store DIR] [--baseline-key KEY] [--save-baseline] [--baseline-label LABEL] [--runtime-trace PATH] [--runtime-test-command CMD] [--advisory-source PATH] [--config PATH] [--include GLOBS] [--exclude GLOBS] [--lockfile-drift-policy off|warn|fail] [--license-deny SPDXS] [--license-fail-on-deny] [--license-provenance-registry] [--notify-on always|breach|regression|improvement] [--notify-slack URL] [--notify-teams URL] [--enable-feature NAME] [--disable-feature NAME] [--suggest-only | (--apply-codemod --apply-codemod-confirm [--allow-dirty])]
  lopper analyse --top N [--repo PATH] [--scope-mode repo|package|changed-packages] [--format table|csv|json|sarif|pr-comment|cyclonedx-json] [--language auto|all|js-ts|python|cpp|jvm|kotlin-android|go|php|ruby|rust|dotnet|elixir|swift|dart|powershell] [--cache=true|false] [--cache-path PATH] [--cache-readonly] [--runtime-profile node-import|node-require|browser-import|browser-require] [--baseline PATH] [--baseline-store DIR] [--baseline-key KEY] [--save-baseline] [--baseline-label LABEL] [--runtime-trace PATH] [--runtime-test-command CMD] [--advisory-source PATH] [--config PATH] [--include GLOBS] [--exclude GLOBS] [--lockfile-drift-policy off|warn|fail] [--license-deny SPDXS] [--license-fail-on-deny] [--license-provenance-registry] [--notify-on always|breach|regression|improvement] [--notify-slack URL] [--notify-teams URL] [--enable-feature NAME] [--disable-feature NAME] [--fail-on-increase PERCENT]
  lopper dashboard --repos PATH1,PATH2 [--format json|csv|html] [--top N] [--language auto|all|js-ts|python|cpp|jvm|kotlin-android|go|php|ruby|rust|dotnet|elixir|swift|dart|powershell] [--scope-mode repo|package|changed-packages] [--include GLOBS] [--exclude GLOBS] [--runtime-profile PROFILE] [--runtime-trace PATH] [--cache=true|false] [--cache-path PATH] [--cache-readonly] [--notify-on always|regression|improvement] [--notify-slack URL] [--notify-teams URL] [--output PATH] [--baseline-store DIR] [--baseline-key KEY] [--baseline-label LABEL] [--save-baseline] [--enable-feature NAME] [--disable-feature NAME]
  lopper dashboard --config lopper-org.yml [--format json|csv|html] [--top N] [--language auto|all|js-ts|python|cpp|jvm|kotlin-android|go|php|ruby|rust|dotnet|elixir|swift|dart|powershell] [--scope-mode repo|package|changed-packages] [--include GLOBS] [--exclude GLOBS] [--runtime-profile PROFILE] [--runtime-trace PATH] [--cache=true|false] [--cache-path PATH] [--cache-readonly] [--notify-on always|regression|improvement] [--notify-slack URL] [--notify-teams URL] [--output PATH] [--baseline-store DIR] [--baseline-key KEY] [--baseline-label LABEL] [--save-baseline] [--enable-feature NAME] [--disable-feature NAME]
  lopper baseline list [--store DIR] [--format table|json] [--limit N]
  lopper baseline show KEY [--store DIR] [--format table|json]
  lopper advisory sync osv --cache-path PATH [--source-url URL] [--output PATH] [--enable-feature advisory-osv-sync-preview] [--disable-feature NAME]
  lopper advisory status --cache-path PATH [--output PATH] [--enable-feature advisory-osv-sync-preview] [--disable-feature NAME]
  lopper pr-review --base SHA --head SHA [--repo PATH] [--format markdown|json] [--language auto|all|js-ts|python|cpp|jvm|kotlin-android|go|php|ruby|rust|dotnet|elixir|swift|dart|powershell] [--top N] [--scope-mode repo|package|changed-packages] [--advisory-source PATH] [--license-deny SPDXS] [--material-waste-bytes N] [--max-rows N] [--fail-on-regression] [--enable-feature dependency-surface-pr-review-preview]
  lopper features [--format table|json] [--channel dev|rolling|release] [--release VERSION]
  lopper profile apply strict|balanced|noise-reduction [--output PATH] [--force] [--enable-feature threshold-profiles]
  lopper mcp

Options:
  --repo PATH                Repository path (default: .)
  --top N                    Rank top N dependencies by waste
  --scope-mode MODE          Analysis scope mode: repo, package, or changed-packages (default: package)
  --format table|csv|json|sarif|pr-comment|cyclonedx-json
                             Output format for analyse (default: table)
                             cyclonedx-json is preview-gated by sbom-attestation-exports-preview
  --language ID              Language adapter (default: auto)
                             Supported IDs: auto, all, js-ts, python, cpp, jvm, kotlin-android, go, php, ruby, rust, dotnet, elixir, swift, dart, powershell
  --cache=true|false         Enable or disable incremental analysis cache (default: true)
  --cache-path PATH          Cache directory path (default: <repo>/.lopper-cache)
  --cache-readonly           Read cache entries but do not write misses
  --runtime-profile PROFILE  Conditional exports runtime profile (default: node-import)
  --baseline PATH            Baseline report (JSON) for comparison
  --baseline-store DIR       Directory for immutable keyed baseline snapshots
  --baseline-key KEY         Key to load from baseline snapshot directory
  --save-baseline            Save current run as immutable baseline snapshot
  --baseline-label LABEL     Label key to use when saving baseline snapshots
  --runtime-trace PATH       Runtime import trace (NDJSON) for annotations
  --runtime-test-command CMD Run an allowlisted command with runtime hooks before analysis
                             Stable Python forms: pytest; python -m pytest; python3 -m pytest;
                             python -m unittest; python3 -m unittest;
                             uv run pytest; uv run -- pytest; uv run python -m pytest;
                             uv run python3 -m pytest; uv run -- python -m pytest;
                             uv run -- python3 -m pytest; uv run python -m unittest;
                             uv run python3 -m unittest; uv run -- python -m unittest;
                             uv run -- python3 -m unittest (runner arguments may follow each form)
  --advisory-source PATH     Local vulnerability advisory source (preview-gated by reachability-vulnerability-prioritization-preview)
  --source-url URL           OSV snapshot URL for advisory sync
  --repos PATH1,PATH2        Comma-separated repo paths for org dashboard input
  --base SHA                 Full immutable base commit SHA for pr-review
  --head SHA                 Full immutable head commit SHA for pr-review
  --material-waste-bytes N   Estimated unused byte increase required for a material PR regression (default: 1024)
  --max-rows N               Maximum Markdown rows per pr-review section (default: 20)
  --fail-on-regression       Exit non-zero when pr-review finds new regression rows
  --baseline-store DIR       Directory for immutable keyed dashboard baseline snapshots
  --baseline-key KEY         Baseline snapshot key for dashboard comparison
  --baseline-label LABEL     Label key to use when saving dashboard baselines
  --save-baseline            Save current dashboard run as an immutable baseline snapshot
  --store DIR                Baseline discovery store (default: .artifacts/lopper-baselines)
  --limit N                  Maximum snapshots returned by baseline list (default: 50)
  --include GLOBS            Comma-separated include path globs (repeatable; CLI overrides config scope.include)
  --exclude GLOBS            Comma-separated exclude path globs (repeatable; CLI overrides config scope.exclude)
  --suggest-only             Generate deterministic patch previews for safe remediation suggestions
  --apply-codemod            Apply deterministic patch previews for safe remediation suggestions
  --apply-codemod-confirm    Required confirmation flag for --apply-codemod
  --allow-dirty              Allow --apply-codemod to run in a dirty git worktree
  --config PATH              Config file path for analyse, pr-review, and tui (relative to repo; default: .lopper.yml/.lopper.yaml/lopper.json)
  --enable-feature NAME      Feature flag name or code to enable (repeatable, comma-separated)
  --disable-feature NAME     Feature flag name or code to disable (repeatable, comma-separated)
  --output PATH, -o PATH     Write command output to file instead of stdout
  --force                    Allow profile apply to overwrite an existing output file
  --lockfile-drift-policy MODE
                              Lockfile drift policy (off, warn, fail; default: warn)
  --license-deny SPDXS        Comma-separated denied SPDX IDs (e.g. GPL-3.0-only,AGPL-3.0-only)
  --license-fail-on-deny      Fail when denied licenses are detected
  --license-provenance-registry
                              Opt in to registry provenance heuristics for JS/TS dependencies
  --notify-on MODE            Notify on always|regression|improvement (analyse also supports breach)
  --notify-slack URL          Slack webhook URL (trusted CLI or env only; CLI > env)
  --notify-teams URL          Teams webhook URL (trusted CLI or env only; CLI > env)
  --threshold-fail-on-increase N
                              Fail when waste increase is greater than N (CLI > config > defaults)
  --threshold-low-confidence-warning N
                              Warn in --language all mode when adapter confidence is below N
  --threshold-min-usage-percent N
                              Min used export percent before low-usage recommendations are emitted
  --threshold-max-uncertain-imports N
                              Fail when unresolved dynamic import/require usage count exceeds N
  --threshold-reachable-vuln-priority PRIORITY
                              Fail when reachable vulnerability priority meets off|low|medium|high|critical (same preview gate as --advisory-source)
  --score-weight-usage N      Relative removal-candidate weight for usage signal (default: 0.50)
  --score-weight-impact N     Relative removal-candidate weight for impact signal (default: 0.30)
  --score-weight-confidence N Relative removal-candidate weight for confidence signal (default: 0.20)
  --snapshot PATH            Write a non-interactive TUI snapshot to file
  --filter TEXT              Filter dependency names (TUI)
  --sort name|waste          Sort TUI output (default: waste)
  --ui-preference CHOICE    Remember stave or legacy, or ask again (interactive TUI only)
  --page-size N              TUI page size (default: 10)
  --baseline PATH            Baseline report (JSON) for TUI comparison
  --baseline-store DIR       Directory for immutable keyed TUI baseline snapshots
  --baseline-key KEY         Baseline snapshot key for TUI comparison
  TUI commands:
    apply-codemod [dep] --confirm [--allow-dirty]
                              Apply safe codemod suggestions shown in dependency detail
    save-baseline [label] [--store DIR] [--key KEY]
                              Save the current TUI report; defaults to .artifacts/lopper-baselines and commit:<HEAD>
    compare-baseline <key|file> [--store DIR]
                              Refresh TUI summary/detail views with baseline deltas
  --fail-on-increase PERCENT Legacy alias for --threshold-fail-on-increase
  --version                  Show CLI version metadata
  mcp                        Run a local stdio MCP server with read-only dependency analysis tools
  -h, --help                 Show this help text
`

func Usage() string {
	return usage
}
