#!/bin/sh
# Remove only an unreferenced managed snapshot. Any failed inspection retains it.
set -eu
requested_managed_dir=${LOPPER_CLEANUP_MANAGED_DIR-}
requested_common_dir=${LOPPER_CLEANUP_COMMON_DIR-}
requested_git_dir=${LOPPER_CLEANUP_GIT_DIR-}
while [ "$#" -gt 0 ]; do
	case "$1" in
		--managed-dir) [ "$#" -ge 2 ] || exit 2; requested_managed_dir=$2; shift 2 ;;
		--common-dir) [ "$#" -ge 2 ] || exit 2; requested_common_dir=$2; shift 2 ;;
		--git-dir) [ "$#" -ge 2 ] || exit 2; requested_git_dir=$2; shift 2 ;;
		*) break ;;
	esac
done
windows_shell() {
	case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) return 0 ;; *) return 1 ;; esac
}

absolute_path() {
	case "$1" in
		/*) return 0 ;;
		[A-Za-z]:/*) windows_shell ;;
		*) return 1 ;;
	esac
}

managed_hooks_path() {
	case "$1" in
		/*/lopper-hooks) return 0 ;;
		[A-Za-z]:/*/lopper-hooks) windows_shell ;;
		*) return 1 ;;
	esac
}

case "$requested_managed_dir" in '') ;; *) managed_hooks_path "$requested_managed_dir" || exit 0; LOPPER_CLEANUP_MANAGED_DIR=$requested_managed_dir; export LOPPER_CLEANUP_MANAGED_DIR ;; esac
case "$requested_common_dir" in '') ;; *) absolute_path "$requested_common_dir" || exit 0; LOPPER_CLEANUP_COMMON_DIR=$requested_common_dir; export LOPPER_CLEANUP_COMMON_DIR ;; esac
case "$requested_git_dir" in '') ;; *) absolute_path "$requested_git_dir" || exit 0; LOPPER_CLEANUP_GIT_DIR=$requested_git_dir; export LOPPER_CLEANUP_GIT_DIR ;; esac
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE GIT_PREFIX
unset GIT_CONFIG GIT_CONFIG_PARAMETERS GIT_CONFIG_COUNT
# Inspect durable configuration, not temporary replacements selected by callers.
unset GIT_CONFIG_GLOBAL GIT_CONFIG_SYSTEM GIT_CONFIG_NOSYSTEM
script=$0
case "$script" in /*) ;; *) script=$PWD/$script ;; esac
. "${script%/*}/hook-config-preflight.sh"
inventory=
alternate_inventory=
references=
claim_dir=
restore_claimed_hook() {
	[ -n "$claim_dir" ] || return 0
	claimed_hook=$claim_dir/pre-commit
	if [ -e "$claimed_hook" ] || [ -L "$claimed_hook" ]; then
		# A hard link can restore a regular file without overwriting a new
		# entry. Keep other file types and collisions for manual recovery.
		if [ -f "$claimed_hook" ] && [ ! -L "$claimed_hook" ] &&
			[ -d "$managed_dir" ] && [ ! -L "$managed_dir" ] &&
			ln "$claimed_hook" "$managed_dir" 2>/dev/null &&
			[ "$claimed_hook" -ef "$managed_hook" ]; then
			rm -f "$claimed_hook" || :
		fi
		if [ -e "$claimed_hook" ] || [ -L "$claimed_hook" ]; then
			printf 'Retaining hook entry for recovery: %s\n' "$claimed_hook" >&2
			return 0
		fi
	fi
	rmdir "$claim_dir" 2>/dev/null || :
}
cleanup_preflight_temps() {
	trap - EXIT
	cleanup_preflight_git
	restore_claimed_hook
	rm -f "$inventory" "$alternate_inventory" "$references"
}
trap cleanup_preflight_temps EXIT
trap 'preflight_signal_status=129; preflight_handle_signal' HUP
trap 'preflight_signal_status=130; preflight_handle_signal' INT
trap 'preflight_signal_status=143; preflight_handle_signal' TERM

check_reference() {
 candidate=$2
 # Drive-letter/UNC paths can only be classified on a Windows Git host.
 case "$candidate" in
  [A-Za-z]:/*|[A-Za-z]:\\*|\\\\*|//*)
   case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) ;; *) return 255 ;; esac
   candidate=$(printf '%s' "$candidate" | tr '\134' '/' && printf x) || return 255
   candidate=${candidate%x}
   ;;
  # Drive-relative paths depend on per-drive working directories. Retain the
  # snapshot when that context cannot be resolved unambiguously.
  [A-Za-z]:*) return 255 ;;
  /*) ;;
  *) candidate=$PWD/$candidate ;;
 esac
 resolved=$(cd "$candidate" && pwd -P && printf x) || return 255
 resolved=${resolved%x}; resolved=${resolved%?}
 managed=$(cd "$1" && pwd -P && printf x) || return 255
 managed=${managed%x}; managed=${managed%?}
 reference_identity=$(file_identity "$resolved") || return 255
 managed_identity=$(file_identity "$managed") || return 255
 [ "$reference_identity" != "$managed_identity" ] || return 255
 # A custom hook directory may still execute the snapshot through a file link.
 if [ -e "$resolved/pre-commit" ] || [ -L "$resolved/pre-commit" ]; then
  reference_identity=$(file_identity "$resolved/pre-commit") || return 255
  managed_identity=$(file_identity "$managed/pre-commit") || return 255
  [ "$reference_identity" != "$managed_identity" ] || return 255
 fi
}

check_scoped_reference() {
	[ "$#" -eq 3 ] || return 255
	scoped_managed_dir=$1
	reference_scope=$2
	scoped_candidate=$3
	case "$reference_scope" in
		system|global)
			# These values also apply outside this repository's worktree inventory.
			# A relative path may reach this snapshot from another repository root.
			absolute_path "$scoped_candidate" || return 255
			;;
		local|worktree) ;;
		*) return 255 ;;
	esac
	check_reference "$scoped_managed_dir" "$scoped_candidate"
}

hook_working_directory() {
 bare=$(run_preflight_git git rev-parse --is-bare-repository) || return 255
 case "$bare" in
  true) run_preflight_git git rev-parse --absolute-git-dir ;;
  false) run_preflight_git git rev-parse --show-toplevel ;;
  *) return 255 ;;
 esac
}

check_worktree() {
 managed_dir=$1
 reference_file=$2
 worktree_record=$3
 case "$worktree_record" in
 "worktree "*)
  printf x
 root=${worktree_record#worktree }
  cd "$root" || return 255
  # A stale inventory entry may now name an unrelated repository. Verify its
  # backpointer before trusting configuration read from that directory.
  owner=$(run_preflight_git git rev-parse --path-format=absolute --git-common-dir && printf x) || return 255
  owner=${owner%x}; owner=${owner%?}
  owner_identity=$(file_identity "$owner") || return 255
	source_identity=$(file_identity "$LOPPER_CLEANUP_SOURCE_COMMON_DIR") || return 255
	target_identity=$(file_identity "${managed_dir%/lopper-hooks}") || return 255
	[ "$owner_identity" = "$source_identity" ] || [ "$owner_identity" = "$target_identity" ] || return 255
	inspect_worktree_hooks "$managed_dir" "$reference_file" || return 255
	;;
 *) return 0 ;;
 esac
}

inspect_conditional_references() {
	conditional_reference_file=$1
	status=0
	# A system/global condition may match an unrelated repository, whose hook
	# path we cannot audit from this inventory. Local/worktree conditions remain
	# safe to evaluate through Git in each owning worktree's context.
	run_preflight_git git -c core.fsmonitor=false config --null --show-scope --name-only --get-regexp '^includeif\..*\.path$' >"$conditional_reference_file" || status=$?
	case "$status" in
		0) ;;
		1) return 0 ;;
		*) return 255 ;;
	esac
	xargs -0 -n 2 sh "$script" conditional-scope <"$conditional_reference_file" || return 255
}

inspect_worktree_hooks() {
	managed_dir=$1
	reference_file=$2
	inspect_conditional_references "$reference_file" || return 255
	status=0
	# A higher-precedence value can hide a durable reference that remains in use
	# elsewhere. Keep Git's conditional-include context and inspect every value.
	run_preflight_git git -c core.fsmonitor=false config --path --null --show-scope --get-all core.hooksPath >"$reference_file" || status=$?
	case "$status" in
		0) ;;
		1)
			# An unset override still executes hooks from Git's default directory.
			# Resolve it in this worktree's context before checking file identity.
			default_hooks=$(run_preflight_git git rev-parse --path-format=absolute --git-path hooks && printf x) || return 255
			default_hooks=${default_hooks%x}; default_hooks=${default_hooks%?}
			check_reference "$managed_dir" "$default_hooks"
			return $?
			;;
		*) return 255 ;;
	esac
	# Relative hook paths use Git's effective worktree root, which core.worktree
	# can redirect away from the directory recorded in the worktree inventory.
	hook_root=$(hook_working_directory && printf x) || return 255
	hook_root=${hook_root%x}; hook_root=${hook_root%?}
	cd "$hook_root" || return 255
	xargs -0 -n 2 sh "$script" scoped-reference "$managed_dir" <"$reference_file" || return 255
}

if [ "${1-}" = conditional-scope ]; then
	[ "$#" -eq 3 ] || exit 255
	case "$2" in local|worktree) exit 0 ;; *) exit 255 ;; esac
fi
if [ "${1-}" = scoped-reference ]; then
	shift
	check_scoped_reference "$@"
	exit
fi
if [ "${1-}" = reference ]; then
	shift
	check_reference "$@"
	exit
fi
if [ "${1-}" = worktree ]; then
	shift
	check_worktree "$@"
	exit
fi
if [ -n "${1-}" ]; then exit 0; fi

# HOME and XDG_CONFIG_HOME can hide persistent global hook references just as
# Git's file selectors can. Bash (also required by the installed hook) resolves
# an unset HOME through the account database, unlike some POSIX shells.
account_home=$(run_preflight_git bash -c 'unset HOME; printf "%sx" ~') || exit 0
account_home=${account_home%x}
absolute_path "$account_home" || exit 0
if [ "${HOME-}" != "$account_home" ]; then
	echo "Retaining managed hook snapshot: HOME differs from the account home" >&2
	exit 0
fi
case "${XDG_CONFIG_HOME-}" in
	''|"$account_home/.config") ;;
	*) echo "Retaining managed hook snapshot: XDG_CONFIG_HOME selects a custom root" >&2; exit 0 ;;
esac

if [ -n "$requested_managed_dir" ]; then
	managed_hooks_path "$requested_managed_dir" || exit 0
	managed_dir=$requested_managed_dir
else
	common_dir=$(run_preflight_git git rev-parse --path-format=absolute --git-common-dir && printf x) || exit 0
	common_dir=${common_dir%x}
	common_dir=${common_dir%?}
	managed_dir=$common_dir/lopper-hooks
fi
[ -d "$managed_dir" ] && [ ! -L "$managed_dir" ] || exit 0
managed_hook=$managed_dir/pre-commit
[ -f "$managed_hook" ] && [ ! -L "$managed_hook" ] || exit 0
hook_identity=$(file_identity "$managed_hook") || exit 0
source_common_dir=$(run_preflight_git git rev-parse --path-format=absolute --git-common-dir && printf x) || exit 0
source_common_dir=${source_common_dir%x}; source_common_dir=${source_common_dir%?}
LOPPER_CLEANUP_SOURCE_COMMON_DIR=$source_common_dir
export LOPPER_CLEANUP_SOURCE_COMMON_DIR
inventory=$(preflight_mktemp) || exit 0
alternate_inventory=$(preflight_mktemp) || exit 0
references=$(preflight_mktemp) || exit 0
# Porcelain -z preserves spaces and newlines in worktree paths. Git evaluates
# conditional includes with the owning worktree's gitdir and branch context.
run_preflight_git git worktree list --porcelain -z >"$inventory" || exit 0
[ -s "$inventory" ] || exit 0
inspected=$(xargs -0 -n 1 sh "$script" worktree "$managed_dir" "$references" <"$inventory") || exit 0
[ -n "$inspected" ] || exit 0
if [ -n "$requested_common_dir" ] && [ -n "$requested_git_dir" ] && [ "$(file_identity "$requested_common_dir")" != "$(file_identity "$source_common_dir")" ]; then
	GIT_DIR=$requested_git_dir GIT_COMMON_DIR=$requested_common_dir run_preflight_git git worktree list --porcelain -z >"$alternate_inventory" || exit 0
	[ -s "$alternate_inventory" ] || exit 0
	LOPPER_CLEANUP_ALT_INVENTORY=1
	export LOPPER_CLEANUP_ALT_INVENTORY
	alternate_inspected=$(xargs -0 -n 1 sh "$script" worktree "$managed_dir" "$references" <"$alternate_inventory") || exit 0
	unset LOPPER_CLEANUP_ALT_INVENTORY
	[ -n "$alternate_inspected" ] || exit 0
fi
# Never recursively delete the directory or remove unexpected user-owned files.
if [ -L "$managed_dir" ] || [ -L "$managed_hook" ] || [ ! -f "$managed_hook" ] ||
	[ "$(file_identity "$managed_hook")" != "$hook_identity" ]; then
	echo "Retaining managed hook snapshot: path changed during inspection" >&2
	exit 0
fi
# Move one public entry into a private directory on the same filesystem.
# Verify the moved entry before unlinking it. A rename at the public path
# during inspection or cleanup cannot change the target of the unlink.
claim_dir=$(preflight_mktemp -d "$managed_dir/pre-commit.cleanup.XXXXXX") || exit 0
claimed_hook=$claim_dir/pre-commit
mv -f "$managed_hook" "$claim_dir" || exit 0
if [ -L "$claimed_hook" ] || [ ! -f "$claimed_hook" ] ||
	[ "$(file_identity "$claimed_hook")" != "$hook_identity" ]; then
	echo "Retaining managed hook snapshot: path changed during inspection" >&2
	exit 0
fi
rm -f "$claimed_hook"
