#!/bin/sh
# Shared bounded Git reader for hook configuration inspection.
preflight_runner_pid=
preflight_watchdog_pid=
preflight_state_dir=
preflight_output_file=
preflight_defer_signals=0
preflight_pending_signal=
preflight_signal_status=
preflight_wait_pid=

# Rollback can remove only the initial copy that this installer still owns.
# The cleanup helper checks for retained generations under Git's config lock.
rollback_initial_hook() {
	initial_cleanup_hook=$1
	initial_cleanup_temporary=$2
	[ -n "$initial_cleanup_temporary" ] && [ "$initial_cleanup_hook" -ef "$initial_cleanup_temporary" ] || return 0
	initial_cleanup_token=$(run_preflight_git python3 -B scripts/refresh-hook-snapshot.py cleanup-legacy) || return 1
	[ ! -L "$initial_cleanup_hook" ] && [ "$initial_cleanup_hook" -ef "$initial_cleanup_temporary" ] || return 0
	initial_hook_identity=$(file_identity "$initial_cleanup_temporary") || return 1
	run_preflight_git python3 -B scripts/refresh-hook-snapshot.py cleanup-legacy --expected "$initial_cleanup_token" --identity "$initial_hook_identity"
}

preflight_handle_signal() {
	if [ -z "$preflight_pending_signal" ]; then
		preflight_pending_signal=$preflight_signal_status
	fi
	[ "$preflight_defer_signals" -eq 0 ] || return 0
	trap '' HUP INT TERM
	# A guarded rollback read resets the pending signal.
	preflight_exit_status=$preflight_pending_signal
	cleanup_preflight_temps
	exit "$preflight_exit_status"
}

# Call from a command substitution so only the allocator ignores signals.
# The owning shell still handles cancellation after receiving the path.
preflight_mktemp() {
	trap '' HUP INT TERM
	mktemp "$@"
}

file_identity() {
 # Both stat variants follow links. Reject errors or unexpected output instead
 # of treating an uninspectable file as distinct from the managed snapshot.
 identity=$(stat -L -c '%d:%i' "$1" 2>/dev/null) ||
  identity=$(stat -L -f '%d:%i' "$1" 2>/dev/null) || return 255
 case "$identity" in
  ''|*[!0-9:]*|:*|*:|*:*:*) return 255 ;;
  *:*) printf '%s\n' "$identity" ;;
  *) return 255 ;;
 esac
}

# Hash raw bytes on GNU/Git Bash and macOS, using stdin for path safety.
hook_content_digest() {
	content_path=$1
	if command -v sha256sum >/dev/null 2>&1; then
		digest=$(sha256sum -b <"$content_path") || return 1
	else
		digest=$(shasum -a 256 -b <"$content_path") || return 1
	fi
	digest=${digest%% *}
	case "$digest" in
		''|*[!0-9a-f]*) return 1 ;;
		*) [ "${#digest}" -eq 64 ] || return 1 ;;
	esac
	printf '%s\n' "$digest"
}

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

# Claim within a subshell so its restoration trap also runs when this file
# is sourced by the config-lock holder during a managed uninstall.
claim_hook_snapshot() (
	managed_dir=$1
	managed_hook=$managed_dir/pre-commit
	hook_identity=$2
	hook_digest=$3
	claim_dir=
	trap restore_claimed_hook EXIT
	trap 'exit 129' HUP
	trap 'exit 130' INT
	trap 'exit 143' TERM
	# Never recursively delete the directory or remove unexpected user-owned files.
	if [ -L "$managed_dir" ] || [ -L "$managed_hook" ] || [ ! -f "$managed_hook" ] ||
		[ "$(file_identity "$managed_hook")" != "$hook_identity" ]; then
		echo "Retaining managed hook snapshot: path changed during inspection" >&2
		exit 0
	fi
	# Move one public entry into a private directory on the same filesystem.
	# Verify the moved entry and its audited contents before unlinking it.
	# A rename at the public path cannot change the target of the unlink.
	claim_dir=$(preflight_mktemp -d "$managed_dir/pre-commit.cleanup.XXXXXX") || exit 0
	claimed_hook=$claim_dir/pre-commit
	mv -f "$managed_hook" "$claim_dir" || exit 0
	if [ -L "$claimed_hook" ] || [ ! -f "$claimed_hook" ] ||
		[ "$(file_identity "$claimed_hook")" != "$hook_identity" ] ||
		[ "$(hook_content_digest "$claimed_hook")" != "$hook_digest" ]; then
		echo "Retaining managed hook snapshot: path changed during inspection" >&2
		exit 0
	fi
	rm -f "$claimed_hook" || exit $?
	# Only a completed claim can remove the empty managed directory.
	rmdir "$claim_dir" 2>/dev/null || exit 0
	claim_dir=
	rmdir "$managed_dir" 2>/dev/null || :
)

