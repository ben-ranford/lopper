# Contributor check implementation

This reference describes the implementation and acceptance boundaries behind the [contributor setup](../CONTRIBUTING.md#development-setup).

## Local and hosted execution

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

## Managed pre-commit hook

`make hooks-install` installs or refreshes the managed hook in the repository's shared Git metadata, including upgrading an older installation. Every commit checks staged whitespace and Go formatting, then runs the applicable verification lane in a temporary worktree containing the exact staged snapshot (full `make ci` on unclassified changes); any applicable failure blocks the commit. See [which checks run](../CONTRIBUTING.md#which-checks-run) for the change matrix and Act behavior. Install the [CI prerequisites](../CONTRIBUTING.md#development-setup) before using the hook. This executes the staged Makefile and scripts, so install and commit only in a checkout you trust. Unstaged edits are excluded, HEAD-based gates see the staged snapshot as a new commit, and the temporary worktree is removed afterward. Your branch and index are not changed. The installed hook snapshot stays fixed between explicit installations. Installation is the trust decision for that snapshot. At runtime, the Bash hook inventories main and linked checkouts using system Git, rejects selected Git/gofmt/make paths (including every symlink hop) inside any checkout, and carries a PATH without checkout directories into staged CI. External Homebrew and version-manager installations remain supported. Inventory errors fail closed; stale foreign worktree registrations are excluded without pruning them. Hook-owned Git commands disable pagers, filesystem monitors, and repository hooks. These guarantees cover hook-selected tools, not sandboxing the staged Makefile or scripts. `make hooks-uninstall` removes only Lopper's managed `core.hooksPath` setting. It deletes the managed snapshot after confirming no live worktree references it; if inspection is ambiguous or fails, it retains the snapshot. Cleanup also retains the snapshot when `HOME` differs from the account home, that home cannot be determined, or `XDG_CONFIG_HOME` selects a custom root, since those environments can hide durable global hook references.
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

Cleanup audits every durable `core.hooksPath` value, including values hidden by higher-precedence overrides. It conservatively retains snapshots when system or global configuration contains relative hook paths or conditional includes, since other repositories may resolve those settings to the snapshot. Local and worktree conditional includes are evaluated in each owning worktree's context.
Staged whitespace validation requires Git 2.41 or newer, using native `--attr-source` with the tree produced by `git write-tree`. Unsupported Git fails closed rather than falling back to checkout attributes. Repository `.gitattributes` files, including nested overrides, come only from that staged tree; HEAD and unstaged working-tree attributes do not override it. Git's usual precedence remains: `info/attributes` overrides repository attributes, which override global and system attributes; `core.whitespace` supplies the default when no whitespace attribute overrides it. Local configuration and non-repository attributes remain trusted policy. The hook freezes a private index from the staged tree and reuses it for whitespace, formatting, and CI, preserving alternate-index and linked-worktree inputs without changing the caller's index or working files. Do not concurrently modify the committing index or policy configuration: the hook validates one captured tree, and cannot lock external changes through Git's eventual commit operation.

When amending, use `LOPPER_HOOK_AMEND=1 git commit --amend` so ancestry-based gates see the amended commit's original parents. Git does not tell pre-commit whether `--amend` was requested; without this explicit mode the snapshot models a new child of HEAD, so ancestry-based checks may differ from post-commit CI for a history rewrite.

## Native Windows hook validation

Native Windows hook-cleanup validation uses Git for Windows Bash, native Git and the bundled `stat`/`xargs` tools. The focused command is `go test -tags=lopper_native_windows -json -count=1 -timeout=10m ./scripts -run '^TestHooksCleanupNativeWindows$'`. Its drive and UNC cases require actual Windows execution; cross-compilation and POSIX spelling fixtures do not establish this behavior. UNC fixtures require an isolated runner-local SMB share: `LOPPER_NATIVE_SMB_LOCAL` names its local directory and `LOPPER_NATIVE_SMB_UNC` its `\\localhost\<share>` path. Provision the share for only the test account and remove it after the suite; do not use a production share. Missing provisioning fails the suite. The tests alter only their own repositories and child directories, leave global Git configuration unchanged, and require ambiguous references to retain the managed snapshot. The integrated CI job provisions and audits its fixture; missing evidence fails the job. Native behavior is accepted only when the hosted Windows run reports all sixteen drive/UNC child cases without skips.

This opt-in integration build tag keeps ordinary Windows package tests independent of SMB provisioning. The dedicated native job must audit every case; omitted tags, missing fixtures and empty test selections fail acceptance. Supply absolute independently provisioned `LOPPER_NATIVE_GIT` and `LOPPER_NATIVE_BASH` paths with Git Bash’s genuine bundled utilities on the trusted child PATH. Keep the actual account HOME and durable Git configuration. Only a protected current-account NTFS directory and current-account share are supported. Commands use the existing Windows Job Object owner; fixture deletion is deferred to the independent outer owner if command cleanup cannot prove quiescence. The workflow preserves setup, owner, teardown and receipt evidence for review. A real hosted Windows pass is still required to establish native execution behavior.
