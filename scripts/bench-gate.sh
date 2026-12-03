#!/bin/sh
set -eu

if [ "${MEMORY_BENCH_BASE+x}" != x ]; then
	MEMORY_BENCH_BASE="origin/main"
fi
if [ "${GO+x}" != x ]; then
	GO="go"
fi
: "${GO_BIN:=}"
if [ "${GO_TOOLCHAIN+x}" != x ]; then
	GO_TOOLCHAIN="go1.27.4"
fi
if [ "${BENCH_COUNT+x}" != x ]; then
	BENCH_COUNT="3"
fi
if [ "${BENCH_TIME+x}" != x ]; then
	BENCH_TIME="200ms"
fi
if [ "${MEMORY_BENCH_PACKAGES+x}" != x ]; then
	MEMORY_BENCH_PACKAGES="./internal/lang/shared ./internal/report"
fi
if [ "${MEMORY_BENCH_MAX_BYTES_PCT+x}" != x ]; then
	MEMORY_BENCH_MAX_BYTES_PCT="15"
fi
if [ "${MEMORY_BENCH_MAX_ALLOCS_PCT+x}" != x ]; then
	MEMORY_BENCH_MAX_ALLOCS_PCT="10"
fi
if [ "${BENCH_BASE_OUTPUT+x}" != x ]; then
	BENCH_BASE_OUTPUT=".artifacts/bench-base.out"
fi
if [ "${BENCH_HEAD_OUTPUT+x}" != x ]; then
	BENCH_HEAD_OUTPUT=".artifacts/bench-head.out"
fi
if [ "${MEMORY_BENCH_SUMMARY+x}" != x ]; then
	MEMORY_BENCH_SUMMARY=".artifacts/memory-bench-summary.md"
fi
if [ "${MEMORY_BENCH_STATUS+x}" != x ]; then
	MEMORY_BENCH_STATUS=".artifacts/memory-bench-status.txt"
fi
: "${MEMORY_BENCH_INIT_EVIDENCE_DIR:=}"
if [ "${MEMORY_BENCH_ENFORCE+x}" != x ]; then
	MEMORY_BENCH_ENFORCE="1"
fi
if [ "${GO_TEST_LDFLAGS+x}" != x ]; then
	GO_TEST_LDFLAGS="-X github.com/ben-ranford/lopper/internal/version.buildChannel=${BUILD_CHANNEL:-dev}"
fi

if [ -n "$GO_TEST_LDFLAGS" ]; then
	GO_TEST_LDFLAGS_ARGS="-ldflags \\\"$GO_TEST_LDFLAGS\\\""
else
	GO_TEST_LDFLAGS_ARGS=""
fi

set -eu;
requested_base_ref="$MEMORY_BENCH_BASE";
base_ref="$requested_base_ref";
requested_go_bin="$GO_BIN";
requested_go_toolchain="$GO_TOOLCHAIN";
for artifact_destination in "$BENCH_BASE_OUTPUT" "$BENCH_HEAD_OUTPUT" "$MEMORY_BENCH_SUMMARY" "$MEMORY_BENCH_STATUS"; do
	if [ -z "$artifact_destination" ]; then
		printf "Memory benchmark gate invalid: benchmark artifact destinations must not be empty.\n" >&2;
		exit 2;
	fi;
done
mkdir -p "$(dirname "$BENCH_BASE_OUTPUT")" "$(dirname "$BENCH_HEAD_OUTPUT")" "$(dirname "$MEMORY_BENCH_SUMMARY")" "$(dirname "$MEMORY_BENCH_STATUS")";
write_memory_bench_status() {
	status_code="$1";
	printf "%s\n" "$status_code" > "$MEMORY_BENCH_STATUS";
};
write_invalid_memory_summary() {
	summary_error="$1";
	printf "## Memory Benchmarks\n\nThresholds: bytes/op <= +%s%%, allocs/op <= +%s%%\n\nBase benchmarks: unavailable\nHead benchmarks: unavailable\n\nInput errors:\n- %s\n\nComparison status: invalid\nResult: benchmark input could not be read for a safe memory comparison.\n" "$MEMORY_BENCH_MAX_BYTES_PCT" "$MEMORY_BENCH_MAX_ALLOCS_PCT" "$summary_error" > "$MEMORY_BENCH_SUMMARY";
	write_memory_bench_status "2";
};
write_harness_change_requires_approval_summary() {
	summary_error="$1";
	printf "## Memory Benchmarks\n\nThresholds: bytes/op <= +%s%%, allocs/op <= +%s%%\n\nBase benchmarks: unavailable\nHead benchmarks: unavailable\n\nInput errors:\n- %s\n\nComparison status: invalid\nResult: benchmark harness changed; add the memory-approved label to acknowledge the unmatched base definition.\n" "$MEMORY_BENCH_MAX_BYTES_PCT" "$MEMORY_BENCH_MAX_ALLOCS_PCT" "$summary_error" > "$MEMORY_BENCH_SUMMARY";
	write_memory_bench_status "1";
};
fail_invalid_memory_gate() {
	diagnostic="$1";
	summary_error="$diagnostic";
	printf "Memory benchmark gate invalid: %s\n" "$diagnostic" >&2;
	if [ "$#" -gt 1 ]; then
		summary_error="$2";
	fi;
	write_invalid_memory_summary "$summary_error";
	exit 2;
};
report_harness_change_requires_approval() {
	diagnostic="$1";
	summary_error="$diagnostic";
	printf "Memory benchmark approval required: %s\n" "$diagnostic" >&2;
	if [ "$#" -gt 1 ]; then
		summary_error="$2";
	fi;
	write_harness_change_requires_approval_summary "$summary_error";
	exit 0;
};
run_configured_go_env() {
	configured_go="$1"
	GOTOOLCHAIN="$requested_go_toolchain" sh -c '
		configured_go="$1"
		# GO is a trusted Make command fragment. Parse it in a child shell so quoted
		# executable paths and wrapper arguments survive the environment boundary.
		eval "set -- $configured_go"
		while [ "$#" -gt 0 ]; do
			case "$1" in
				[A-Za-z_]=*|[A-Za-z_][A-Za-z0-9_]*=*) export "$1"; shift ;;
				*) break ;;
			esac
		done
		[ "$#" -gt 0 ] || exit 127
		exec "$@" env GOROOT GOHOSTOS
	' sh "$configured_go"
};
if [ -z "$requested_go_bin" ]; then
	go_env_output="$(run_configured_go_env "$GO" 2>/dev/null || true)";
	derived_go_root="$(printf '%s\n' "$go_env_output" | sed -n '1p')";
	derived_go_host_os="$(printf '%s\n' "$go_env_output" | sed -n '2p')";
	if [ -z "$derived_go_root" ]; then
		fail_invalid_memory_gate "configured GO command could not resolve GOROOT; set GO_BIN explicitly.";
	fi;
	derived_go_exe="";
	if [ "$derived_go_host_os" = "windows" ]; then derived_go_exe=".exe"; fi;
	requested_go_bin="$derived_go_root/bin/go$derived_go_exe";