wait_preflight_child() {
	while :; do
		if [ "${1-}" = defer ] && [ -n "$preflight_pending_signal" ]; then
			return "$preflight_pending_signal"
		fi
		preflight_wait_status=0
		wait "$preflight_wait_pid" || preflight_wait_status=$?
		if [ "${1-}" = defer ] && [ -n "$preflight_pending_signal" ]; then
			break
		fi
		[ "$preflight_wait_status" -gt 128 ] || break
		# A trapped signal can interrupt wait before the child exits.
		# Retry while this shell still owns the live child.
		preflight_child_is_active "$preflight_wait_pid" || break
	done
	return "$preflight_wait_status"
}

preflight_child_is_active() {
	preflight_owned_child=$1
	# Use the current shell's job table. A PID probe cannot establish ownership,
	# and jobs -p can include a reaped child on some shells.
	LC_ALL=C jobs -l >"$preflight_state_dir/supervisor-jobs" || return 1
	while read -r preflight_job preflight_marker preflight_job_pid preflight_job_state _; do
		case "$preflight_job" in '['*[0-9]']'*) ;; *) continue ;; esac
		case "$preflight_marker" in
			+|-) : ;;
			*) preflight_job_state=$preflight_job_pid; preflight_job_pid=$preflight_marker ;;
		esac
		[ "$preflight_job_pid" = "$preflight_owned_child" ] || continue
		case "$preflight_job_state" in
			Running|Stopped) return 0 ;;
			*) continue ;;
		esac
	done <"$preflight_state_dir/supervisor-jobs"
	return 1
}

cleanup_preflight_git() {
	# Ignore follow-up signals in this shell. A no-op trap can interrupt wait
	# while Bash 3.2 is reaping the rollback children.
	trap '' HUP INT TERM
	if [ -n "$preflight_runner_pid" ]; then
		: >"$preflight_state_dir/cancelled"
		kill -TERM "$preflight_runner_pid" 2>/dev/null || :
		preflight_wait_pid=$preflight_runner_pid
		wait_preflight_child 2>/dev/null || :
		preflight_runner_pid=
	fi
	# Keep the watchdog alive until the runner is reaped. If a trapped reader
	# signal leaves the supervisor stuck in a final ownership probe, the
	# watchdog must still be able to expire and terminate that runner.
	stop_preflight_watchdog
	rm -rf "$preflight_state_dir"
	preflight_state_dir=
	rm -f "$preflight_output_file"
	preflight_output_file=
	return 0
}

stop_preflight_watchdog() {
	if [ -n "$preflight_watchdog_pid" ]; then
		kill -USR1 "$preflight_watchdog_pid" 2>/dev/null || :
		preflight_wait_pid=$preflight_watchdog_pid
		wait_preflight_child 2>/dev/null || :
		preflight_watchdog_pid=
	fi
	return 0
}

