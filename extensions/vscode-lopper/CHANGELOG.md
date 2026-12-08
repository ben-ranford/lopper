# Changelog

## 1.9.0 (2026-12-08)

- Updated VS Code behavior: reject unavailable workspace paths
- Updated VS Code behavior: centralize analysis option policy
- deps: clear VS Code development audit findings
- deps: update dependency tar to v8
- Updated the bundled `tar` dependency from 7.5.24 to 8.1.5.

## 1.8.13 (2026-12-02)

- No user-visible VS Code extension changes.

## 1.8.12 (2026-12-02)

- Updated VS Code behavior: centralize workspace path handling
- Updated the bundled `tar` dependency from 7.5.22 to 7.5.24.

## 1.8.11 (2026-11-20)

- No user-visible VS Code extension changes.

## 1.8.10 (2026-11-20)

- ci: reap failed downloads and parallelise isolated fixtures
- Updated VS Code behavior: bound Gradle reads during Android inference

## 1.8.9 (2026-10-05)

- No user-visible VS Code extension changes.

## 1.8.8 (2026-09-22)

- Updated the bundled `adm-zip` dependency from 0.6.0 to 0.6.1.

## 1.8.7 (2026-09-10)

- Updated VS Code behavior: chore(deps): update dependency mocha to v12 with VS Code test compatibility (#1545).
- Requires VS Code `^1.101.0` (previously `^1.90.0`).

## 1.8.6 (2026-09-01)

- Updated VS Code behavior: normalize managed binary release tags

## 1.8.5 (2026-08-12)

- Updated VS Code behavior: chore(vscode): add extension icon (#1477).
- Updated VS Code behavior: short-circuit untrusted local binary checks

## 1.8.4 (2026-07-31)

- Added vulnerability findings to dependency details and newly reachable vulnerabilities to baseline comparisons, including affected and unevaluable version status.
- Hid findings covered by active accepted-risk, not-affected, or resolved exception decisions while keeping expired and unresolved findings visible.
- Updated the bundled `tar` dependency to 7.5.22.

## 1.8.3 (2026-07-22)

- Updated the bundled `tar` dependency to 7.5.21.

## 1.8.2 (2026-07-20)

- Rejected workspace-local symlink binaries in untrusted workspaces, even when their targets resolve outside the workspace root.

## 1.8.1 (2026-07-14)

- Graduated Python unittest and uv runner profiles plus VS Code preview-capability routing to stable, default-on features with explicit rollback support.
- Added safe per-workspace preview capability controls, CycloneDX JSON export, and Python runtime-aware refresh.
- Added selected-binary capability preflight before Python runtime and CycloneDX file-selection UI.
- Fixed refresh invalidation and request ordering so stale cached or in-flight analysis cannot replace explicit runtime or configuration-driven work.
- Fixed binary freshness and multi-root Workspace Trust checks for configured, linked, and discovered executables.
- Fixed runtime test commands and baseline saves repeating during focused codemod discovery.
- Fixed transient runtime and baseline actions reusing or replacing static cached and in-flight analysis.
- Fixed cancelling the Save Baseline label prompt still writing an unlabelled snapshot.

## 1.8.0 (2026-07-11)

- Added explicit VS Code actions to preview and apply safe dependency codemods with confirmation and rollback reporting.
- Added local advisory and reachability-priority settings for the v1.8 vulnerability workflow.
- Enabled stable Python unused-import suggestions for analysis and codemod actions while preserving feature-level rollback controls.
- Kept first-party Python runtime capture CLI-only until the extension gains a Python runtime-aware refresh workflow.
- Updated the managed Lopper release target and extension dependencies for the 1.8.0 release.

## 1.7.0 (2026-06-25)

- Hardened dependency explorer, codemod refresh, and managed-binary state handling.
- Updated VS Code API types while preserving the existing workspace and baseline workflows.

## 1.6.1 (2026-06-15)

- Hardened workspace path validation and managed archive extraction.

## 1.6.0 (2026-06-12)

- Added multi-root analysis, dependency explorer details, baseline commands, and report export workflows.
- Parallelized codemod refresh analysis and removed synchronous filesystem reads from save handling.
- Hardened managed Lopper downloads and execution boundaries.

## [1.5.4](https://github.com/ben-ranford/lopper/compare/v1.5.3...v1.5.4) (2026-06-01)


### Bug Fixes

* **deps:** update module github.com/pelletier/go-toml/v2 to v2.3.1 ([#928](https://github.com/ben-ranford/lopper/issues/928)) ([b01524c](https://github.com/ben-ranford/lopper/commit/b01524c19d6b6011ca49ef1be07bd310a2e6a13d))


### Performance Improvements

* **analysis:** memoize cache input digests ([83f602b](https://github.com/ben-ranford/lopper/commit/83f602bbb5d301c067c7f4dd1c4439dd767b224e))
* **app:** cache lockfile manifest reads ([630008a](https://github.com/ben-ranford/lopper/commit/630008af79f4d560437a49d60304d986edb70d86))
* **dotnet:** combine scan input discovery ([aa07543](https://github.com/ben-ranford/lopper/commit/aa07543b973ab89c4768d3be6d1b3863ebc2887b))
* **go:** reuse nested module discovery ([c326baa](https://github.com/ben-ranford/lopper/commit/c326baa8908973dfb93268ff96decade90f98f34))
* **rust:** collapse overlapping scan roots ([f1e613a](https://github.com/ben-ranford/lopper/commit/f1e613acca44c7f6772a8e745edfae34144df6e1))


### Code Refactoring

* **analysis:** split final report merge by report family ([56944db](https://github.com/ben-ranford/lopper/commit/56944db3b6951529e991195c3c2a95ec962cbf85))
* **app:** split dashboard request planning, execution, and materialization ([7a7211f](https://github.com/ben-ranford/lopper/commit/7a7211fd6fc93068fb976106b1585db1332e020b))
* **app:** split dashboard scenario tests ([626b27d](https://github.com/ben-ranford/lopper/commit/626b27d623b100c22196ea8ee0648dddcd438eb9))
* **prcheck:** reduce main flow complexity ([17a808b](https://github.com/ben-ranford/lopper/commit/17a808bcb8cc795c76d337ccff90343d17c696aa))
* **runtime:** reduce capture command complexity ([af8bddd](https://github.com/ben-ranford/lopper/commit/af8bddda4da7053bcc5b3dc226d9a9c5acd3a58d))
* **scoring:** consolidate removal weight validation ([73bcf8f](https://github.com/ben-ranford/lopper/commit/73bcf8fba6903c9ddbbc60b50cb656fc15c46347))
* **vscode:** clear managed binary sonar findings ([b27a575](https://github.com/ben-ranford/lopper/commit/b27a5753d78440a2d2d7fa57b8f7150e99fe9348))

## [1.5.3](https://github.com/ben-ranford/lopper/compare/v1.5.2...v1.5.3) (2026-05-25)


### Bug Fixes

* **ci:** update go toolchain to 1.26.3 ([#934](https://github.com/ben-ranford/lopper/issues/934)) ([c10e486](https://github.com/ben-ranford/lopper/commit/c10e48682ecf709d66c6b754e9cbbaf261fbe889))
* **ci:** update go toolchain to 1.26.3 to resolve security vulnerabilities ([c10e486](https://github.com/ben-ranford/lopper/commit/c10e48682ecf709d66c6b754e9cbbaf261fbe889))
* **golang:** use modfile for go.mod parsing ([#942](https://github.com/ben-ranford/lopper/issues/942)) ([c664aa3](https://github.com/ben-ranford/lopper/commit/c664aa36c9c833aa08bd1204691c98318e925bb9))
* **js:** track destructured namespace imports ([#941](https://github.com/ben-ranford/lopper/issues/941)) ([2a142af](https://github.com/ben-ranford/lopper/commit/2a142af0b5a6c1239467bee5c4a8aa70491b5b2a))
* **jvm:** ignore manifest-named directories ([66615b8](https://github.com/ben-ranford/lopper/commit/66615b898555051a76387097cbbf392b6645d51c))
* **jvm:** ignore manifest-named directories during detection ([#940](https://github.com/ben-ranford/lopper/issues/940)) ([66615b8](https://github.com/ben-ranford/lopper/commit/66615b898555051a76387097cbbf392b6645d51c))
* **php:** handle grouped function and const imports ([#938](https://github.com/ben-ranford/lopper/issues/938)) ([685fa96](https://github.com/ben-ranford/lopper/commit/685fa96c8d94b28e15cba9cdc4d34e400ed9676d))
* **python:** canonicalize known import aliases ([#944](https://github.com/ben-ranford/lopper/issues/944)) ([8fc110c](https://github.com/ben-ranford/lopper/commit/8fc110cccafc5cad00b5b8864d1661d656eaec7f))
* **python:** ignore src-layout local modules ([#943](https://github.com/ben-ranford/lopper/issues/943)) ([6860ff0](https://github.com/ben-ranford/lopper/commit/6860ff06d0717598874f3e0f2a560d93a11f18e7))
* **report:** skip SARIF increase warnings for reductions ([#937](https://github.com/ben-ranford/lopper/issues/937)) ([f4d7178](https://github.com/ben-ranford/lopper/commit/f4d7178024c487853008ec9fc313004bf0a578f9))
* **shared:** ignore manifest-named directories in root signals ([#939](https://github.com/ben-ranford/lopper/issues/939)) ([20ebd7c](https://github.com/ben-ranford/lopper/commit/20ebd7c4e4d82bd8b9346194ce53b67678ff8ce7))

## [1.5.2](https://github.com/ben-ranford/lopper/compare/v1.5.1...v1.5.2) (2026-04-25)


### Bug Fixes

* **analysis:** fallback changed-packages when HEAD~1 is unavailable ([#914](https://github.com/ben-ranford/lopper/issues/914)) ([aae66d1](https://github.com/ben-ranford/lopper/commit/aae66d1d582b3738a1220c348b3dd60c3f94f411))
* **app:** bootstrap first run baseline store on save-baseline ([#913](https://github.com/ben-ranford/lopper/issues/913)) ([6c69402](https://github.com/ben-ranford/lopper/commit/6c694026559dabde83c227bc82816d4b01ac58d3))
* **cli:** prevent positional capture and preserve mapped run exit codes ([#809](https://github.com/ben-ranford/lopper/issues/809)) ([11ab3ff](https://github.com/ben-ranford/lopper/commit/11ab3ffb35ddd2d51ed954b2ec42fb7c16334195))
* escape tab and CR-prefixed CSV values ([#911](https://github.com/ben-ranford/lopper/issues/911)) ([8a4fe6f](https://github.com/ben-ranford/lopper/commit/8a4fe6f5074c104eb4d56c3b8ae4803566b4302d))
* **flags:** suppress repeated release PR graduation candidates ([#812](https://github.com/ben-ranford/lopper/issues/812)) ([7a9c032](https://github.com/ben-ranford/lopper/commit/7a9c032eddcd24f29be2c7f2e62f1589d6427787))
* gate unsafe runtime test command shapes ([#915](https://github.com/ben-ranford/lopper/issues/915)) ([2e0c76a](https://github.com/ben-ranford/lopper/commit/2e0c76a509e67091991f0b54a030c38936aca0d3))
* **gitexec:** strip loader injection env vars ([#910](https://github.com/ben-ranford/lopper/issues/910)) ([b06b338](https://github.com/ben-ranford/lopper/commit/b06b338424e13a8545392b0fe8a836910b884a60))
* **notify:** handle backticks in Slack repository and trigger text ([#806](https://github.com/ben-ranford/lopper/issues/806)) ([4d66e59](https://github.com/ben-ranford/lopper/commit/4d66e59421edf7769eda16a2b13fa09b80177ff5))
* **php:** parse inline use statements after open tag ([#807](https://github.com/ben-ranford/lopper/issues/807)) ([ff377c8](https://github.com/ben-ranford/lopper/commit/ff377c86ed8bded81d9933943d8a0f5ce684e91a))
* **release:** add checksum and action hardening for VS Code release ([8ed3909](https://github.com/ben-ranford/lopper/commit/8ed3909f1548087087d094c266fb85f9084f62bd))
* **release:** enforce conventional squash merge policy ([#811](https://github.com/ben-ranford/lopper/issues/811)) ([4a78290](https://github.com/ben-ranford/lopper/commit/4a78290ea15956a50189a9940beccce342008f46))
* **release:** harden managed-binary integrity and pin release workflow actions ([#916](https://github.com/ben-ranford/lopper/issues/916)) ([8ed3909](https://github.com/ben-ranford/lopper/commit/8ed3909f1548087087d094c266fb85f9084f62bd))
* **report:** recompute waste when used percent is non-positive ([#805](https://github.com/ben-ranford/lopper/issues/805)) ([aee46bb](https://github.com/ben-ranford/lopper/commit/aee46bb5817530e57223481a271af8e20ac94877))
* sanitize tab and CR prefixes in CSV sanitizer ([8a4fe6f](https://github.com/ben-ranford/lopper/commit/8a4fe6f5074c104eb4d56c3b8ae4803566b4302d))
* **thresholds:** bound local policy pack reads in explicit mode ([#912](https://github.com/ben-ranford/lopper/issues/912)) ([5a6a6e1](https://github.com/ben-ranford/lopper/commit/5a6a6e109712388ea757af499e5719e32bdb36ea))
* **ui:** preserve detail names and clamp prev pagination ([#803](https://github.com/ben-ranford/lopper/issues/803)) ([149dffc](https://github.com/ben-ranford/lopper/commit/149dffc435d471096406d26b8c3ec8d70c4f1c0e))
* **vscode-lopper:** reject workspace-escaping CLI diagnostics paths ([#917](https://github.com/ben-ranford/lopper/issues/917)) ([0346635](https://github.com/ben-ranford/lopper/commit/0346635f335ca18c6cba134a3cb66b7d7a29ebf6))
* **workspace:** return descriptive missing-ref lookup errors ([#808](https://github.com/ben-ranford/lopper/issues/808)) ([2cf35c5](https://github.com/ben-ranford/lopper/commit/2cf35c588202e2f9715e3ddf1e6f71229018d2f1))

## [1.5.1](https://github.com/ben-ranford/lopper/compare/v1.5.0...v1.5.1) (2026-04-25)


### Bug Fixes

* align Go build tag handling with go list ([#793](https://github.com/ben-ranford/lopper/issues/793)) ([ba1ebf9](https://github.com/ben-ranford/lopper/commit/ba1ebf999bb658ab8ba6b2fbb3227f7fba5b466c))
* attribute Dart local path dependency imports ([#792](https://github.com/ben-ranford/lopper/issues/792)) ([a149aef](https://github.com/ben-ranford/lopper/commit/a149aef3872e14253350399a560bd1f1f8128180))
* avoid .NET central package lockfile false positives ([#795](https://github.com/ben-ranford/lopper/issues/795)) ([35c6f86](https://github.com/ben-ranford/lopper/commit/35c6f8693b18c13ab134d166e2289ca5a19b942a))
* classify baseline regressions only for changed dependencies ([#796](https://github.com/ben-ranford/lopper/issues/796)) ([779a167](https://github.com/ben-ranford/lopper/commit/779a1678525da5c09255438ed7638615511f7f71))
* fix Swift parser comment and Carthage edge cases ([#794](https://github.com/ben-ranford/lopper/issues/794)) ([3942c77](https://github.com/ben-ranford/lopper/commit/3942c77d861cba5f198dec27088397b55bcaf14f))
* parse PowerShell Requires module options correctly ([#791](https://github.com/ben-ranford/lopper/issues/791)) ([a01b8d8](https://github.com/ben-ranford/lopper/commit/a01b8d88e5dbd3ac1f9834b2209add03af7a4411))
* **release:** include historical bug commits ([#801](https://github.com/ben-ranford/lopper/issues/801)) ([977495d](https://github.com/ben-ranford/lopper/commit/977495d6dc44eecbd2699fd3e5dc85ec254f493f))
* surface VS Code local binary validation errors ([#799](https://github.com/ben-ranford/lopper/issues/799)) ([c9db02c](https://github.com/ben-ranford/lopper/commit/c9db02c14a842998d16a65c818bfffc6c3fe4169))

## [1.5.0](https://github.com/ben-ranford/lopper/compare/v1.4.2...v1.5.0) (2026-04-24)


### Features

* **dart:** improve dependency source attribution behind preview flag ([#741](https://github.com/ben-ranford/lopper/issues/741)) ([e7dc83c](https://github.com/ben-ranford/lopper/commit/e7dc83ce93c58ccf606125fd6935ae53cb6d4388))
* **issue-453:** add powershell adapter behind preview flag ([#743](https://github.com/ben-ranford/lopper/issues/743)) ([236fb69](https://github.com/ben-ranford/lopper/commit/236fb69934fc6d8ec318abbbf4a1ddff73c25c62))
* **policy:** expand lockfile drift checks behind preview flag ([#740](https://github.com/ben-ranford/lopper/issues/740)) ([4746b02](https://github.com/ben-ranford/lopper/commit/4746b0227202400d538997b89783adc90c77fe87))
* refactor Go adapter and add vendored provenance preview ([#452](https://github.com/ben-ranford/lopper/issues/452) [#627](https://github.com/ben-ranford/lopper/issues/627)) ([#744](https://github.com/ben-ranford/lopper/issues/744)) ([94e36c9](https://github.com/ben-ranford/lopper/commit/94e36c914a514bd8b67467454c58d76d0ee069f3))
* **swift:** add carthage support behind preview flag ([#742](https://github.com/ben-ranford/lopper/issues/742)) ([2fa5ccb](https://github.com/ben-ranford/lopper/commit/2fa5ccb4401effab1433036eeffdf4303a58826c))


### Bug Fixes

* **ci:** harden PR base ref handling in CI shell steps ([#755](https://github.com/ben-ranford/lopper/issues/755)) ([283ad92](https://github.com/ben-ranford/lopper/commit/283ad92d6d5d75410dae96df402f1ab92e50dcdf))
* **ci:** source gosec pin from makefile ([#756](https://github.com/ben-ranford/lopper/issues/756)) ([5c99f86](https://github.com/ben-ranford/lopper/commit/5c99f866aa810decb29662836df0b906fa4b28d5))
* data-drive preview adapter gating ([#777](https://github.com/ben-ranford/lopper/issues/777)) ([306e9fc](https://github.com/ben-ranford/lopper/commit/306e9fc5b9165b02efe7299adfa34a6f27d0102a))
* dedupe policy pack error format ([#767](https://github.com/ben-ranford/lopper/issues/767)) ([08f4245](https://github.com/ben-ranford/lopper/commit/08f424536b1e4c8dae374769a556df06ac0e218b))
* **elixir:** attribute root-mismatched module imports ([#750](https://github.com/ben-ranford/lopper/issues/750)) ([b1fd562](https://github.com/ben-ranford/lopper/commit/b1fd5627c46d3d0958a1432ab7ccff761c94446a))
* enforce zero-threshold tolerance for uncertainty and baseline deltas ([#752](https://github.com/ben-ranford/lopper/issues/752)) ([2e9e6c5](https://github.com/ben-ranford/lopper/commit/2e9e6c5e56c66932cb091c32ec7035cf64558d4b))
* group cpp include resolution params ([#765](https://github.com/ben-ranford/lopper/issues/765)) ([2ae5255](https://github.com/ben-ranford/lopper/commit/2ae52558d288863ecbf79644ecf6859c7132b176))
* **lockfile-drift:** warn on missing preview lockfiles ([#776](https://github.com/ben-ranford/lopper/issues/776)) ([93acef3](https://github.com/ben-ranford/lopper/commit/93acef3ea674dd55b55cab55035e8d75ca2f5ca1))
* make inline suppression awk matching portable ([#746](https://github.com/ben-ranford/lopper/issues/746)) ([b872afb](https://github.com/ben-ranford/lopper/commit/b872afbb71f5fad44c1d578515205098b81ce4f4))
* **parser:** reduce sonar complexity ([#770](https://github.com/ben-ranford/lopper/issues/770)) ([63ca5c7](https://github.com/ben-ranford/lopper/commit/63ca5c7e3625f4961e40fa25f04da1533d3790c1))
* **powershell:** clear sonar issues ([#772](https://github.com/ben-ranford/lopper/issues/772)) ([afe22a5](https://github.com/ben-ranford/lopper/commit/afe22a57112fca2797e447da346eaf589e5d3562))
* reduce pack resolver complexity ([#766](https://github.com/ben-ranford/lopper/issues/766)) ([7c898c5](https://github.com/ben-ranford/lopper/commit/7c898c5b22e4f92031fa9a1b90d09bf5e365d4c2))
* **release:** restore darwin amd64 release binaries ([#754](https://github.com/ben-ranford/lopper/issues/754)) ([ab49986](https://github.com/ben-ranford/lopper/commit/ab49986f579907798804da79019710cc1f698f85))
* **workspace:** cover unstaged porcelain filename parsing ([#749](https://github.com/ben-ranford/lopper/issues/749)) ([e201c57](https://github.com/ben-ranford/lopper/commit/e201c5718ea9926d1b72e3e467c0b64e32e94e58))


### Code Refactoring

* **elixir:** isolate sanitizer state machine from parser ([#737](https://github.com/ben-ranford/lopper/issues/737)) ([777c8d9](https://github.com/ben-ranford/lopper/commit/777c8d9ecb6670fc6e6d513bd5bde53b72bfa3b2))
* **jvm:** split adapter seams for detection and scanning ([#739](https://github.com/ben-ranford/lopper/issues/739)) ([f66e095](https://github.com/ben-ranford/lopper/commit/f66e09589c3af992b429f19da33f55d46bd7a25b))
* reduce lockfile drift manifest complexity ([#771](https://github.com/ben-ranford/lopper/issues/771)) ([b672a22](https://github.com/ben-ranford/lopper/commit/b672a222b9e7a0490313ac0a9109972a4b1d3f19))
* **ruby:** split bundler parsing and provenance seams ([#738](https://github.com/ben-ranford/lopper/issues/738)) ([67a9554](https://github.com/ben-ranford/lopper/commit/67a95546951ab648f8f06342ff43e2d8c1b3240e))

## [1.4.2](https://github.com/ben-ranford/lopper/compare/v1.4.1...v1.4.2) (2026-04-22)


### Features

* **featureflags:** add helper and activation paths ([#731](https://github.com/ben-ranford/lopper/issues/731)) ([ab030cf](https://github.com/ben-ranford/lopper/commit/ab030cf9893020d8aee322ecf50332ac7959cff4))
* **featureflags:** wire release channels and locks ([#733](https://github.com/ben-ranford/lopper/issues/733)) ([79f482e](https://github.com/ben-ranford/lopper/commit/79f482e44bc6e557826f407eac40726e1b30cbac))
* **flags:** add assisted graduation workflow ([#735](https://github.com/ben-ranford/lopper/issues/735)) ([9190e9f](https://github.com/ben-ranford/lopper/commit/9190e9fc1b8b4b034be672cc8ed80491fb6e28b3))


### Bug Fixes

* allow manual release publish retries ([#722](https://github.com/ben-ranford/lopper/issues/722)) ([c14d0d9](https://github.com/ben-ranford/lopper/commit/c14d0d9f8069efca82a087a47f7fd6f6b4b3d581))
* make release publish gh commands repo-explicit ([#719](https://github.com/ben-ranford/lopper/issues/719)) ([e9320fd](https://github.com/ben-ranford/lopper/commit/e9320fd67687f88971ac381de2a37d6afdf4bfda))
* publish draft releases by listed id ([#724](https://github.com/ben-ranford/lopper/issues/724)) ([8ada4ce](https://github.com/ben-ranford/lopper/commit/8ada4ce2b2790a0da73cab4d517813eb315f7716))


### Documentation

* **featureflags:** document stability process ([#734](https://github.com/ben-ranford/lopper/issues/734)) ([3f56e73](https://github.com/ben-ranford/lopper/commit/3f56e735d2553b06a77bed3442ecbb125bbf33ad))

## [1.4.1](https://github.com/ben-ranford/lopper/compare/v1.4.0...v1.4.1) (2026-04-22)


### Bug Fixes

* keep skipped-name repo roots walkable ([#711](https://github.com/ben-ranford/lopper/issues/711)) ([840140a](https://github.com/ben-ranford/lopper/commit/840140a26f24d6d8d3b5b72afa3e572d44bef18d))

## 1.4.0

- Added `package`, `repo`, and `changed-packages` scope controls in VS Code, plus force-fresh refresh commands and a tighter refresh session lifecycle.
- Expanded dependency discovery with pnpm and Yarn workspace catalog support for JS/TS analysis.
- Added managed Maven dependency resolution and indexed Gradle version catalog lookup for JVM projects.
- Made runtime-assisted analysis cache-aware and hardened the PHP, Python, Ruby, and Elixir adapter pipelines for the shared `v1.4.0` release.

## 1.2.0

- Expanded package ecosystem coverage across existing adapters with Ruby gemspec support, Swift CocoaPods support, Python modern packaging support, Gradle version catalog support, and C/C++ vcpkg plus Conan support.
- Landed the supporting correctness and refactor batch that hardened release readiness across lockfile drift, reporting, runtime cancellation, registry safety, and the release workflow smoke path.

## 1.0.2

- Republished the Marketplace package at a new patch version to supersede the earlier `1.0.1` and `1.0.0` extension builds.
- Aligned the stable CLI release stream so GitHub release executables can publish at `v1.0.2` as well.

## 1.0.1

- Added adapter-aware `lopper.language` selection with `auto` as the default and `all` as the merged multi-adapter mode.
- Expanded editor diagnostics and hover support across the full set of supported Lopper adapters while keeping JS/TS codemod quick fixes.

## 1.0.0

- Initial Marketplace release with JS/TS diagnostics, hover context, codemod-backed quick fixes, and managed `lopper` binary downloads.
