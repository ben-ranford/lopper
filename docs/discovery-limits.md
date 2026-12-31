# Discovery and lockfile coverage

Swift automatic detection uses Carthage metadata after it confirms a regular Swift source file. The Carthage source probes read up to 2,048 directory entries for the repository root and up to 2,048 more shared across nested Carthage roots. They inspect directory candidates in sorted order after reaching the end of each listing. If the entry budget runs out first, the unfinished directory contributes no evidence. The probe resumes open directories when other candidates finish and reuses completed source evidence across nested roots. It skips symbolic links and limits descent to 32 directory levels.

If automatic selection finds no adapter and the Swift Carthage probe is incomplete, Lopper reports `incomplete source discovery: swift`. You can select Swift explicitly with `--language swift`.

Lockfile drift is a separate check from usage ranking. `internal/app/lockfile_drift_ruleset.go` compares manifests with lockfiles for npm (`package-lock.json`, `npm-shrinkwrap.json`, `yarn.lock`, `pnpm-lock.yaml`, `bun.lockb`), Bundler, Composer, Cargo, Go modules (`go.sum`), Pipenv, Poetry, and uv. The stable `lockfile-drift-ecosystem-expansion` flag, on by default, adds .NET `packages.lock.json`, Dart, Elixir, and SwiftPM.

JavaScript workspace discovery for ranked reports uses one budget across all workspace search roots. It limits traversal to 32,768 entries and 2,048 candidate package manifests. It also limits pattern matching work and accepts up to 256 workspace patterns of at most 1,024 bytes each. If discovery reaches a limit, the report includes the results collected so far and records the repository-level coverage gap `js-workspace-catalog-truncated`.