start_preflight_watchdog() {
	(
		# Group cancellation must not remove the deadline. The sleeper inherits
		# these ignored signals; only the owning shell can request an early stop.
		trap '' HUP INT TERM
		watchdog_stop=
		watchdog_publishing=1
		sleeper_pid=
		finish_watchdog() {
			trap '' USR1
			if [ -n "$sleeper_pid" ]; then
				kill -KILL "$sleeper_pid" 2>/dev/null || :
				wait "$sleeper_pid" 2>/dev/null || :
			fi
			exit 0
		}
		trap 'if [ "$watchdog_publishing" -eq 1 ]; then watchdog_stop=1; else finish_watchdog; fi' USR1
		sleep 10 & sleeper_pid=$!
		watchdog_publishing=0
		[ -z "$watchdog_stop" ] || finish_watchdog
		printf x >"$preflight_state_dir/watchdog-ready"
		wait "$sleeper_pid" || :
		sleeper_pid=
		# Claiming result publication removes active before result exists. A
		# blocked or failed publication must not disable the deadline.
		if [ ! -f "$preflight_state_dir/result" ] || [ -f "$preflight_state_dir/cancelled" ]; then
			rmdir "$preflight_state_dir/active" 2>/dev/null || :
			printf x >"$preflight_state_dir/expired"
			# The runner can still be starting when the deadline expires. Keep
			# looking briefly so a reader published just after expiry is signalled.
			deadline_ticks=0
			while [ "$deadline_ticks" -lt 100 ]; do
				if [ -f "$preflight_state_dir/runner-pid" ]; then
					read -r runner_pid <"$preflight_state_dir/runner-pid" || exit 1
					case "$runner_pid" in
						''|*[!0-9]*|0) exit 1 ;;
						*) : ;;
					esac
					kill -TERM "$runner_pid" 2>/dev/null || :
					break
				fi
				deadline_ticks=$((deadline_ticks + 1))
				sleep 0.01
			done
		fi
	) </dev/null >/dev/null 2>&1 & preflight_watchdog_pid=$!
	# A signal before the watchdog installs its traps cannot strand a runner:
	# no runner starts until the watchdog has published its protected sleeper.
	while [ ! -f "$preflight_state_dir/watchdog-ready" ]; do
		if [ -n "$preflight_pending_signal" ]; then
			preflight_defer_signals=0
			preflight_signal_status=$preflight_pending_signal
			preflight_handle_signal
		fi
		kill -0 "$preflight_watchdog_pid" 2>/dev/null || return 1
		sleep 0.01
	done
}