fi;
resolve_go_bin_reference() {
	candidate="$1";
	case "$candidate" in
		*/*) resolved="$candidate" ;;
		*) resolved="$(command -v "$candidate" 2>/dev/null || true)" ;;
	esac;
	if [ -z "$resolved" ]; then return 1; fi;
	case "$resolved" in
		/*) ;;
		*) resolved="$PWD/$resolved" ;;
	esac;
	if [ ! -e "$resolved" ]; then return 1; fi;
	printf "%s\n" "$resolved";
};
resolve_go_bin() {
	reference_path="$1";
	resolved_go_bin="";
	resolve_go_bin_error="";
	if [ -z "$reference_path" ] || [ ! -e "$reference_path" ]; then return 1; fi;
	target_path="$reference_path";
	case "$target_path" in
		/*) ;;
		*) target_path="$PWD/$target_path" ;;
	esac;
	symlink_depth=0;
	while [ -L "$target_path" ]; do
		link_parent="$(CDPATH='' cd -P "$(dirname "$target_path")" 2>/dev/null && pwd -P)" || {
			resolve_go_bin_error="could not canonicalize symlink parent '$target_path'.";
			return 2;
		};
		link_target="$(readlink "$target_path" 2>/dev/null)" || {
			resolve_go_bin_error="could not read symbolic link '$target_path'.";
			return 2;
		};
		case "$link_target" in
			/*) target_path="$link_target" ;;
			*) target_path="$link_parent/$link_target" ;;
		esac;
		symlink_depth=$((symlink_depth + 1));
		if [ "$symlink_depth" -gt 40 ]; then
			resolve_go_bin_error="exceeded symlink resolution depth for '$reference_path'.";
			return 2;
		fi;
	done;
	canonical_parent="$(CDPATH='' cd -P "$(dirname "$target_path")" 2>/dev/null && pwd -P)" || {
		resolve_go_bin_error="could not canonicalize parent directory '$target_path'.";
		return 2;
	};
	canonical_name="$(basename "$target_path")" || {
		resolve_go_bin_error="could not determine executable name for '$target_path'.";
		return 2;
	};
	resolved_go_bin="$canonical_parent/$canonical_name";
	return 0;
};
fingerprint_go_bin() {
	go_bin="$1";
	cksum "$go_bin" 2>/dev/null;
};
go_bin_reference_path="$(resolve_go_bin_reference "$requested_go_bin" || true)";
if resolve_go_bin "$go_bin_reference_path"; then
	go_bin_path="$resolved_go_bin";
else
	go_bin_status=$?;
	if [ "$go_bin_status" -eq 1 ]; then
		fail_invalid_memory_gate "configured GO_BIN '$requested_go_bin' is missing or not found." "base benchmark input could not be read: configured GO_BIN '$requested_go_bin' is missing or not found.";
	fi;
	fail_invalid_memory_gate "configured GO_BIN '$requested_go_bin' could not be canonicalized: $resolve_go_bin_error" "base benchmark input could not be read: configured GO_BIN '$requested_go_bin' could not be canonicalized: $resolve_go_bin_error";
fi;
if [ ! -x "$go_bin_path" ]; then
	fail_invalid_memory_gate "configured GO_BIN '$go_bin_path' is not executable." "base benchmark input could not be read: configured GO_BIN '$go_bin_path' is not executable.";
fi;
expected_go_bin_fingerprint="$(fingerprint_go_bin "$go_bin_path" || true)";
if [ -z "$expected_go_bin_fingerprint" ]; then
	fail_invalid_memory_gate "configured GO_BIN '$go_bin_path' could not be fingerprinted." "base benchmark input could not be read: configured GO_BIN '$go_bin_path' could not be fingerprinted.";
fi;
validate_go_bin_identity() {
	phase="$1";
	if resolve_go_bin "$go_bin_reference_path"; then
		current_go_bin_path="$resolved_go_bin";
	else
		fail_invalid_memory_gate "configured GO_BIN '$requested_go_bin' disappeared or became invalid before $phase." "base benchmark input could not be read: configured GO_BIN '$requested_go_bin' disappeared or became invalid before $phase.";
	fi;
	if [ "$current_go_bin_path" != "$go_bin_path" ]; then
		fail_invalid_memory_gate "configured GO_BIN '$requested_go_bin' resolved to '$current_go_bin_path' during $phase after validating '$go_bin_path'." "base benchmark input could not be read: configured GO_BIN '$requested_go_bin' was substituted during $phase.";
	fi;
	if [ ! -x "$current_go_bin_path" ]; then
		fail_invalid_memory_gate "configured GO_BIN '$current_go_bin_path' is not executable during $phase." "base benchmark input could not be read: configured GO_BIN '$current_go_bin_path' is not executable during $phase.";
	fi;
	current_go_bin_fingerprint="$(fingerprint_go_bin "$current_go_bin_path" || true)";
	if [ -z "$current_go_bin_fingerprint" ] || [ "$current_go_bin_fingerprint" != "$expected_go_bin_fingerprint" ]; then
		fail_invalid_memory_gate "configured GO_BIN '$current_go_bin_path' changed in place before $phase." "base benchmark input could not be read: configured GO_BIN '$current_go_bin_path' changed in place before $phase.";
	fi;
};
validate_go_bin_identity "Go toolchain discovery";
expected_go_version="$(GOTOOLCHAIN=$requested_go_toolchain "$go_bin_path" env GOVERSION 2>/dev/null || true)";
if [ -z "$expected_go_version" ]; then
	fail_invalid_memory_gate "configured GO_BIN '$go_bin_path' could not resolve GOVERSION for GOTOOLCHAIN='$requested_go_toolchain'." "base benchmark input could not be read: configured GO_BIN '$go_bin_path' could not resolve GOVERSION for GOTOOLCHAIN='$requested_go_toolchain'.";
fi;
validate_go_toolchain() {
	phase="$1";
	validate_go_bin_identity "$phase";
	resolved_go_version="$(GOTOOLCHAIN=$requested_go_toolchain "$go_bin_path" env GOVERSION 2>/dev/null || true)";
	if [ "$resolved_go_version" != "$expected_go_version" ]; then
		fail_invalid_memory_gate "configured GO_BIN '$go_bin_path' reported GOVERSION '$resolved_go_version' during $phase; expected '$expected_go_version'." "base benchmark input could not be read: configured GO_BIN '$go_bin_path' reported GOVERSION '$resolved_go_version' during $phase; expected '$expected_go_version'.";
	fi;
};
run_validated_go() {
	phase="$1";
	shift;
	validate_go_toolchain "$phase";
	GOTOOLCHAIN=$requested_go_toolchain "$go_bin_path" "$@";
};
run_validated_go_test() {
	phase="$1";
	shift;
	if [ -n "$GO_TEST_LDFLAGS" ]; then
		run_validated_go "$phase" test -ldflags "$GO_TEST_LDFLAGS" "$@";
	else
		run_validated_go "$phase" test "$@";
	fi;
};
validate_go_toolchain "initial validation";
go_version_log="$(GOTOOLCHAIN=$requested_go_toolchain "$go_bin_path" version 2>/dev/null || true)";
reported_go_version="${go_version_log#go version }";
if [ "$reported_go_version" = "$go_version_log" ]; then
	reported_go_version="";
else
	reported_go_version="${reported_go_version% *}";
fi;
if [ -z "$go_version_log" ] || [ "$reported_go_version" != "$expected_go_version" ]; then
	fail_invalid_memory_gate "configured GO_BIN '$go_bin_path' reported version '$reported_go_version' for GOTOOLCHAIN='$requested_go_toolchain'; expected '$expected_go_version'." "base benchmark input could not be read: configured GO_BIN '$go_bin_path' reported version '$reported_go_version' for GOTOOLCHAIN='$requested_go_toolchain'; expected '$expected_go_version'.";
fi;
echo "Memory benchmark GO_BIN: $go_bin_path";
echo "Memory benchmark Go toolchain: $expected_go_version";
benchmark_harness_append_file() {
	fingerprint_kind="$1";
	fingerprint_file="$2";
	fingerprint_hash="$3";
	fingerprint_output="$4";
	if [ -z "$fingerprint_hash" ]; then
		case "$fingerprint_kind" in
			test-workload-embed|xtest-workload-embed)
				fingerprint_hash=$(git hash-object --no-filters -- "$fingerprint_dir/$fingerprint_file" 2>/dev/null) || return 1 ;;
			*)
				fingerprint_hash=$(git hash-object -- "$fingerprint_dir/$fingerprint_file" 2>/dev/null) || return 1 ;;
		esac;
	fi;
	printf "%s\t%s\t%s\n" "$fingerprint_kind" "$fingerprint_file" "$fingerprint_hash" >> "$fingerprint_output";
};
cleanup_harness_fingerprint() {
	rm -f "$fingerprint_go_files_tmp" "$fingerprint_files_tmp" "$fingerprint_kind_files_tmp" "$fingerprint_manifest_tmp" "$fingerprint_workload_tmp" "$fingerprint_metadata_tmp" "$fingerprint_envelope_tmp" "$fingerprint_validated_tmp";
	rmdir "$fingerprint_tmp_dir";
};
benchmark_harness_fingerprint() {
	fingerprint_pkg="$1";
	fingerprint_selection="$2";
	fingerprint_tmp_dir=$(mktemp -d) || return 1;
	fingerprint_go_files_tmp="$fingerprint_tmp_dir/go-files";
	fingerprint_files_tmp="$fingerprint_tmp_dir/rows";
	fingerprint_kind_files_tmp="$fingerprint_tmp_dir/kind-files";
	fingerprint_manifest_tmp="$fingerprint_tmp_dir/manifest";
	fingerprint_workload_tmp="$fingerprint_tmp_dir/workload";
	fingerprint_metadata_tmp="$fingerprint_tmp_dir/normal.json";
	fingerprint_envelope_tmp="$fingerprint_tmp_dir/envelope";
	fingerprint_validated_tmp="$fingerprint_tmp_dir/validated";
	if ! GOFLAGS=-buildvcs=false run_validated_go "benchmark normal package metadata for '$fingerprint_pkg'" list -json "$fingerprint_pkg" > "$fingerprint_metadata_tmp"; then
		cleanup_harness_fingerprint;
		return 1;
	fi;
	if ! fingerprint_import_path=$(GOFLAGS=-buildvcs=false run_validated_go "benchmark package identity for '$fingerprint_pkg'" list -f '{{.ImportPath}}' "$fingerprint_pkg"); then
		cleanup_harness_fingerprint;
		return 1;
	fi;
	if ! fingerprint_dir=$(GOFLAGS=-buildvcs=false run_validated_go "benchmark harness directory resolution for '$fingerprint_pkg'" list -f '{{.Dir}}' "$fingerprint_pkg" 2>/dev/null); then
		cleanup_harness_fingerprint;
		return 1;
	fi;
	if ! GOFLAGS=-buildvcs=false run_validated_go "benchmark harness file resolution for '$fingerprint_pkg'" list -test -f '{{range .TestGoFiles}}{{printf "test\t%s\n" .}}{{end}}{{range .XTestGoFiles}}{{printf "xtest\t%s\n" .}}{{end}}' "$fingerprint_pkg" > "$fingerprint_go_files_tmp" 2>/dev/null; then
		cleanup_harness_fingerprint;
		return 1;
	fi;
	if ! LC_ALL=C sort -u -o "$fingerprint_go_files_tmp" "$fingerprint_go_files_tmp"; then
		cleanup_harness_fingerprint;
		return 1;
	fi;
	: > "$fingerprint_files_tmp";
	for fingerprint_kind in test xtest; do
		awk -F "$(printf '\t')" -v kind="$fingerprint_kind" '$1 == kind { print $2 }' "$fingerprint_go_files_tmp" > "$fingerprint_kind_files_tmp";
		if ! "$benchmark_harness_selector_bin" "$fingerprint_dir" "$fingerprint_kind" "$fingerprint_metadata_tmp" "$fingerprint_import_path" "$fingerprint_selection" < "$fingerprint_kind_files_tmp" > "$fingerprint_envelope_tmp" || ! "$benchmark_harness_selector_bin" validate "$fingerprint_kind" < "$fingerprint_envelope_tmp" > "$fingerprint_validated_tmp"; then
			cleanup_harness_fingerprint;
			return 1;
		fi;
		cat "$fingerprint_validated_tmp" >> "$fingerprint_files_tmp" || { cleanup_harness_fingerprint; return 1; };
	done;
	if ! LC_ALL=C sort -u -o "$fingerprint_files_tmp" "$fingerprint_files_tmp"; then
		cleanup_harness_fingerprint;
		return 1;
	fi;
	: > "$fingerprint_manifest_tmp";
	: > "$fingerprint_workload_tmp";
	fingerprint_failed=0;
	while IFS=$(printf '\t') read -r fingerprint_kind fingerprint_file fingerprint_hash; do
		[ -n "$fingerprint_file" ] || continue;
		case "$fingerprint_kind" in
			test|xtest|test-init|xtest-init|test-embed|xtest-embed)
				fingerprint_destination="$fingerprint_manifest_tmp" ;;
			test-workload|xtest-workload|test-workload-entry|xtest-workload-entry|test-workload-import|xtest-workload-import|test-workload-embed|xtest-workload-embed)
				fingerprint_destination="$fingerprint_workload_tmp" ;;
			*) cleanup_harness_fingerprint; return 1 ;;
		esac;
		if ! benchmark_harness_append_file "$fingerprint_kind" "$fingerprint_file" "$fingerprint_hash" "$fingerprint_destination"; then
			fingerprint_failed=1;
			break;
		fi;
	done < "$fingerprint_files_tmp";
	LC_ALL=C sort -u -o "$fingerprint_manifest_tmp" "$fingerprint_manifest_tmp" || fingerprint_failed=1;
	LC_ALL=C sort -u -o "$fingerprint_workload_tmp" "$fingerprint_workload_tmp" || fingerprint_failed=1;
	if [ "$fingerprint_failed" -ne 0 ] || ! fingerprint_value=$(git hash-object -- "$fingerprint_manifest_tmp" 2>/dev/null) ||
		! printf 'benchmark-workload-v1\t%s\t%s\n' "$fingerprint_pkg" "$fingerprint_selection" >> "$fingerprint_workload_tmp" ||
		! fingerprint_workload_value=$(git hash-object -- "$fingerprint_workload_tmp" 2>/dev/null); then
		cleanup_harness_fingerprint;
		return 1;
	fi;
	cleanup_harness_fingerprint;
	printf "git-hash-object:%s\tgit-hash-object:%s\n" "$fingerprint_value" "$fingerprint_workload_value";
};
write_benchmark_initialization_inventory() {
	init_role="$1";
	init_pkg="$2";
	init_selection="$3";
	init_revision=$(git rev-parse --verify HEAD) || return 1;
	init_key=$(printf '%s\n' "$init_pkg" | git hash-object --stdin) || return 1;
	init_environment="$bench_dir/initialization-environment.json";
	init_graph="$bench_dir/$init_role-$init_key-graph.json";
	init_inventory="$bench_dir/initialization-inventory.json";
	init_go_digest=$("$benchmark_harness_selector_bin" sha256 "$go_bin_path") || return 1;
	if ! GOFLAGS=-buildvcs=false run_validated_go "benchmark $init_role initialization environment for '$init_pkg'" env -json GOVERSION GOHOSTOS GOOS GOARCH GOAMD64 GOARM64 GOEXPERIMENT GOTOOLDIR CGO_ENABLED CGO_CFLAGS CGO_CPPFLAGS CGO_CXXFLAGS CGO_LDFLAGS > "$init_environment" ||
		! GOFLAGS=-buildvcs=false run_validated_go "benchmark $init_role initialization inputs for '$init_pkg'" list -deps -test -compiled -export -json "$init_pkg" > "$init_graph" ||
		[ "$("$benchmark_harness_selector_bin" sha256 "$go_bin_path")" != "$init_go_digest" ] ||
		! "$benchmark_harness_selector_bin" init-inventory "$init_environment" "$init_pkg" "$init_revision" "$init_selection" "$GO_TEST_LDFLAGS" "$init_go_digest" < "$init_graph" > "$init_inventory"; then
		return 1;
	fi;
	init_destination="$bench_dir/$init_role-$init_revision-$init_key.json";
	mv -f "$init_inventory" "$init_destination" || return 1;
	printf 'Benchmark initialization evidence: %s\n' "$init_destination";
};
# A plan can authorize only the workload whose digest names the protected blob.
# Read the policy and build the verifier from the exact comparison base.
load_benchmark_move_plan() {
	move_policy=".github/benchmark-moves/${workload_fingerprint#git-hash-object:}.json";
	move_entry=$(git --no-replace-objects ls-tree "$base_commit" -- "$move_policy") || return 1;
	case "$move_entry" in
		"100644 blob "*) ;;
		*) return 1 ;;
	esac;
	move_blob=$(git --no-replace-objects rev-parse --verify "$base_commit:$move_policy") || return 1;
	git --no-replace-objects cat-file blob "$move_blob" > "$bench_dir/move-plan.json" || return 1;
};

verify_benchmark_move() {
	move_verifier="$bench_dir/benchinit";
	if [ ! -x "$move_verifier" ]; then
		(cd "$base_tree" && GOWORK=off GOFLAGS='-buildvcs=false -mod=readonly' run_validated_go "protected benchmark move verifier build" build -trimpath -o "$move_verifier" ./tools/benchinit) || return 1;
	fi;
	move_plan_digest=$("$benchmark_harness_selector_bin" sha256 "$bench_dir/move-plan.json") || return 1;
	move_go_digest=$("$benchmark_harness_selector_bin" sha256 "$go_bin_path") || return 1;
	set -- -plan "$bench_dir/move-plan.json" -plan-sha256 "$move_plan_digest" \
		-go-bin "$go_bin_path" -go-bin-sha256 "$move_go_digest" -go-toolchain "$requested_go_toolchain" \
		-base-tree "$base_tree" -base-revision "$base_commit" -head-tree "$PWD" -head-revision "$init_revision";
	for move_side in base head; do
		move_revision="$base_commit";
		if [ "$move_side" = head ]; then
			move_revision="$init_revision";
		fi;
		move_inventory="$bench_dir/$move_side-$move_revision-$init_key.json";
		move_graph="$bench_dir/$move_side-$init_key-graph.json";
		move_inventory_digest=$("$benchmark_harness_selector_bin" sha256 "$move_inventory") || return 1;
		move_graph_digest=$("$benchmark_harness_selector_bin" sha256 "$move_graph") || return 1;
		set -- "$@" "-$move_side-inventory" "$move_inventory" "-$move_side-inventory-sha256" "$move_inventory_digest" \
			"-$move_side-graph" "$move_graph" "-$move_side-graph-sha256" "$move_graph_digest";
	done;
	move_proof="$bench_dir/proof-$init_key.json";
	move_result=0;
	validate_go_toolchain "protected benchmark move proof" || return 1;
	"$move_verifier" "$@" > "$move_proof" || move_result=$?;
	if [ "$move_result" -eq 3 ] && [ "$MEMORY_BENCH_ENFORCE" = "0" ]; then
		report_harness_change_requires_approval "base benchmark definition for package '$bench_pkg' does not match the reviewed initializer plan.";
	fi;
	[ "$move_result" -eq 0 ] || return 1;
	move_proof_digest=$("$benchmark_harness_selector_bin" sha256 "$move_proof") || return 1;
	cat "$move_proof" || return 1;
	printf '\nReviewed benchmark move for %s (%s)\n\n- Base %s, harness %s\n- Head %s, harness %s\n- Workload %s\n- Base policy %s, blob %s, %s\n- Verified compiler proof %s (full JSON in the benchmark log)\n' \
		"$bench_pkg" "$bench_selection" "$base_commit" "$base_harness_fingerprint" "$init_revision" "$harness_fingerprint" "$workload_fingerprint" "$move_policy" "$move_blob" "$move_plan_digest" "$move_proof_digest" >> "$bench_dir/move-summary.md";
};
format_benchmark_definition() {
	invocation_pkg="$1";
	invocation_selection="$2";
	invocation_fingerprint="$3";
	printf "package=%s selection=%s -run '^$' GO_TEST_LDFLAGS_ARGS=%s flags=-benchmem -count=%s -benchtime=%s harness-files=benchmark-test-go-files,benchmark-test-embed-files harness-fingerprint=%s invocation=GOFLAGS=-buildvcs=false GOTOOLCHAIN=%s %s test %s -run '^$' -bench '%s' -benchmem -count=%s -benchtime=%s '%s'" "$invocation_pkg" "$invocation_selection" "$GO_TEST_LDFLAGS_ARGS" "$BENCH_COUNT" "$BENCH_TIME" "$invocation_fingerprint" "$requested_go_toolchain" "$go_bin_path" "$GO_TEST_LDFLAGS_ARGS" "$invocation_selection" "$BENCH_COUNT" "$BENCH_TIME" "$invocation_pkg";
};
if ! base_commit=$(git rev-parse --verify -q --end-of-options "$base_ref^{commit}"); then
	echo "Memory benchmark base ref '$base_ref' is missing or invalid; failing closed.";
	fail_invalid_memory_gate "base benchmark input could not be read: requested base ref '$base_ref' is missing or invalid.";
fi;
pending_merge_head_matches_base() {
	candidate_base_commit="$1";
	if ! merge_head_path=$(git rev-parse --git-path MERGE_HEAD 2>/dev/null); then
		return 1;
	fi;
	if [ ! -f "$merge_head_path" ]; then
		return 1;
	fi;
	if ! merge_head_line_count=$(wc -l < "$merge_head_path" | tr -d '[:space:]'); then
		return 1;
	fi;
	if [ "$merge_head_line_count" != "1" ]; then
		return 1;
	fi;
	pending_merge_head=$(cat "$merge_head_path") || return 1;
	if [ -z "$pending_merge_head" ]; then
		return 1;
	fi;
	if ! pending_merge_commit=$(git rev-parse --verify -q --end-of-options "$pending_merge_head^{commit}"); then
		return 1;
	fi;
	if [ "$pending_merge_head" != "$pending_merge_commit" ]; then
		return 1;
	fi;
	[ "$candidate_base_commit" = "$pending_merge_commit" ];
};
if ! git merge-base --is-ancestor "$base_commit" HEAD >/dev/null 2>&1; then
	if pending_merge_head_matches_base "$base_commit"; then
		echo "Memory benchmark base ref '$base_ref' matches the pending merge head $base_commit; accepting the in-progress merge comparison.";
	else
		echo "Memory benchmark base ref '$base_ref' is not an ancestor of HEAD; failing closed.";
		fail_invalid_memory_gate "base benchmark input could not be read: requested base ref '$base_ref' is not an ancestor of HEAD.";
	fi;
fi;
base_ref="$base_commit";
bench_dir=$(mktemp -d);
base_tree="$bench_dir/base";
base_output_tmp=$(mktemp);
head_output_tmp=$(mktemp);
bench_packages_tmp=$(mktemp);
bench_definitions_tmp=$(mktemp);
trap '(unset GIT_INDEX_FILE; git worktree remove --force "$base_tree" >/dev/null 2>&1 || true); rm -rf "$bench_dir"; rm -f "$base_output_tmp" "$head_output_tmp" "$bench_packages_tmp" "$bench_definitions_tmp"' EXIT INT TERM;
benchmark_harness_selector_bin="$bench_dir/benchharness";
benchmark_harness_selector_src="$bench_dir/benchharness.go";
cat > "$benchmark_harness_selector_src" <<'GOEOF';
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type harnessDecl struct {
	file string
	decl ast.Decl
}

func main() {
	if err := runHarness(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func runHarness() error {
	if len(os.Args) == 3 && os.Args[1] == "sha256" {
		value, err := initFileSHA256(os.Args[2])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, value)
		return err
	}
	if len(os.Args) == 6 && os.Args[1] == "init-delta" {
		return writeInitDelta(os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Stdout)
	}
	if len(os.Args) > 1 && os.Args[1] == "init-inventory" {
		return runInitializationInventory(os.Args[2:], os.Stdin, os.Stdout)
	}
	if len(os.Args) == 3 && os.Args[1] == "validate" {
		rows, err := validateHarnessEnvelope(os.Stdin, os.Args[2])
		if err != nil {
			return err
		}
		for _, row := range rows {
			if _, err := fmt.Fprintln(os.Stdout, row); err != nil {
				return err
			}
		}
		return nil
	}
	if len(os.Args) != 5 && len(os.Args) != 6 {
		return fmt.Errorf("usage: benchharness <package-dir> <test|xtest> <normal-metadata> <import-path> [benchmark-selection]")
	}
	var selection *regexp.Regexp
	if len(os.Args) == 6 {
		var err error
		selection, err = regexp.Compile(os.Args[5])
		if err != nil {
			return fmt.Errorf("invalid workload selection: %w", err)
		}
	}
	metadata, err := readHarnessPackage(os.Args[3], os.Args[1], os.Args[4])
	if err != nil {
		return err
	}
	rows, err := benchmarkHarnessManifest(os.Args[1], os.Args[2], os.Stdin, metadata, selection)
	if err != nil {
		return err
	}
	return writeHarnessEnvelope(os.Stdout, os.Args[2], rows)
}

// The inventory supplies compiler inputs for diagnostics and typed move verification.
// It records the selected compiler inputs and a source-level schedule, including
// packages whose compiler- or native-generated behavior is opaque.
type initGraphPackage struct {
	ImportPath, Name, Dir, ForTest, Export string
	Standard, Incomplete                   bool
	Error                                  *struct{ Err string }
	Module                                 *struct{ GoVersion string }
	Imports                                []string
	ImportMap                              map[string]string
	GoFiles, CompiledGoFiles, CgoFiles, CFiles, CXXFiles, MFiles, HFiles, FFiles,
	SFiles, SwigFiles, SwigCXXFiles, SysoFiles, EmbedFiles []string
}

type initEnvironment struct {
	GOVERSION, GOHOSTOS, GOOS, GOARCH, GOAMD64, GOARM64, GOEXPERIMENT, GOTOOLDIR string
	CGO_ENABLED, CGO_CFLAGS, CGO_CPPFLAGS, CGO_CXXFLAGS, CGO_LDFLAGS             string
}

type initInventory struct {
	Schema              string
	Package             string
	Revision            string
	Selection           string
	LinkerFlags         string
	GoBinaryFingerprint string
	CompilerSHA256      string
	LinkerSHA256        string
	Environment         initEnvironment
	Packages            []initPackageEvidence
}

type initPackageEvidence struct {
	Variant         string
	CompilerPath    string
	Name            string
	ForTest         string
	ModuleGoVersion string
	Imports         []string
	ImportMap       map[string]string
	Inputs          []initInputEvidence
	ExportSHA256    string
	Opaque          []string
	Initializers    []initStepEvidence
}

type initInputEvidence struct {
	Kind, Path, SHA256 string
}

type initStepEvidence struct {
	Kind       string
	Targets    []string
	File       string
	Line       int
	Source     string
	References []initTypedReference
}

type initTypedReference struct {
	Identifier  string
	Package     string
	Declaration string
}

func runInitializationInventory(args []string, graph io.Reader, output io.Writer) error {
	if len(args) != 6 {
		return fmt.Errorf("usage: benchharness init-inventory <go-env-json> <tested-package> <revision> <selection> <linker-flags> <go-bin-fingerprint>")
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	inventory := initInventory{
		Schema: "go-test-initialization-v1", Package: args[1], Revision: args[2],
		Selection: args[3], LinkerFlags: args[4], GoBinaryFingerprint: args[5],
	}
	if err := json.Unmarshal(data, &inventory.Environment); err != nil {
		return err
	}
	if !strings.HasPrefix(inventory.Environment.GOVERSION, "go") || inventory.Environment.GOOS == "" ||
		(inventory.Environment.CGO_ENABLED != "0" && inventory.Environment.CGO_ENABLED != "1") {
		return fmt.Errorf("missing initialization toolchain identity")
	}
	sizes := types.SizesFor("gc", inventory.Environment.GOARCH)
	if sizes == nil {
		return fmt.Errorf("unsupported initialization architecture %q", inventory.Environment.GOARCH)
	}
	inventory.CompilerSHA256, inventory.LinkerSHA256, err = initToolchainHashes(inventory.Environment)
	if err != nil {
		return err
	}
	packages, err := readInitGraph(graph)
	if err != nil {
		return err
	}
	order, reachable, err := initPackageSchedule(packages, inventory.Package+".test")
	if err != nil {
		return err
	}
	for _, pkg := range order {
		evidence, err := packageInitializationEvidence(pkg, reachable, sizes)
		if err != nil {
			return fmt.Errorf("package initialization %s: %w", pkg.ImportPath, err)
		}
		inventory.Packages = append(inventory.Packages, evidence)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(inventory)
}

// Source-stable packages may have different compiled archive hashes when their
// checkout path changes. For opaque packages the complete archive remains part
// of the comparison because source-level initializer evidence is incomplete.
type initScheduleDelta struct {
	BaseRevision, HeadRevision string
	SourceStablePackages       int
	SourceStableOrderEqual     bool
	OpaqueRecordsAndOrderEqual bool
	Changed, Added, Removed    []string
}

func readOrderedInitInventory(file, revision string) (initInventory, error) {
	var inventory initInventory
	data, err := os.ReadFile(file)
	if err != nil {
		return inventory, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&inventory); err != nil {
		return inventory, err
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF {
		return inventory, fmt.Errorf("trailing initialization evidence in %s", file)
	}
	if revision == "" || inventory.Schema != "go-test-initialization-v1" || inventory.Revision != revision || len(inventory.Packages) == 0 {
		return inventory, fmt.Errorf("invalid initialization inventory for %s", revision)
	}
	return inventory, nil
}

func initInventoryIndex(packages []initPackageEvidence) (map[string]initPackageEvidence, []initPackageEvidence, error) {
	index := make(map[string]initPackageEvidence, len(packages))
	var opaque []initPackageEvidence
	for _, pkg := range packages {
		if _, exists := index[pkg.Variant]; exists || pkg.Variant == "" {
			return nil, nil, fmt.Errorf("duplicate or empty package variant %q", pkg.Variant)
		}
		if len(pkg.Opaque) > 0 {
			opaque = append(opaque, pkg)
		} else {
			pkg.ExportSHA256 = ""
		}
		index[pkg.Variant] = pkg
	}
	return index, opaque, nil
}

func compareInitSchedules(base, head []initPackageEvidence) (initScheduleDelta, error) {
	var delta initScheduleDelta
	left, leftOpaque, err := initInventoryIndex(base)
	if err != nil {
		return delta, err
	}
	right, rightOpaque, err := initInventoryIndex(head)
	if err != nil {
		return delta, err
	}
	delta.OpaqueRecordsAndOrderEqual = reflect.DeepEqual(leftOpaque, rightOpaque)
	var before, after []string
	stable := make(map[string]bool)
	for _, pkg := range base {
		other, exists := right[pkg.Variant]
		switch {
		case !exists:
			delta.Removed = append(delta.Removed, pkg.Variant)
		case !reflect.DeepEqual(left[pkg.Variant], other):
			delta.Changed = append(delta.Changed, pkg.Variant)
		default:
			stable[pkg.Variant] = true
			before = append(before, pkg.Variant)
		}
	}
	for _, pkg := range head {
		if stable[pkg.Variant] {
			after = append(after, pkg.Variant)
		} else if _, exists := left[pkg.Variant]; !exists {
			delta.Added = append(delta.Added, pkg.Variant)
		}
	}
	delta.SourceStablePackages = len(before)
	delta.SourceStableOrderEqual = slices.Equal(before, after)
	return delta, nil
}

func writeInitDelta(baseFile, headFile, baseRevision, headRevision string, output io.Writer) error {
	base, err := readOrderedInitInventory(baseFile, baseRevision)
	if err != nil {
		return err
	}
	head, err := readOrderedInitInventory(headFile, headRevision)
	if err != nil {
		return err
	}
	basePackages, headPackages := base.Packages, head.Packages
	base.Packages, head.Packages = nil, nil
	base.Revision, head.Revision = "", ""
	if !reflect.DeepEqual(base, head) {
		return fmt.Errorf("initialization toolchain, package or benchmark selection differs")
	}
	delta, err := compareInitSchedules(basePackages, headPackages)
	if err != nil {
		return err
	}
	delta.BaseRevision, delta.HeadRevision = baseRevision, headRevision
	return json.NewEncoder(output).Encode(delta)
}

func initToolchainHashes(environment initEnvironment) (string, string, error) {
	if !filepath.IsAbs(environment.GOTOOLDIR) || environment.GOHOSTOS == "" {
		return "", "", fmt.Errorf("missing initialization tool directory or host identity")
	}
	suffix := ""
	if environment.GOHOSTOS == "windows" {
		suffix = ".exe"
	}
	compiler, err := initFileSHA256(filepath.Join(environment.GOTOOLDIR, "compile"+suffix))
	if err != nil {
		return "", "", fmt.Errorf("read initialization compiler: %w", err)
	}
	linker, err := initFileSHA256(filepath.Join(environment.GOTOOLDIR, "link"+suffix))
	if err != nil {
		return "", "", fmt.Errorf("read initialization linker: %w", err)
	}
	return compiler, linker, nil
}

func initCompilerPath(variant string) string {
	path, _, _ := strings.Cut(variant, " [")
	return path
}

func readInitGraph(input io.Reader) (map[string]*initGraphPackage, error) {
	decoder := json.NewDecoder(input)
	packages := make(map[string]*initGraphPackage)
	for {
		var pkg initGraphPackage
		err := decoder.Decode(&pkg)
		if err == io.EOF {
			return packages, nil
		}
		if err != nil {
			return nil, err
		}
		if pkg.ImportPath == "" || packages[pkg.ImportPath] != nil {
			return nil, fmt.Errorf("missing or duplicate Go test package variant %q", pkg.ImportPath)
		}
		packages[pkg.ImportPath] = &pkg
	}
}

func initPackageSchedule(packages map[string]*initGraphPackage, testMain string) ([]*initGraphPackage, map[string]*initGraphPackage, error) {
	main := packages[testMain]
	if main == nil || main.Name != "main" || main.ForTest != "" {
		return nil, nil, fmt.Errorf("generated test main %q missing", testMain)
	}
	reachable := make(map[string]*initGraphPackage)
	queue := []string{testMain}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		pkg := packages[id]
		if pkg == nil || pkg.Incomplete || pkg.Error != nil {
			return nil, nil, fmt.Errorf("missing or incomplete test dependency variant %q", id)
		}
		path := initCompilerPath(id)
		if seen := reachable[path]; seen != nil {
			if seen == pkg {
				continue
			}
			return nil, nil, fmt.Errorf("ambiguous linked variants of %q", path)
		}
		if err := validateInitImportMap(pkg); err != nil {
			return nil, nil, err
		}
		reachable[path] = pkg
		// go list reports resolved variants in Imports. ImportMap separately
		// translates the import strings written in Go source.
		queue = append(queue, pkg.Imports...)
	}
	sorted := make([]*initGraphPackage, 0, len(reachable))
	for _, pkg := range reachable {
		sorted = append(sorted, pkg)
	}
	sort.Slice(sorted, func(i, j int) bool {
		return initCompilerPath(sorted[i].ImportPath) < initCompilerPath(sorted[j].ImportPath)
	})
	order := make([]*initGraphPackage, 0, len(sorted))
	initialized := make(map[string]bool, len(sorted))
	for len(order) < len(sorted) {
		previous := len(order)
		for _, pkg := range sorted {
			if initialized[pkg.ImportPath] || !initDependenciesReady(pkg, initialized) {
				continue
			}
			order = append(order, pkg)
			initialized[pkg.ImportPath] = true
			break
		}
		if len(order) == previous {
			return nil, nil, fmt.Errorf("cyclic linked initialization graph")
		}
	}
	return order, reachable, nil
}

func validateInitImportMap(pkg *initGraphPackage) error {
	for source, variant := range pkg.ImportMap {
		if source == "" || source == variant || !slices.Contains(pkg.Imports, variant) {
			return fmt.Errorf("invalid source import mapping for %q in %s", source, pkg.ImportPath)
		}
	}
	return nil
}

func initDependenciesReady(pkg *initGraphPackage, initialized map[string]bool) bool {
	for _, id := range pkg.Imports {
		if !initialized[id] {
			return false
		}
	}
	return true
}

type initInputGroup struct {
	kind  string
	files []string
}

func initInputGroups(pkg *initGraphPackage) []initInputGroup {
	return []initInputGroup{
		{"compiled-go", pkg.CompiledGoFiles}, {"go", pkg.GoFiles}, {"cgo", pkg.CgoFiles},
		{"c", pkg.CFiles}, {"cxx", pkg.CXXFiles}, {"m", pkg.MFiles}, {"header", pkg.HFiles},
		{"fortran", pkg.FFiles}, {"assembly", pkg.SFiles}, {"swig", pkg.SwigFiles},
		{"swig-cxx", pkg.SwigCXXFiles}, {"system-object", pkg.SysoFiles}, {"embed", pkg.EmbedFiles},
	}
}

func initSourcePath(pkg *initGraphPackage, kind, name string, index int) (string, string, error) {
	if !filepath.IsAbs(name) {
		if !fs.ValidPath(filepath.ToSlash(name)) || name == "." {
			return "", "", fmt.Errorf("invalid compiler input path %q", name)
		}
		return filepath.Join(pkg.Dir, name), filepath.ToSlash(name), nil
	}
	rel, err := filepath.Rel(pkg.Dir, name)
	if err == nil && filepath.IsLocal(rel) && rel != "." {
		return name, filepath.ToSlash(rel), nil
	}
	// go list supplies content-addressed paths for generated test/cgo source.
	// Name those files by compiler input position and bind the actual bytes.
	if kind != "compiled-go" && kind != "go" {
		return "", "", fmt.Errorf("unexpected absolute compiler input %q", name)
	}
	return name, fmt.Sprintf("@generated/%s/%04d", kind, index), nil
}

func initFileSHA256(name string) (_ string, err error) {
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("non-regular compiler input %q", name)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func packageInitializationEvidence(pkg *initGraphPackage, reachable map[string]*initGraphPackage, sizes types.Sizes) (initPackageEvidence, error) {
	evidence := initPackageEvidence{
		Variant: pkg.ImportPath, CompilerPath: initCompilerPath(pkg.ImportPath), Name: pkg.Name,
		ForTest: pkg.ForTest, Imports: uniqueInitImports(pkg.Imports), ImportMap: pkg.ImportMap,
	}
	if pkg.Module != nil {
		evidence.ModuleGoVersion = pkg.Module.GoVersion
	}
	files, names, err := collectInitInputs(pkg, &evidence)
	if err != nil {
		return evidence, err
	}
	if pkg.Export != "" {
		evidence.ExportSHA256, err = initFileSHA256(pkg.Export)
		if err != nil {
			return evidence, err
		}
	}
	if pkg.Standard {
		evidence.Opaque = append(evidence.Opaque, "toolchain package: compiler/runtime implementation outside source-level inventory")
		return evidence, nil
	}
	if len(pkg.CgoFiles) > 0 || len(pkg.SwigFiles)+len(pkg.SwigCXXFiles) > 0 {
		evidence.Opaque = append(evidence.Opaque, "cgo or generated native initialization outside source-level inventory")
		return evidence, nil
	}
	if len(pkg.SFiles)+len(pkg.SysoFiles) > 0 {
		evidence.Opaque = append(evidence.Opaque, "assembly or system object behavior outside source-level inventory")
	}
	evidence.Initializers, err = typedPackageInitializers(pkg, reachable, sizes, files, names)
	return evidence, err
}

func uniqueInitImports(imports []string) []string {
	unique := make(map[string]bool, len(imports))
	for _, path := range imports {
		unique[path] = true
	}
	ordered := make([]string, 0, len(unique))
	for path := range unique {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	return ordered
}

func collectInitInputs(pkg *initGraphPackage, evidence *initPackageEvidence) ([]string, map[string]string, error) {
	files := make([]string, 0, len(pkg.CompiledGoFiles))
	names := make(map[string]string)
	hashes := make(map[string]string)
	for _, group := range initInputGroups(pkg) {
		for index, name := range group.files {
			absolute, label, err := initSourcePath(pkg, group.kind, name, index)
			if err != nil {
				return nil, nil, err
			}
			hash := hashes[absolute]
			if hash == "" {
				hash, err = initFileSHA256(absolute)
				if err != nil {
					return nil, nil, err
				}
				hashes[absolute] = hash
			}
			evidence.Inputs = append(evidence.Inputs, initInputEvidence{group.kind, label, hash})
			if group.kind == "compiled-go" || (group.kind == "go" && len(pkg.CompiledGoFiles) == 0) {
				files = append(files, absolute)
				names[absolute] = label
			}
		}
	}
	return files, names, nil
}

func typedPackageInitializers(pkg *initGraphPackage, reachable map[string]*initGraphPackage, sizes types.Sizes, files []string, names map[string]string) ([]initStepEvidence, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("no selected Go compiler inputs")
	}
	positions := token.NewFileSet()
	parsed := make([]*ast.File, 0, len(files))
	for _, name := range files {
		node, err := parser.ParseFile(positions, name, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, node)
	}
	importer := importer.ForCompiler(positions, "gc", func(path string) (io.ReadCloser, error) {
		variant := path
		if mapped := pkg.ImportMap[path]; mapped != "" {
			variant = mapped
		}
		dependency := reachable[initCompilerPath(variant)]
		if !slices.Contains(pkg.Imports, variant) || dependency == nil || dependency.ImportPath != variant || dependency.Export == "" {
			return nil, fmt.Errorf("missing export data for linked import %q", path)
		}
		return os.Open(dependency.Export)
	})
	config := types.Config{Importer: importer, Sizes: sizes}
	if pkg.Module != nil && pkg.Module.GoVersion != "" {
		config.GoVersion = "go" + pkg.Module.GoVersion
	}
	info := types.Info{Uses: make(map[*ast.Ident]types.Object)}
	if _, err := config.Check(initCompilerPath(pkg.ImportPath), positions, parsed, &info); err != nil {
		return nil, err
	}
	return orderedInitSteps(positions, parsed, names, &info)
}

func orderedInitSteps(positions *token.FileSet, parsed []*ast.File, names map[string]string, info *types.Info) ([]initStepEvidence, error) {
	steps := make([]initStepEvidence, 0, len(info.InitOrder))
	for _, initializer := range info.InitOrder {
		targets := make([]string, 0, len(initializer.Lhs))
		for _, lhs := range initializer.Lhs {
			targets = append(targets, lhs.Name())
		}
		step, err := newInitStep("variable", targets, initializer.Rhs, positions, names, info)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	for _, file := range parsed {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != "init" {
				continue
			}
			step, err := newInitStep("init-function", []string{"init"}, fn, positions, names, info)
			if err != nil {
				return nil, err
			}
			steps = append(steps, step)
		}
	}
	return steps, nil
}

func newInitStep(kind string, targets []string, node ast.Node, positions *token.FileSet, names map[string]string, info *types.Info) (initStepEvidence, error) {
	var source bytes.Buffer
	if err := format.Node(&source, positions, node); err != nil {
		return initStepEvidence{}, err
	}
	// Ignore //line directives for file identity and order. The actual
	// compiler input names and bytes are already bound in Inputs.
	position := positions.PositionFor(node.Pos(), false)
	label := names[position.Filename]
	if label == "" {
		return initStepEvidence{}, fmt.Errorf("initializer position is outside the selected inputs")
	}
	step := initStepEvidence{Kind: kind, Targets: targets, File: label, Line: position.Line, Source: source.String()}
	ast.Inspect(node, func(node ast.Node) bool {
		id, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		object := info.Uses[id]
		if object != nil && object.Pkg() != nil {
			step.References = append(step.References, initTypedReference{
				Identifier: id.Name, Package: object.Pkg().Path(),
				Declaration: types.ObjectString(object, (*types.Package).Path),
			})
		}
		return true
	})
	return step, nil
}

func benchmarkHarnessManifest(dir, kind string, stdin *os.File, metadata harnessPackage, selection *regexp.Regexp) ([]string, error) {
	files, err := readFileList(stdin)
	if err != nil {
		return nil, err
	}
	if err := metadata.validateTests(kind, files); err != nil {
		return nil, err
	}
	parsed := make(map[string]*ast.File, len(files))
	filesets := make(map[string]*token.FileSet, len(files))
	sources := make(map[string][]byte, len(files))
	decls := make(map[string][]harnessDecl)
	roots := make([]harnessDecl, 0)
	modInfo := loadModuleInfo(dir)
	for _, rel := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		src, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, abs, src, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", rel, err)
		}
		parsed[rel] = file
		filesets[rel] = fset
		sources[rel] = src
		roots = registerHarnessDeclarations(decls, roots, rel, file, modInfo)
	}

	selectedDecls, seenNames := selectedBenchmarkHarnessFiles(roots, decls)
	selectedDecls = protectHarnessImports(parsed, selectedDecls)
	manifest, err := selectedHarnessRows(dir, kind, files, parsed, filesets, sources, selectedDecls, seenNames)
	if err != nil {
		return nil, err
	}
	edges, err := harnessInitializationRows(dir, kind, metadata, parsed, modInfo)
	if err != nil {
		return nil, err
	}
	manifest = append(manifest, edges...)
	if selection != nil {
		workload, err := benchmarkWorkloadRows(dir, kind, files, parsed, filesets, sources, decls, roots, selection)
		if err != nil {
			return nil, err
		}
		manifest = append(manifest, workload...)
	}
	sort.Strings(manifest)
	return manifest, nil
}

// The test-side workload is evidence for a future reviewed move. Production
// implementation and general package initialization are outside this projection.
func benchmarkWorkloadRows(dir, kind string, files []string, parsed map[string]*ast.File, filesets map[string]*token.FileSet, sources map[string][]byte, decls map[string][]harnessDecl, roots []harnessDecl, selection *regexp.Regexp) ([]string, error) {
	roots = benchmarkWorkloadRoots(roots, selection)
	selected, seenNames := selectedBenchmarkHarnessFiles(roots, workloadDeclarations(decls))
	manifest, err := selectedHarnessRows(dir, kind+"-workload", files, parsed, filesets, sources, selected, seenNames)
	if err != nil {
		return nil, err
	}
	for _, root := range roots {
		fn := root.decl.(*ast.FuncDecl)
		hash := selectedDeclarationsSourceHash(sources[root.file], filesets[root.file], []ast.Decl{fn})
		manifest = append(manifest, kind+"-workload-entry\t"+fn.Name.Name+"\t"+hash)
	}
	for file := range selected {
		bindings := workloadImportBindings(parsed[file])
		if len(bindings) != 0 {
			hash := sha256.Sum256([]byte(harnessPayload(bindings)))
			manifest = append(manifest, fmt.Sprintf("%s-workload-import\t%s\tsha256:%x", kind, file, hash))
		}
	}
	return manifest, nil
}

func benchmarkWorkloadRoots(roots []harnessDecl, selection *regexp.Regexp) []harnessDecl {
	workload := make([]harnessDecl, 0, len(roots))
	for _, root := range roots {
		fn, ok := root.decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		name := fn.Name.Name
		if name == "TestMain" || (isGoTestEntrypoint(name, "Benchmark") && selection.MatchString(name)) {
			workload = append(workload, root)
		}
	}
	return workload
}

func workloadDeclarations(decls map[string][]harnessDecl) map[string][]harnessDecl {
	workload := make(map[string][]harnessDecl, len(decls))
	for name, entries := range decls {
		for _, entry := range entries {
			if !isImportDeclaration(entry.decl) {
				workload[name] = append(workload[name], entry)
			}
		}
	}
	return workload
}

// Imports are file scoped. Retain scoped bindings for selected source files,
// while leaving blank imports in the full initialization fingerprint.
func workloadImportBindings(file *ast.File) []string {
	bindings := make([]string, 0, len(file.Imports))
	for _, spec := range file.Imports {
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" {
			bindings = append(bindings, name+"\t"+importPath(spec))
		}
	}
	sort.Strings(bindings)
	return bindings
}

func registerHarnessDeclarations(decls map[string][]harnessDecl, roots []harnessDecl, rel string, file *ast.File, modInfo moduleInfo) []harnessDecl {
	for _, decl := range file.Decls {
		for _, name := range declaredNames(decl) {
			decls[name] = append(decls[name], harnessDecl{file: rel, decl: decl})
		}
		if recvType := methodReceiverTypeName(decl); recvType != "" {
			decls[recvType] = append(decls[recvType], harnessDecl{file: rel, decl: decl})
		}
		for _, name := range importLocalNames(decl) {
			decls[name] = append(decls[name], harnessDecl{file: rel, decl: decl})
		}
		if rootDeclarationCanAffectBenchmark(decl, modInfo) {
			roots = append(roots, harnessDecl{file: rel, decl: decl})
		}
	}
	return roots
}

func selectedHarnessRows(dir, kind string, files []string, parsed map[string]*ast.File, filesets map[string]*token.FileSet, sources map[string][]byte, selectedDecls map[string][]ast.Decl, seenNames map[string]struct{}) ([]string, error) {
	manifest := make([]string, 0, len(selectedDecls))
	seen := make(map[string]struct{})
	for _, rel := range files {
		fileDecls, ok := selectedDecls[rel]
		if !ok {
			continue
		}
		if len(fileDecls) > 0 {
			declHash := selectedDeclarationsSourceHash(sources[rel], filesets[rel], fileDecls)
			appendManifestLine(&manifest, seen, kind, rel, declHash)
		}
		embedFiles, err := embeddedFilesForSelectedFile(dir, parsed[rel], seenNames)
		if err != nil {
			return nil, fmt.Errorf("resolve embeds in %s: %w", rel, err)
		}
		for _, embedFile := range embedFiles {
			appendManifestLine(&manifest, seen, kind+"-embed", embedFile, "")
		}
	}
	return manifest, nil
}

type harnessPackage struct {
	Dir, ImportPath, ForTest                     string
	GoFiles, CgoFiles, TestGoFiles, XTestGoFiles []string
}

func readHarnessPackage(name, dir, importPath string) (_ harnessPackage, err error) {
	var metadata harnessPackage
	file, err := os.Open(name)
	if err != nil {
		return metadata, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&metadata); err != nil {
		return metadata, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return metadata, fmt.Errorf("invalid trailing package metadata")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return metadata, err
	}
	if metadata.Dir != absolute || metadata.ImportPath != importPath || importPath == "" || metadata.ForTest != "" {
		return metadata, fmt.Errorf("normal package metadata identity mismatch")
	}
	return metadata, nil
}

func (hp *harnessPackage) validateTests(kind string, files []string) error {
	expected := hp.TestGoFiles
	if kind == "xtest" {
		expected = hp.XTestGoFiles
	} else if kind != "test" {
		return fmt.Errorf("invalid harness kind %q", kind)
	}
	left, right := append([]string(nil), files...), append([]string(nil), expected...)
	sort.Strings(left)
	sort.Strings(right)
	if strings.Join(left, "\n") != strings.Join(right, "\n") {
		return fmt.Errorf("test inventory does not match normal package metadata")
	}
	return nil
}

// Keep the old closure and embed names; only import emission has new provenance.
func protectHarnessImports(parsed map[string]*ast.File, selected map[string][]ast.Decl) map[string][]ast.Decl {
	references, codeFiles := harnessBindingOrigins(selected)
	result := make(map[string][]ast.Decl, len(selected))
	for file, declarations := range selected {
		result[file] = nil // Retain original selected-file eligibility for embeds.
		for _, decl := range declarations {
			if !isImportDeclaration(decl) {
				result[file] = append(result[file], decl)
			}
		}
	}
	for file, node := range parsed {
		for _, decl := range node.Decls {
			if isImportDeclaration(decl) && retainHarnessImport(decl, codeFiles[file], references) {
				result[file] = append(result[file], decl)
			}
		}
	}
	return result
}

func harnessBindingOrigins(selected map[string][]ast.Decl) (map[string]bool, map[string]bool) {
	references := make(map[string]bool)
	codeFiles := make(map[string]bool)
	for file, declarations := range selected {
		for _, decl := range declarations {
			if isImportDeclaration(decl) {
				continue
			}
			codeFiles[file] = true
			for name := range referencedPackageNames(decl) {
				references[name] = true
			}
		}
	}
	return references, codeFiles
}

func isImportDeclaration(decl ast.Decl) bool {
	group, ok := decl.(*ast.GenDecl)
	return ok && group.Tok == token.IMPORT
}

func retainHarnessImport(decl ast.Decl, codeFile bool, references map[string]bool) bool {
	if codeFile {
		return true
	}
	group := decl.(*ast.GenDecl)
	for _, spec := range group.Specs {
		imported := spec.(*ast.ImportSpec)
		if imported.Name == nil {
			continue
		}
		name := imported.Name.Name
		if name == "_" || name == "." || references[name] {
			return true
		}
	}
	return false
}

func harnessInitializationRows(dir, kind string, metadata harnessPackage, parsed map[string]*ast.File, mod moduleInfo) ([]string, error) {
	paths := make(map[string]bool)
	for _, file := range parsed {
		collectHarnessInitialization(paths, file, mod)
	}
	if kind == "test" {
		for _, name := range append(append([]string(nil), metadata.GoFiles...), metadata.CgoFiles...) {
			if !fs.ValidPath(name) || filepath.Base(name) != name || !strings.HasSuffix(name, ".go") {
				return nil, fmt.Errorf("invalid normal package source %q", name)
			}
			file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.ImportsOnly)
			if err != nil {
				return nil, err
			}
			collectHarnessInitialization(paths, file, mod)
		}
	}
	rows := make([]string, 0, len(paths))
	for path := range paths {
		rows = append(rows, kind+"-init\t"+path+"\t"+harnessInitializationHash(kind, path))
	}
	return rows, nil
}

func collectHarnessInitialization(paths map[string]bool, file *ast.File, mod moduleInfo) {
	for _, spec := range file.Imports {
		if importCanAffectBenchmark(spec, mod) {
			paths[importPath(spec)] = true
		}
	}
}

func harnessInitializationHash(kind, path string) string {
	sum := sha256.Sum256([]byte("harness-init-v1\n" + kind + "\n" + path + "\n"))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func harnessPayload(rows []string) string {
	if len(rows) == 0 {
		return ""
	}
	return strings.Join(rows, "\n") + "\n"
}

func writeHarnessEnvelope(writer io.Writer, kind string, rows []string) error {
	payload := harnessPayload(rows)
	digest := sha256.Sum256([]byte(payload))
	_, err := fmt.Fprintf(writer, "harness-v1\t%s\n%sharness-end\t%s\t%d\tsha256:%x\n", kind, payload, kind, len(rows), digest)
	return err
}

func validateHarnessEnvelope(reader io.Reader, kind string) ([]string, error) {
	if kind != "test" && kind != "xtest" {
		return nil, fmt.Errorf("invalid expected harness kind")
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) || len(data) == 0 || data[len(data)-1] != '\n' {
		return nil, fmt.Errorf("incomplete harness envelope")
	}
	lines := strings.Split(string(data[:len(data)-1]), "\n")
	if len(lines) < 2 || lines[0] != "harness-v1\t"+kind {
		return nil, fmt.Errorf("invalid harness header")
	}
	rows := lines[1 : len(lines)-1]
	if err := validateHarnessRows(rows, kind); err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(harnessPayload(rows)))
	expected := fmt.Sprintf("harness-end\t%s\t%d\tsha256:%x", kind, len(rows), digest)
	if lines[len(lines)-1] != expected {
		return nil, fmt.Errorf("invalid harness completion")
	}
	return rows, nil
}

func validateHarnessRows(rows []string, kind string) error {
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if seen[row] {
			return fmt.Errorf("duplicate harness row")
		}
		seen[row] = true
		fields := strings.Split(row, "\t")
		if len(fields) != 3 || fields[1] == "" || strings.ContainsAny(row, "\r\n") {
			return fmt.Errorf("invalid harness row fields")
		}
		if err := validateHarnessRow(fields, kind); err != nil {
			return err
		}
	}
	return nil
}

func validateHarnessRow(fields []string, kind string) error {
	switch fields[0] {
	case kind + "-embed", kind + "-workload-embed":
		if fields[2] == "" && fs.ValidPath(fields[1]) {
			return nil
		}
	case kind + "-init":
		if fields[2] == harnessInitializationHash(kind, fields[1]) {
			return nil
		}
	case kind, kind + "-workload", kind + "-workload-import":
		if fs.ValidPath(fields[1]) && validHarnessSHA256(fields[2]) {
			return nil
		}
	case kind + "-workload-entry":
		if token.IsIdentifier(fields[1]) && (fields[1] == "TestMain" || isGoTestEntrypoint(fields[1], "Benchmark")) && validHarnessSHA256(fields[2]) {
			return nil
		}
	}
	return fmt.Errorf("invalid harness row kind, identity or hash")
}

func validHarnessSHA256(value string) bool {
	hash := strings.TrimPrefix(value, "sha256:")
	decoded, err := hex.DecodeString(hash)
	return err == nil && len(decoded) == sha256.Size && value == "sha256:"+hex.EncodeToString(decoded)
}

// selectedDeclarationsSourceHash hashes only the source text of the
// selected declarations within a file, rather than the file's full
// contents, so a change confined to an unselected declaration in the same
// file (e.g. an unrelated ordinary test's body) doesn't affect the
// fingerprint. Declarations are ordered by source position for a stable
// hash regardless of map iteration order.
func selectedDeclarationsSourceHash(source []byte, fset *token.FileSet, decls []ast.Decl) string {
	ordered := append([]ast.Decl(nil), decls...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Pos() < ordered[j].Pos() })
	hash := sha256.New()
	for _, decl := range ordered {
		start := fset.Position(declHashRangeStart(decl)).Offset
		end := fset.Position(decl.End()).Offset
		if start < 0 || end > len(source) || start > end {
			continue
		}
		hash.Write(source[start:end])
		hash.Write([]byte("\n// --- decl boundary ---\n"))
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil))
}

// declHashRangeStart returns the position the hash range should start at
// for decl: its doc comment's start when present, rather than decl.Pos()
// itself. decl.Pos() begins at the declaration keyword and excludes any
// attached compiler directive (e.g. //go:noinline), which can change
// inlining, escape analysis, and therefore benchmark allocations without
// changing the declaration's own text.
func declHashRangeStart(decl ast.Decl) token.Pos {
	switch typed := decl.(type) {
	case *ast.FuncDecl:
		if typed.Doc != nil {
			return typed.Doc.Pos()
		}
	case *ast.GenDecl:
		if typed.Doc != nil {
			return typed.Doc.Pos()
		}
	}
	return decl.Pos()
}

func readFileList(stdin *os.File) ([]string, error) {
	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	files := make([]string, 0)
	for scanner.Scan() {
		if rel := strings.TrimSpace(scanner.Text()); rel != "" {
			files = append(files, filepath.ToSlash(rel))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return files, nil
}

func appendManifestLine(manifest *[]string, seen map[string]struct{}, kind, rel, hash string) {
	line := kind + "\t" + filepath.ToSlash(rel) + "\t" + hash
	if _, ok := seen[line]; ok {
		return
	}
	seen[line] = struct{}{}
	*manifest = append(*manifest, line)
}

// selectedBenchmarkHarnessFiles walks the reachability graph from roots and
// returns the selected files plus seenNames: every declared name actually
// pulled in, at the name (not whole-declaration) granularity. A root
// decl's own names are all considered seen -- the criteria that make a
// decl a root (an import, an initialized var, a benchmark/init/TestMain
// function, a method) apply to the whole declaration, not to one name
// within it -- but a decl reached only because something else referenced
// one of its names contributes just that name, not its siblings. This
// lets embeddedFilesForSelectedFile scope go:embed comments to the
// specific spec that was actually reached, rather than every spec sharing
// its enclosing declaration.
func selectedBenchmarkHarnessFiles(roots []harnessDecl, decls map[string][]harnessDecl) (map[string][]ast.Decl, map[string]struct{}) {
	selected := make(map[string][]ast.Decl)
	seenDecls := make(map[ast.Decl]struct{})
	seenNames := make(map[string]struct{})
	rootDecls := make(map[ast.Decl]struct{}, len(roots))
	for _, root := range roots {
		rootDecls[root.decl] = struct{}{}
	}
	queue := append([]harnessDecl(nil), roots...)
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if _, ok := seenDecls[current.decl]; ok {
			continue
		}
		seenDecls[current.decl] = struct{}{}
		selected[current.file] = append(selected[current.file], current.decl)
		selfDeclared := declaredNamesSet(current.decl)
		if _, isRoot := rootDecls[current.decl]; isRoot {
			for name := range selfDeclared {
				seenNames[name] = struct{}{}
			}
		}
		for name := range referencedPackageNames(current.decl) {
			if _, isOwnDeclaration := selfDeclared[name]; isOwnDeclaration {
				// referencedPackageNames walks the whole decl generically and
				// cannot tell a declaration site from a use site, so a
				// sibling in the same var/const/type group -- e.g. another
				// name in the same var(...) block -- would otherwise look
				// like this decl referencing itself.
				continue
			}
			for _, next := range decls[name] {
				seenNames[name] = struct{}{}
				if _, ok := seenDecls[next.decl]; !ok {
					queue = append(queue, next)
				}
			}
		}
	}
	return selected, seenNames
}

func declaredNamesSet(decl ast.Decl) map[string]struct{} {
	names := declaredNames(decl)
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}
	return set
}

func declaredNames(decl ast.Decl) []string {
	switch typed := decl.(type) {
	case *ast.FuncDecl:
		if typed.Name == nil {
			return nil
		}
		return []string{typed.Name.Name}
	case *ast.GenDecl:
		if !declarationTokenCanAffectBenchmark(typed.Tok) {
			return nil
		}
		names := make([]string, 0, len(typed.Specs))
		for _, spec := range typed.Specs {
			switch typedSpec := spec.(type) {
			case *ast.ValueSpec:
				for _, name := range typedSpec.Names {
					names = append(names, name.Name)
				}
			case *ast.TypeSpec:
				names = append(names, typedSpec.Name.Name)
			}
		}
		return names
	default:
		return nil
	}
}

func declarationTokenCanAffectBenchmark(tok token.Token) bool {
	return tok == token.CONST || tok == token.TYPE || tok == token.VAR
}

func rootDeclarationCanAffectBenchmark(decl ast.Decl, modInfo moduleInfo) bool {
	switch typed := decl.(type) {
	case *ast.FuncDecl:
		return rootFunctionCanAffectBenchmark(typed)
	case *ast.GenDecl:
		return rootGenDeclCanAffectBenchmark(typed, modInfo)
	default:
		return false
	}
}

func rootFunctionCanAffectBenchmark(decl *ast.FuncDecl) bool {
	if decl.Name == nil {
		return false
	}
	if decl.Recv != nil {
		return false
	}
	name := decl.Name.Name
	return name == "init" || name == "TestMain" || isGoTestEntrypoint(name, "Benchmark")
}

// methodReceiverTypeName returns the base identifier of decl's receiver
// type, or "" if decl isn't a method. Indexing a method under its receiver
// type name (alongside its own method name) lets it enter the reachability
// graph when the type itself becomes reachable -- including via implicit
// interface dispatch (e.g. fmt.Stringer), since a benchmark that constructs
// or otherwise references the concrete type already makes the type name
// reachable without needing to name the method directly. This replaces
// treating every method as an unconditional root, which pulled in any file
// declaring a method regardless of whether its receiver type was ever
// reachable from a benchmark.
func methodReceiverTypeName(decl ast.Decl) string {
	funcDecl, ok := decl.(*ast.FuncDecl)
	if !ok || funcDecl.Recv == nil || len(funcDecl.Recv.List) == 0 {
		return ""
	}
	return receiverTypeExprName(funcDecl.Recv.List[0].Type)
}

func receiverTypeExprName(expr ast.Expr) string {
	switch typed := expr.(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.StarExpr:
		return receiverTypeExprName(typed.X)
	case *ast.IndexExpr:
		return receiverTypeExprName(typed.X)
	case *ast.IndexListExpr:
		return receiverTypeExprName(typed.X)
	default:
		return ""
	}
}

// importLocalNames returns the explicit local aliases decl's import specs
// bind, so an import can enter the reachability graph the same way any
// other declaration does: by a reachable decl referencing its local name
// (e.g. a benchmark calling rng.Read after `import rng "crypto/rand"`).
//
// This is deliberately scoped to explicit aliases only, not every
// unaliased import's derived default name. An earlier version of this
// selector indexed default names too, on the theory that
// selectedDeclarationsSourceHash only hashes the reached import decl's own
// bytes, not the rest of the file, so cross-file collisions on a common
// name like "testing" would be harmless. That theory missed that the
// harness fingerprint also hashes which FILES appear in the manifest, not
// just their selected bytes: merely adding a brand-new ordinary test file
// that imports "testing" (true of nearly every _test.go file) made it a
// newly reachable file the moment any benchmark referenced "testing" --
// which is virtually always, since every benchmark takes a *testing.B.
// That turned "add an unrelated ordinary test to a package with
// benchmarks" into a guaranteed harness-fingerprint mismatch, a far more
// common and more disruptive regression than the retained-alias gap this
// mechanism exists to close. Explicit aliases don't have this problem in
// practice: they're deliberately chosen and rarely collide with an
// unrelated file's alias of the same name the way default names for
// ubiquitous stdlib packages do.
func importLocalNames(decl ast.Decl) []string {
	genDecl, ok := decl.(*ast.GenDecl)
	if !ok || genDecl.Tok != token.IMPORT {
		return nil
	}
	names := make([]string, 0, len(genDecl.Specs))
	for _, spec := range genDecl.Specs {
		importSpec, ok := spec.(*ast.ImportSpec)
		if !ok || importSpec.Name == nil {
			continue
		}
		name := importSpec.Name.Name
		if name == "_" || name == "." {
			continue
		}
		names = append(names, name)
	}
	return names
}

func rootGenDeclCanAffectBenchmark(decl *ast.GenDecl, modInfo moduleInfo) bool {
	switch decl.Tok {
	case token.IMPORT:
		return genDeclHasBenchmarkImport(decl, modInfo)
	case token.VAR:
		return genDeclHasInitializedVar(decl)
	default:
		return false
	}
}

func genDeclHasBenchmarkImport(decl *ast.GenDecl, modInfo moduleInfo) bool {
	for _, spec := range decl.Specs {
		importSpec, ok := spec.(*ast.ImportSpec)
		if ok && importCanAffectBenchmark(importSpec, modInfo) {
			return true
		}
	}
	return false
}

// importCanAffectBenchmark reports whether spec can affect benchmark setup.
// A blank import always counts (it exists purely for its init() side
// effect). A named import counts when it's tracked by the module: the
// current module itself (or one of its subpackages), or any module listed
// in go.mod's require directives, regardless of import-path shape -- Go
// modules place no format requirement on a path, so a bare, dotless name is
// a fully valid external module reference via a replace directive. Every
// other named import is standard library: it ships with the Go toolchain
// rather than being an independently versioned dependency of this repo, so
// it isn't tracked here.
func importCanAffectBenchmark(spec *ast.ImportSpec, modInfo moduleInfo) bool {
	path := importPath(spec)
	if path == "" || path == "embed" {
		return false
	}
	if spec.Name != nil && spec.Name.Name == "_" {
		return true
	}
	if _, ok := stdlibRegistrationSideEffectImports[path]; ok {
		return true
	}
	return modInfo.tracks(path)
}

// stdlibRegistrationSideEffectImports lists standard-library packages whose
// init() registers global state consumed by unrelated code -- the same
// category of side effect a blank import always counts for. Unlike a blank
// import, these are commonly imported by name because their exported API is
// also used directly (e.g. image/png via png.Decode while its init() also
// registers the "png" codec for image.Decode callers elsewhere in the same
// test binary). A named import of one of these still needs to count,
// otherwise a change confined to an ordinary test file that imports one can
// silently leave a benchmark's fingerprint unchanged even though the
// benchmark's runtime behavior changed. This is a deliberately small,
// documented allowlist of known cases rather than treating every standard
// library import as root-worthy, which would make nearly every test file a
// root (via universally-imported packages like "testing" or "fmt") and
// defeat selective fingerprinting entirely.
var stdlibRegistrationSideEffectImports = map[string]struct{}{
	"image/gif":      {},
	"image/jpeg":     {},
	"image/png":      {},
	"net/http/pprof": {},
	"expvar":         {},
	"crypto/md5":     {},
	"crypto/sha1":    {},
	"crypto/sha256":  {},
	"crypto/sha512":  {},
	"crypto/sha3":    {},
}

func importPath(spec *ast.ImportSpec) string {
	if spec == nil || spec.Path == nil {
		return ""
	}
	value, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return ""
	}
	return value
}

// moduleInfo carries the current module's own path and the set of module
// paths its go.mod declares as required, used to distinguish a tracked
// dependency (first-party or third-party, any path shape) from a standard
// library import, which is never declared in go.mod.
type moduleInfo struct {
	path     string
	required map[string]struct{}
}

func (m moduleInfo) tracks(importPath string) bool {
	if m.path != "" && (importPath == m.path || strings.HasPrefix(importPath, m.path+"/")) {
		return true
	}
	for required := range m.required {
		if importPath == required || strings.HasPrefix(importPath, required+"/") {
			return true
		}
	}
	return false
}

func loadModuleInfo(dir string) moduleInfo {
	current := filepath.Clean(dir)
	for {
		content, err := os.ReadFile(filepath.Join(current, "go.mod"))
		if err == nil {
			return parseModuleInfo(content)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return moduleInfo{required: map[string]struct{}{}}
		}
		current = parent
	}
}

func parseModuleInfo(content []byte) moduleInfo {
	info := moduleInfo{required: make(map[string]struct{})}
	inRequireBlock := false
	scanner := bufio.NewScanner(strings.NewReader(string(content)))
	for scanner.Scan() {
		trimmed := strings.TrimSpace(stripGoModLineComment(scanner.Text()))
		if trimmed == "" {
			continue
		}
		if inRequireBlock {
			if trimmed == ")" {
				inRequireBlock = false
				continue
			}
			addRequiredModulePath(info.required, trimmed)
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "module":
			if len(fields) >= 2 {
				info.path = unquoteGoModToken(fields[1])
			}
		case "require":
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "require"))
			if rest == "(" {
				inRequireBlock = true
				continue
			}
			addRequiredModulePath(info.required, rest)
		}
	}
	return info
}

func addRequiredModulePath(required map[string]struct{}, spec string) {
	fields := strings.Fields(spec)
	if len(fields) == 0 {
		return
	}
	required[unquoteGoModToken(fields[0])] = struct{}{}
}

// unquoteGoModToken unquotes a go.mod module-path token if it's quoted.
// go.mod's grammar permits a module or require directive's path to be a
// double-quoted or raw ("`"-delimited) Go string literal instead of a bare
// token; without unquoting, a quoted path (e.g. require "example.com/dep"
// v1.0.0) would never match the unquoted path an *ast.ImportSpec carries,
// so a tracked import using that form would be missed.
func unquoteGoModToken(token string) string {
	if unquoted, err := strconv.Unquote(token); err == nil {
		return unquoted
	}
	return token
}

func stripGoModLineComment(line string) string {
	if idx := strings.Index(line, "//"); idx >= 0 {
		return line[:idx]
	}
	return line
}

func genDeclHasInitializedVar(decl *ast.GenDecl) bool {
	for _, spec := range decl.Specs {
		valueSpec, ok := spec.(*ast.ValueSpec)
		if ok && len(valueSpec.Values) > 0 {
			return true
		}
	}
	return false
}

func referencedPackageNames(node ast.Node) map[string]struct{} {
	names := make(map[string]struct{})
	ast.Inspect(node, func(n ast.Node) bool {
		switch typed := n.(type) {
		case *ast.Ident:
			if typed.Name != "_" {
				names[typed.Name] = struct{}{}
			}
		case *ast.SelectorExpr:
			if typed.Sel != nil {
				names[typed.Sel.Name] = struct{}{}
			}
		}
		return true
	})
	return names
}

func isGoTestEntrypoint(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	suffix := name[len(prefix):]
	if suffix == "" {
		return true
	}
	first, _ := utf8.DecodeRuneInString(suffix)
	return !unicode.IsLower(first)
}

// embeddedFilesForSelectedFile resolves the go:embed patterns attached to
// this file's *selected* declarations only, not every //go:embed comment
// anywhere in the file. A benchmark and an ordinary test can share one
// _test.go file; fingerprinting every embed in the whole file would make an
// ordinary test's fixture, unreachable from any benchmark, invalidate the
// harness fingerprint when it changes.
func embeddedFilesForSelectedFile(dir string, file *ast.File, seenNames map[string]struct{}) ([]string, error) {
	if file == nil {
		return nil, nil
	}
	seen := make(map[string]struct{})
	files := make([]string, 0)
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.VAR {
			continue
		}
		for _, group := range embedDocCommentGroupsForSelectedSpecs(genDecl, seenNames) {
			for _, comment := range group.List {
				text := strings.TrimSpace(comment.Text)
				if !strings.HasPrefix(text, "//go:embed") {
					continue
				}
				patterns, err := parseEmbedPatterns(strings.TrimSpace(strings.TrimPrefix(text, "//go:embed")))
				if err != nil {
					return nil, err
				}
				for _, pattern := range patterns {
					matches, err := resolveEmbedPattern(dir, pattern)
					if err != nil {
						return nil, err
					}
					for _, match := range matches {
						if _, ok := seen[match]; ok {
							continue
						}
						seen[match] = struct{}{}
						files = append(files, match)
					}
				}
			}
		}
	}
	sort.Strings(files)
	return files, nil
}

// embedDocCommentGroupsForSelectedSpecs returns the doc comment for each of
// decl's specs whose own declared name was actually reached (present in
// seenNames), covering both a single ungrouped var declaration (Go attaches
// its doc comment to the GenDecl itself, not the lone ValueSpec) and a
// grouped var block (Go attaches each spec's own doc comment to that
// ValueSpec directly). Scoping by spec, not by whether the whole decl was
// selected, matters specifically for a grouped block: a benchmark
// referencing only one of several embed vars in the same var(...) group
// must not pull in the other vars' embed fixtures too.
func embedDocCommentGroupsForSelectedSpecs(decl *ast.GenDecl, seenNames map[string]struct{}) []*ast.CommentGroup {
	groups := make([]*ast.CommentGroup, 0, len(decl.Specs))
	for _, spec := range decl.Specs {
		valueSpec, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		doc := valueSpec.Doc
		if doc == nil && len(decl.Specs) == 1 {
			doc = decl.Doc
		}
		if doc == nil || !valueSpecNameIsSeen(valueSpec, seenNames) {
			continue
		}
		groups = append(groups, doc)
	}
	return groups
}

func valueSpecNameIsSeen(spec *ast.ValueSpec, seenNames map[string]struct{}) bool {
	for _, name := range spec.Names {
		if _, ok := seenNames[name.Name]; ok {
			return true
		}
	}
	return false
}

func parseEmbedPatterns(text string) ([]string, error) {
	patterns := make([]string, 0)
	for {
		text = strings.TrimLeftFunc(text, unicode.IsSpace)
		if text == "" {
			return patterns, nil
		}
		switch text[0] {
		case '`':
			end := strings.IndexByte(text[1:], '`')
			if end < 0 {
				return nil, fmt.Errorf("unterminated raw string literal in go:embed directive")
			}
			lit := text[:end+2]
			value, err := strconv.Unquote(lit)
			if err != nil {
				return nil, err
			}
			patterns = append(patterns, value)
			text = text[end+2:]
		case '"':
			end := 1
			escaped := false
			for end < len(text) {
				ch := text[end]
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == '"' {
					break
				}
				end++
			}
			if end >= len(text) {
				return nil, fmt.Errorf("unterminated string literal in go:embed directive")
			}
			lit := text[:end+1]
			value, err := strconv.Unquote(lit)
			if err != nil {
				return nil, err
			}
			patterns = append(patterns, value)
			text = text[end+1:]
		default:
			end := strings.IndexFunc(text, unicode.IsSpace)
			if end < 0 {
				patterns = append(patterns, text)
				text = ""
			} else {
				patterns = append(patterns, text[:end])
				text = text[end:]
			}
		}
	}
}

func resolveEmbedPattern(dir, pattern string) ([]string, error) {
	includeHidden := false
	if strings.HasPrefix(pattern, "all:") {
		includeHidden = true
		pattern = strings.TrimPrefix(pattern, "all:")
	}
	pattern = filepath.ToSlash(pattern)
	if pattern == "" {
		return nil, fmt.Errorf("empty go:embed pattern")
	}
	if hasPathMeta(pattern) {
		return resolveEmbedGlob(dir, pattern, includeHidden)
	}
	abs := filepath.Join(dir, filepath.FromSlash(pattern))
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return embeddedFilesUnderDir(dir, abs, includeHidden)
	}
	if info.Mode().IsRegular() {
		return []string{filepath.ToSlash(pattern)}, nil
	}
	return nil, nil
}

func resolveEmbedGlob(dir, pattern string, includeHidden bool) ([]string, error) {
	files := make([]string, 0)
	err := filepath.WalkDir(dir, func(abs string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if abs == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, abs)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		matched, err := path.Match(pattern, rel)
		if err != nil {
			return err
		}
		if !matched {
			return nil
		}
		if entry.IsDir() {
			nested, err := embeddedFilesUnderDir(dir, abs, includeHidden)
			if err != nil {
				return err
			}
			files = append(files, nested...)
			return filepath.SkipDir
		}
		if entry.Type().IsRegular() {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return uniqueStrings(files), nil
}

func embeddedFilesUnderDir(root, dir string, includeHidden bool) ([]string, error) {
	files := make([]string, 0)
	err := filepath.WalkDir(dir, func(abs string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if abs != dir && !includeHidden && hiddenEmbedName(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func hasPathMeta(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[")
}

func hiddenEmbedName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

func uniqueStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := values[:0]
	var last string
	for i, value := range values {
		if i > 0 && value == last {
			continue
		}
		out = append(out, value)
		last = value
	}
	return out
}
GOEOF
if ! GOFLAGS=-buildvcs=false run_validated_go "benchmark harness selector build" build -trimpath -o "$benchmark_harness_selector_bin" "$benchmark_harness_selector_src"; then
	fail_invalid_memory_gate "benchmark harness selector could not be built.";
fi;
echo "Running memory benchmark delta against $base_ref.";
: > "$base_output_tmp";
: > "$head_output_tmp";
: > "$bench_definitions_tmp";
printf "Memory benchmark GO_BIN: %s\nMemory benchmark Go toolchain: %s\n" "$go_bin_path" "$expected_go_version" >> "$base_output_tmp";
printf "Memory benchmark GO_BIN: %s\nMemory benchmark Go toolchain: %s\n" "$go_bin_path" "$expected_go_version" >> "$head_output_tmp";
if [ -z "$MEMORY_BENCH_PACKAGES" ]; then
	fail_invalid_memory_gate "configured MEMORY_BENCH_PACKAGES must not be empty.";
fi;
set --;
for bench_package_target in $MEMORY_BENCH_PACKAGES; do
	set -- "$@" "$bench_package_target";
done;
if ! GOFLAGS=-buildvcs=false run_validated_go "head benchmark package resolution" list "$@" > "$bench_packages_tmp" 2>&1; then
	cat "$bench_packages_tmp";
	fail_invalid_memory_gate "head benchmark package targets could not be resolved.";
fi;
LC_ALL=C sort -u -o "$bench_packages_tmp" "$bench_packages_tmp";
while IFS= read -r bench_pkg; do
	[ -n "$bench_pkg" ] || continue;
	pkg_bench_tmp=$(mktemp);
	pkg_names_tmp=$(mktemp);
	if ! GOFLAGS=-buildvcs=false run_validated_go_test "head benchmark discovery for '$bench_pkg'" -run '^$' -list '^Benchmark' "$bench_pkg" > "$pkg_bench_tmp" 2>&1; then
		cat "$pkg_bench_tmp";
		rm -f "$pkg_bench_tmp" "$pkg_names_tmp";
		fail_invalid_memory_gate "head benchmark definition could not be resolved from package '$bench_pkg'.";
	fi;
	awk '/^Benchmark/ { print $1 }' "$pkg_bench_tmp" | LC_ALL=C sort -u > "$pkg_names_tmp";
	if [ ! -s "$pkg_names_tmp" ]; then
		rm -f "$pkg_bench_tmp" "$pkg_names_tmp";
		fail_invalid_memory_gate "configured head benchmark package target '$bench_pkg' resolved zero selected benchmarks.";
	fi;
	bench_selection=$(awk 'BEGIN { separator = "^(" } { printf "%s%s", separator, $1; separator = "|" } END { print ")$" }' "$pkg_names_tmp");
	if ! fingerprints=$(benchmark_harness_fingerprint "$bench_pkg" "$bench_selection"); then
		rm -f "$pkg_bench_tmp" "$pkg_names_tmp";
		fail_invalid_memory_gate "head benchmark harness fingerprint could not be resolved from package '$bench_pkg'.";
	fi;
	printf "%s\t%s\t%s\n" "$bench_pkg" "$bench_selection" "$fingerprints" >> "$bench_definitions_tmp";
	rm -f "$pkg_bench_tmp" "$pkg_names_tmp";
done < "$bench_packages_tmp";
LC_ALL=C sort -u "$bench_definitions_tmp" -o "$bench_definitions_tmp";
echo "Resolved head benchmark definitions:";
while IFS=$(printf '\t') read -r bench_pkg bench_selection harness_fingerprint workload_fingerprint; do
	definition_metadata=$(format_benchmark_definition "$bench_pkg" "$bench_selection" "$harness_fingerprint");
	printf "  %s\n" "$definition_metadata";
done < "$bench_definitions_tmp";
if ! (unset GIT_INDEX_FILE; git worktree add --detach "$base_tree" "$base_commit" >/dev/null); then
	fail_invalid_memory_gate "base benchmark revision '$base_commit' could not be prepared.";
fi;
: > "$bench_dir/base-definitions.tsv";
init_evidence_dir="";
if [ -n "$MEMORY_BENCH_INIT_EVIDENCE_DIR" ] && {
	! mkdir -p "$MEMORY_BENCH_INIT_EVIDENCE_DIR" ||
	! init_evidence_dir=$(cd "$MEMORY_BENCH_INIT_EVIDENCE_DIR" && pwd -P);
}; then
	fail_invalid_memory_gate "benchmark initialization evidence directory could not be prepared.";
fi;
while IFS=$(printf '\t') read -r bench_pkg bench_selection harness_fingerprint workload_fingerprint; do
	if ! base_fingerprints=$(cd "$base_tree" && benchmark_harness_fingerprint "$bench_pkg" "$bench_selection"); then
		fail_invalid_memory_gate "base benchmark harness fingerprint could not be resolved for package '$bench_pkg'.";
	fi;
	base_harness_fingerprint=$(printf '%s\n' "$base_fingerprints" | cut -f 1);
	base_workload_fingerprint=$(printf '%s\n' "$base_fingerprints" | cut -f 2);
	printf 'Benchmark workload evidence: package=%s selection=%s base=%s head=%s\n' "$bench_pkg" "$bench_selection" "$base_workload_fingerprint" "$workload_fingerprint";
	move_plan_available=0;
	if [ "$base_harness_fingerprint" != "$harness_fingerprint" ] &&
		[ "$base_workload_fingerprint" = "$workload_fingerprint" ] && load_benchmark_move_plan; then
		move_plan_available=1;
	fi;
	if { [ -n "$init_evidence_dir" ] || [ "$move_plan_available" = 1 ]; } && {
		! write_benchmark_initialization_inventory head "$bench_pkg" "$bench_selection" ||
		! (cd "$base_tree" && write_benchmark_initialization_inventory base "$bench_pkg" "$bench_selection");
	}; then
		fail_invalid_memory_gate "ordered benchmark initialization evidence could not be resolved for package '$bench_pkg'.";
	fi;
	if [ -n "$init_evidence_dir" ]; then
		base_inventory="$bench_dir/base-$base_commit-$init_key.json";
		if ! "$benchmark_harness_selector_bin" init-delta "$base_inventory" "$init_destination" "$base_commit" "$init_revision" > "$bench_dir/initialization-delta.json" ||
			! cp "$base_inventory" "$init_destination" "$init_evidence_dir/" ||
			! cp "$bench_dir/initialization-delta.json" "$init_evidence_dir/delta-$base_commit-$init_revision-$init_key.json"; then
			fail_invalid_memory_gate "ordered benchmark initialization evidence could not be saved for package '$bench_pkg'.";
		fi;
	fi;
	printf '%s\t%s\t%s\n' "$bench_pkg" "$bench_selection" "$base_harness_fingerprint" >> "$bench_dir/base-definitions.tsv";
	if [ "$move_plan_available" = 1 ]; then
		verify_benchmark_move || fail_invalid_memory_gate "protected benchmark move for package '$bench_pkg' could not be verified.";
		continue;
	fi;
	if [ "$base_harness_fingerprint" != "$harness_fingerprint" ]; then
		if [ "$MEMORY_BENCH_ENFORCE" = "0" ]; then
			report_harness_change_requires_approval "base benchmark definition for package '$bench_pkg' does not match the resolved head harness fingerprint.";
		fi;
		fail_invalid_memory_gate "base benchmark definition for package '$bench_pkg' does not match the resolved head harness fingerprint.";
	fi;
done < "$bench_definitions_tmp";
while IFS=$(printf '\t') read -r bench_pkg bench_selection harness_fingerprint; do
	definition_metadata=$(format_benchmark_definition "$bench_pkg" "$bench_selection" "$harness_fingerprint");
	printf "Applied base benchmark definition: %s\n" "$definition_metadata";
	printf "Applied base benchmark definition: %s\n" "$definition_metadata" >> "$base_output_tmp";
	bench_run_output_tmp=$(mktemp);
	if ! (cd "$base_tree" && GOFLAGS=-buildvcs=false run_validated_go_test "base benchmark execution for '$bench_pkg'" -run '^$' -bench "$bench_selection" -benchmem -count="$BENCH_COUNT" -benchtime="$BENCH_TIME" "$bench_pkg") > "$bench_run_output_tmp" 2>&1; then
		cat "$bench_run_output_tmp";
		rm -f "$bench_run_output_tmp";
		fail_invalid_memory_gate "base benchmark definition for package '$bench_pkg' with selection '$bench_selection' could not be applied unchanged.";
	fi;
	cat "$bench_run_output_tmp";
	cat "$bench_run_output_tmp" >> "$base_output_tmp";
	rm -f "$bench_run_output_tmp";
done < "$bench_dir/base-definitions.tsv";
cp "$base_output_tmp" "$BENCH_BASE_OUTPUT";
while IFS=$(printf '\t') read -r bench_pkg bench_selection harness_fingerprint workload_fingerprint; do
	definition_metadata=$(format_benchmark_definition "$bench_pkg" "$bench_selection" "$harness_fingerprint");
	printf "Applied head benchmark definition: %s\n" "$definition_metadata";
	printf "Applied head benchmark definition: %s\n" "$definition_metadata" >> "$head_output_tmp";
	bench_run_output_tmp=$(mktemp);
	if ! GOFLAGS=-buildvcs=false run_validated_go_test "head benchmark execution for '$bench_pkg'" -run '^$' -bench "$bench_selection" -benchmem -count="$BENCH_COUNT" -benchtime="$BENCH_TIME" "$bench_pkg" > "$bench_run_output_tmp" 2>&1; then
		cat "$bench_run_output_tmp";
		rm -f "$bench_run_output_tmp";
		fail_invalid_memory_gate "head benchmark definition for package '$bench_pkg' with selection '$bench_selection' could not be applied unchanged.";
	fi;
	cat "$bench_run_output_tmp";
	cat "$bench_run_output_tmp" >> "$head_output_tmp";
	rm -f "$bench_run_output_tmp";
done < "$bench_definitions_tmp";
cp "$head_output_tmp" "$BENCH_HEAD_OUTPUT";
benchdelta_bin="$bench_dir/benchdelta";
if ! GOFLAGS=-buildvcs=false run_validated_go "benchdelta helper build" build -o "$benchdelta_bin" ./tools/benchdelta; then
	fail_invalid_memory_gate "benchdelta helper could not be built.";
fi;
set +e;
"$benchdelta_bin" -base "$BENCH_BASE_OUTPUT" -head "$BENCH_HEAD_OUTPUT" -max-bytes-pct "$MEMORY_BENCH_MAX_BYTES_PCT" -max-allocs-pct "$MEMORY_BENCH_MAX_ALLOCS_PCT" -summary-out "$MEMORY_BENCH_SUMMARY";
status=$?;
set -e;
if [ -f "$bench_dir/move-summary.md" ]; then
	cat "$bench_dir/move-summary.md" >> "$MEMORY_BENCH_SUMMARY" || fail_invalid_memory_gate "benchmark move evidence could not be attached to the summary.";
fi;
write_memory_bench_status "$status";
if [ "$MEMORY_BENCH_ENFORCE" = "0" ] && [ "$status" -eq 1 ]; then
	exit 0;
fi;
exit "$status"