run_preflight_git() {
	# Publish the temp path and child PIDs before honoring cancellation. Ignore
	# signals only in the allocator subshell so mktemp cannot create a directory
	# and die before its path reaches this shell.
	preflight_pending_signal=
	preflight_defer_signals=1
	preflight_state_dir=$(preflight_mktemp -d "${TMPDIR:-/tmp}/lopper-hooks-preflight.XXXXXX") || {
		status=$?
		preflight_state_dir=
		preflight_defer_signals=0
		if [ -n "$preflight_pending_signal" ]; then
			preflight_signal_status=$preflight_pending_signal
			preflight_handle_signal
		fi
		return "$status"
	}
	mkdir "$preflight_state_dir/active" || {
		# mkdir can create active before interruption makes it report failure.
		rm -rf "$preflight_state_dir"
		preflight_state_dir=
		preflight_defer_signals=0
		if [ -n "$preflight_pending_signal" ]; then
			preflight_signal_status=$preflight_pending_signal
			preflight_handle_signal
		fi
		return 1
	}
	start_preflight_watchdog || {
		cleanup_preflight_git
		preflight_defer_signals=0
		return 1
	}
	if [ -n "$preflight_pending_signal" ]; then
		preflight_defer_signals=0
		preflight_signal_status=$preflight_pending_signal
		preflight_handle_signal
	fi
	# A separate Bash job owns its process group even when a reader exits from
	# a TERM trap. Privileged mode prevents startup hooks or imported functions
	# from changing the supervisor; reader arguments stay positional.
	(
		# The parent ignores follow-up signals during cleanup. Restore the
		# supervisor's own HUP and TERM handling before starting Bash.
		trap - HUP TERM
		exec bash --noprofile --norc -p -c '
state_dir=$1
printf "%s\n" "$$" >"$state_dir/runner-pid" || exit 1
shift
reader_group_is_running() {
	# Keep command substitution out of the trapped supervisor: Bash 5.2 can
	# misparse a signal trap while parsing $(...). Compare the complete job
	# listing so empty, different, or multiple running jobs still fail closed.
	jobs -pr >"$state_dir/running-jobs" || return 1
	printf "%s\n" "$reader_group" >"$state_dir/expected-job" || return 1
	cmp -s "$state_dir/running-jobs" "$state_dir/expected-job"
}
reader_group_is_running_or_interrupted() {
	if [ -z "$interrupted" ] && reader_group_is_running; then
		return 0
	fi
	# Repeated signals can stop an external comparison again during cleanup.
	# After cancellation, read a fresh, complete job listing with builtins.
	[ -n "$interrupted" ] || return 1
	local owned_job= remaining_job= read_status=0
	jobs -pr >"$state_dir/running-jobs" || return 1
	{
		IFS= read -r owned_job && [ "$owned_job" = "$reader_group" ] || return 1
		IFS= read -r remaining_job || read_status=$?
		[ "$read_status" -eq 1 ] && [ -z "$remaining_job" ]
	} <"$state_dir/running-jobs"
}
interrupted=
supervisor_pid=$$
trap "interrupted=1" HUP INT TERM
[ ! -f "$state_dir/expired" ] || exit 124
# Capture only Bash job-launch diagnostics; the anchor restores reader stderr
# before its body can run. No reader or descendant starts before authorization.
exec 3>&2
{
set -m
(
	exec 2>&3 3>&-
	set +m
	# Forward direct anchor interruption to the supervisor as cancellation.
	# Catching signals also preserves normal signal handling in the reader.
	reader_interrupted=
	trap "reader_interrupted=1; kill -TERM \"\$supervisor_pid\" 2>/dev/null || :" HUP INT TERM
	printf x >"$state_dir/ready"
	# Builtins keep failed group setup from leaving any pre-reader descendants.
	# The existing watchdog bounds this brief startup authorization wait.
	while [ ! -f "$state_dir/start" ] || [ -n "$reader_interrupted" ]; do :; done
	reader_status=124
	if [ -z "$reader_interrupted" ]; then
		"$@" </dev/null & reader_pid=$!
		reader_status=0
		wait "$reader_pid" || reader_status=$?
	fi
	# Readers retain their inherited stderr; anchor cleanup must not add Bash
	# job notices to the Git diagnostics used to distinguish missing settings.
	exec 2>/dev/null
	# Keep the group leader alive, without forking during the final group kill.
	(trap "" HUP INT TERM; exec sleep 60) & hold_pid=$!
	if [ -z "$reader_interrupted" ] && rmdir "$state_dir/active" 2>/dev/null; then
		printf "%s\n" "$reader_status" >"$state_dir/pending"
		mv "$state_dir/pending" "$state_dir/result"
	fi
	while kill -0 "$hold_pid" 2>/dev/null; do wait "$hold_pid" || :; done
) & reader_group=$!
set +m
} 2>"$state_dir/launch-error"
exec 3>&-
while [ ! -f "$state_dir/ready" ] && [ -z "$interrupted" ]; do
	reader_group_is_running_or_interrupted || {
		cat "$state_dir/launch-error" >&2
		exit 1
	}
	sleep 0.01
done
reader_group_is_running_or_interrupted || {
	cat "$state_dir/launch-error" >&2
	exit 1
}
# A live owned child cannot reuse an existing group ID. Before authorizing the
# reader, require the kernel to confirm a group with that exact child PID.
if ! kill -0 -- "-$reader_group" 2>/dev/null; then
	# The unapproved anchor has run builtins only, so it has no descendants.
	{
		kill -KILL "$reader_group" || :
		wait "$reader_group" || :
	} 2>/dev/null
	cat "$state_dir/launch-error" >&2
	printf "%s\n" "Could not establish Git preflight process group" >&2
	exit 1
fi
startup_failed=
[ ! -f "$state_dir/expired" ] || interrupted=1
if [ -n "$interrupted" ]; then
	cat "$state_dir/launch-error" >&2
fi
if [ -z "$interrupted" ] && [ -s "$state_dir/launch-error" ]; then
	# Bash calls setpgid in both parent and child. Accept this one child
	# diagnostic only after the live anchored group was proven above.
	printf "%s\n" "--: child setpgid ($reader_group to $reader_group): Operation not permitted" >"$state_dir/expected-launch-error"
	cmp -s "$state_dir/launch-error" "$state_dir/expected-launch-error" || startup_failed=1
	if [ -n "$startup_failed" ]; then
		cat "$state_dir/launch-error" >&2
	fi
fi
if [ -z "$interrupted" ] && [ -z "$startup_failed" ] && [ ! -f "$state_dir/expired" ]; then
	printf x >"$state_dir/start"
fi
# Polling closes the signal-before-wait race and bounds interrupted waits.
# Signal only the still-running anchored job owned by this supervisor.
while [ ! -f "$state_dir/result" ] && [ -z "$interrupted" ] && [ -z "$startup_failed" ] && [ ! -f "$state_dir/expired" ]; do
	reader_group_is_running_or_interrupted || exit 1
	sleep 0.01
done
# Expiry can land after the reader is already blocked. TERM is not required:
# the supervisor owns the process group and must stop it when the file appears.
if [ -f "$state_dir/expired" ]; then
	interrupted=1
fi
# Keep recording cancellation through the final ownership probes. If TERM
# interrupts cmp, the cleanup path retries ownership verification before it
# signals the reader group.
trap "interrupted=1" HUP INT TERM
reader_group_is_running_or_interrupted || exit 1
kill -0 -- "-$reader_group" 2>/dev/null || exit 1
status=124
if [ -n "$interrupted" ] || [ -n "$startup_failed" ]; then
	[ -z "$startup_failed" ] || status=1
	kill -TERM -- "-$reader_group" 2>/dev/null || :
	sleep 1
else
	read -r status <"$state_dir/result" || status=1
fi
reader_group_is_running_or_interrupted || exit 1
kill -0 -- "-$reader_group" 2>/dev/null || exit 1
# Bash can report the deliberately killed job between kill and wait. Keep
# that supervisor notification out of the reader diagnostic stream; the
# reader inherited its original stderr before this cleanup-only redirection.
{
	kill -KILL -- "-$reader_group" || :
	wait "$reader_group" || :
} 2>/dev/null
exit "$status"
' -- "$preflight_state_dir" "$@"
	) &
	preflight_runner_pid=$!
	status=0
	preflight_wait_pid=$preflight_runner_pid
	# A trap running inside the wait must not start a second wait for the same
	# child. Handle cancellation after the interrupted wait returns.
	wait_preflight_child defer || status=$?
	# A signal status can also be the outcome of a completed wait. Enter
	# cancellation with the runner PID only if the shell still owns a live job.
	if [ "$status" -le 128 ] || [ -z "$preflight_pending_signal" ] || ! preflight_child_is_active "$preflight_runner_pid"; then
		preflight_runner_pid=
	fi
	preflight_defer_signals=0
	if [ -n "$preflight_pending_signal" ]; then
		preflight_signal_status=$preflight_pending_signal
		preflight_handle_signal
	fi
	preflight_runner_pid=
	stop_preflight_watchdog
	if [ -f "$preflight_state_dir/expired" ]; then
		rm -rf "$preflight_state_dir"
		preflight_state_dir=
		echo "Timed out while reading Git preflight configuration" >&2
		return 124
	fi
	rmdir "$preflight_state_dir" 2>/dev/null || rm -rf "$preflight_state_dir"
	preflight_state_dir=
	return "$status"
}
