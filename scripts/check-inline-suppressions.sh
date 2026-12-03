#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

requested_base_ref="${SUPPRESSION_BASE:-origin/main}"
marker_no_prefix="no"
marker_ts_prefix="ts"
marker_eslint_prefix="eslint"
marker_coverage_prefix="coverage"
# Build marker names from pieces so this gate does not match its own source.
marker_names="(@?(${marker_no_prefix}(sec|sonar|lint|qa)|${marker_eslint_prefix}-disable(-next-line|-line)?|${marker_ts_prefix}-(ignore|expect-error)|pragma:[[:space:]]*${marker_no_prefix}[[:space:]]+cover|${marker_coverage_prefix}:[[:space:]]*ignore))"
# Python/Ruby/YAML/shell only ever treat "#" as a comment delimiter, so "//"
# in e.g. Python's `value = numerator // noqa` is floor division, not a
# comment -- matching it there would reject valid code for missing
# suppression metadata it was never meant to carry. Mirrors
# HASH_ONLY_EXTENSIONS/SLASH_STYLE_EXTENSIONS in the trusted JS tracker; PHP
# and any other extension not covered by either set keep recognizing every
# prefix, since PHP alone among the covered languages supports both styles.
marker_start_pattern_hash="#[[:space:]]*${marker_names}"
marker_start_pattern_slash="(//|/[*]+)[[:space:]]*${marker_names}"
marker_start_pattern_all="(//|/[*]+|#)[[:space:]]*${marker_names}"
go_marker_pattern="^(//|/[*]+)[[:space:]]*${marker_names}([^[:alnum:]_-]|$)"
# Used to locate the marker's start within content that already matched one
# of the language-specific patterns above, so the broadest pattern is safe
# here regardless of the source language.
marker_start_pattern="$marker_start_pattern_all"
# A "//"/"/*" comment delimiter needs no preceding whitespace in any of the
# covered languages -- a marker immediately following code with no space in
# between is still a valid suppression -- so requiring it would miss such
# lines entirely. Excluding ":" keeps a URL scheme (http://nolint...) from
# matching; everything else is a valid preceding position. Whether the
# comment delimiter falls inside a string literal is handled separately by
# mask_quoted_regions below (mirroring the trusted tracker's
# isInsideQuotedRegion), which tracks quote state rather than only the
# single preceding character -- checking only that character misses a
# marker preceded by ordinary text inside an otherwise-open string, such as
# `"Use //nolint to suppress"`.
#
# "#" does not follow one universal rule even among hash-only languages:
# Python and Ruby start a comment with "#" anywhere outside a string, just
# like "//" does in slash-style languages, but YAML requires "#" to be
# separated from the preceding scalar by whitespace (or start the line),
# and shell treats it as a comment at a shell word boundary. Mirrors
# STRICT_HASH_BOUNDARY_EXTENSIONS/isCommentBoundary in the trusted tracker.
marker_pattern_hash_yaml="(^|[[:space:]])(${marker_start_pattern_hash})([^[:alnum:]_-]|$)"
marker_pattern_hash_shell="(^|[[:space:];|&()])(${marker_start_pattern_hash})([^[:alnum:]_-]|$)"
marker_pattern_hash_lenient="(^|[^:])(${marker_start_pattern_hash})([^[:alnum:]_-]|$)"
marker_pattern_slash="(^|[^:])(${marker_start_pattern_slash})([^[:alnum:]_-]|$)"
# PHP (and any other extension covered by neither set) keeps the original
# lenient boundary for "#" too: unlike YAML/shell, PHP's "#" needs no
# free-standing rule.
marker_pattern_all="(^|[^:])(${marker_start_pattern_all})([^[:alnum:]_-]|$)"
source_file_pattern="(^\\.githooks/|.*\\.(go|sh|bash|zsh|ksh|py|rb|php|js|jsx|cjs|mjs|ts|tsx|java|kt|kts|swift|rs|c|cc|cpp|cxx|h|hpp|hh|cs|ya?ml)$)"
# Same extension classification as STRICT_HASH_BOUNDARY_EXTENSIONS/
# SLASH_STYLE_EXTENSIONS in the trusted JS tracker. Python/Ruby are
# hash-only for prefix-set purposes but use the lenient boundary, so they
# fall through to marker_pattern_all's shape (not selected by either
# pattern below); see the active_pattern selection where they route to
# marker_pattern_hash_lenient explicitly.
yaml_file_pattern="\\.(ya?ml)$"
shell_file_pattern="\\.(bash|ksh|sh|zsh)$"
lenient_hash_file_pattern="\\.(py|rb)$"
slash_style_file_pattern="\\.(c|cc|cjs|cpp|cs|cxx|go|h|hh|hpp|java|js|jsx|kt|kts|mjs|rs|swift|ts|tsx)$"
diff_scope=""
diff_mode=""
gh_bin="${GH_BIN:-gh}"
tracking_mode="${SUPPRESSION_TRACKING_MODE:-detect}"
tracking_output="${SUPPRESSION_TRACKING_OUTPUT:-}"
source_sha="${GITHUB_SHA:-}"
tmp_matches=""
tmp_diff=""
tmp_bundle=""
validation_output=""

cleanup() {
	local status=$?
	rm -f -- "$tmp_matches" "$tmp_diff" "$tmp_bundle" "$validation_output"
	if [[ "$status" -ne 0 && -n "$tracking_output" ]]; then
		rm -f -- "$tracking_output"
	fi
	return "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [[ -n "$tracking_output" ]]; then
	# A failed or incomplete scan must never reuse evidence from an earlier run.
	rm -f -- "$tracking_output"
	if [[ "$tracking_mode" != "detect" && "$tracking_mode" != "track" ]]; then
		echo "Unsupported SUPPRESSION_TRACKING_MODE '$tracking_mode'; expected 'detect' or 'track'." >&2
		exit 1
	fi
fi

create_temp_file() {
	local temp_file=""

	if temp_file="$(mktemp "${TMPDIR:-/tmp}/inline-suppressions.XXXXXX" 2>/dev/null)"; then
		printf '%s\n' "$temp_file"
		return 0
	fi
	if temp_file="$(mktemp -t inline-suppressions 2>/dev/null)"; then
		printf '%s\n' "$temp_file"
		return 0
	fi

	echo "unable to create temporary file for suppression check" >&2
	return 1
}

trim_value() {
	local value="$1"
	value="${value#"${value%%[![:space:]]*}"}"
	value="${value%"${value##*[![:space:]]}"}"
	printf '%s\n' "$value"
}

extract_metadata_field() {
	local content="$1"
	local value=""
	local scope="$content"
	local marker_match

	marker_match="$(printf '%s' "$content" | grep -oE "${marker_start_pattern}.*" | head -n1 || true)"
	if [[ -n "$marker_match" ]]; then
		scope="$marker_match"
	fi

	if [[ "$scope" =~ (^|[[:space:];,])($2)[[:space:]]*[:=][[:space:]]*([^;]+) ]]; then
		value="$(trim_value "${BASH_REMATCH[3]}")"
	fi
	printf '%s\n' "$value"
}

fingerprint_for_match() {
	local file="$1"
	local content="$2"

	printf '%s\n%s' "$file" "$content" | shasum -a 256 | awk '{ print $1 }'
}

fingerprint_for_occurrence() {
	local file="$1"
	local content="$2"
	local occurrence="$3"

	if [[ "$occurrence" -le 1 ]]; then
		fingerprint_for_match "$file" "$content"
		return
	fi
	printf '%s\n%s\noccurrence:%s' "$file" "$content" "$occurrence" | shasum -a 256 | awk '{ print $1 }'
}

read_full_file_content() {
	local file="$1"

	# The complete file at its current (target-side) state, not just the
	# lines visible in this diff: the trusted tracker (which sees GitHub's
	# default context lines) and this zero-context diff must agree on
	# exactly the same content, both for occurrence counting and for
	# seeding a hunk's starting quote state from content the diff's own
	# context window never reveals.
	#
	# For pull_request CI runs, actions/checkout's default behavior checks
	# out the synthetic PR merge commit (base + head merged), not the PR's
	# own head tree. If the base branch independently added an identical
	# suppression after this PR was opened, this working tree would see
	# both copies while the trusted tracker (which reads pull.head.sha via
	# the API) sees only the PR's own, producing a different ordinal. When
	# HEAD is such a merge commit (exactly two parents), read the second
	# parent's tree -- the PR's own head -- instead of the working tree.
	#
	# Gated on actually being a pull_request CI run: an ordinary local
	# merge commit (e.g. merging an updated main into a topic branch) is
	# also two-parent, but its second parent is the merged-in branch, not
	# "this change's own head" -- treating it the same way would read the
	# wrong tree, or fail outright for a topic-only file that doesn't
	# exist on that other side.
	if [[ "$diff_mode" == "branch" ]]; then
		git show "${diff_target}:${file}" 2>/dev/null
	elif [[ "$diff_mode" == "staged" ]]; then
		# When the diff being checked is `git diff --cached`, the file being
		# scanned is the index's content, not the working tree's. If the
		# working tree was subsequently edited (partial staging) or the file
		# was deleted after staging, reading the working tree here would
		# compute the occurrence ordinal against different content than what
		# is actually staged, desyncing the fingerprint from the trusted
		# tracker's (which reads the equivalent committed/staged state).
		git show ":${file}" 2>/dev/null
	else
		cat -- "$file" 2>/dev/null
	fi
}

occurrence_in_file() {
	local file="$1"
	local target_line="$2"
	local target_content="$3"

	# Derive the occurrence ordinal from the complete file at its current
	# (target-side) state rather than only lines visible in this diff: the
	# trusted tracker (which sees GitHub's default context lines) and this
	# zero-context diff must agree on the exact same fingerprint for a given
	# suppression, and only counting from the full file is diff-shape
	# independent.
	read_full_file_content "$file" | awk -v target_line="$target_line" -v target_content="$target_content" '
		# Exiting once NR exceeds target_line closes this pipe read end
		# before the producer (cat/git show) has finished writing a large
		# file; with `set -o pipefail` above, the resulting SIGPIPE makes
		# the producer exit 141 and fails this whole pipeline even though
		# the count itself is already correct. Keep consuming to EOF.
		{ line = $0; sub(/\r$/, "", line) }
		NR <= target_line && line == target_content { count++ }
		END { print count + 0 }
	'
}

source_url_for_match() {
	local file="$1"
	local line="$2"
	local repo="${SUPPRESSION_GITHUB_REPOSITORY:-${GITHUB_REPOSITORY:-}}"
	local server="${GITHUB_SERVER_URL:-https://github.com}"
	local sha="$source_sha"

	if [[ -n "$repo" && -n "$sha" ]]; then
		printf '%s/%s/blob/%s/%s#L%s\n' "$server" "$repo" "$sha" "$file" "$line"
		return 0
	fi

	printf '%s:%s\n' "$file" "$line"
}

write_tracking_body() {
	local body_file="$1"
	local file="$2"
	local line="$3"
	local content="$4"
	local rationale="$5"
	local owner="$6"
	local removal_condition="$7"
	local fingerprint="$8"
	local location_url

	location_url="$(source_url_for_match "$file" "$line")"
	{
		printf '<!-- lopper-inline-suppression:%s -->\n\n' "$fingerprint"
		printf '## Inline analysis suppression tracking\n\n'
		printf '%s\n' "- Location: \`${file}:${line}\`"
		printf '%s\n' "- Source: ${location_url}"
		printf '%s\n' "- Rationale: ${rationale}"
		printf '%s\n' "- Owner: ${owner}"
		printf '%s\n\n' "- Removal condition: ${removal_condition}"
		printf 'Source line:\n\n'
		printf '```text\n'
		printf '%s\n' "$content"
		printf '```\n'
	} >"$body_file"
}

gh_issue_list() {
	local repo="$1"
	local fingerprint="$2"
	local creator="github-actions[bot]"
	if [[ "${CI:-}" != "true" && "${GITHUB_ACTIONS:-}" != "true" ]]; then
		local host
		if [[ -n "$repo" ]]; then
			host="$("$gh_bin" repo view "$repo" --json url --jq '.url | split("/")[2]')" || return 1
		else
			host="$("$gh_bin" repo view --json url --jq '.url | split("/")[2]')" || return 1
		fi
		[[ -n "$host" ]] || return 1
		creator="$("$gh_bin" api user --hostname "$host" --jq .login)" || return 1
		# Only use the authenticated account, never caller-supplied issue authors.
		[[ "$creator" =~ ^[a-zA-Z0-9][a-zA-Z0-9_-]*$ ]] || return 1
	fi
	# Fingerprints are SHA-256 hex digests, so this marker is safe to inline into the jq string literal below.
	local marker="<!-- lopper-inline-suppression:${fingerprint} -->"
	local jq_filter="[.[] | select(.author.login == \"${creator}\" and (.body // \"\" | contains(\"${marker}\")))][0].number"

	if [[ -n "$repo" ]]; then
		"$gh_bin" issue list --repo "$repo" --state open --search "lopper-inline-suppression:${fingerprint} author:${creator}" --json number,author,body --jq "$jq_filter"
		return
	fi
	"$gh_bin" issue list --state open --search "lopper-inline-suppression:${fingerprint} author:${creator}" --json number,author,body --jq "$jq_filter"
}

gh_issue_comment() {
	local repo="$1"
	local issue_number="$2"
	local body_file="$3"

	if [[ -n "$repo" ]]; then
		"$gh_bin" issue comment "$issue_number" --repo "$repo" --body-file "$body_file"
		return
	fi
	"$gh_bin" issue comment "$issue_number" --body-file "$body_file"
}

gh_issue_create() {
	local repo="$1"
	local title="$2"
	local body_file="$3"

	if [[ -n "$repo" ]]; then
		"$gh_bin" issue create --repo "$repo" --title "$title" --body-file "$body_file"
		return
	fi
	"$gh_bin" issue create --title "$title" --body-file "$body_file"
}

ensure_tracking_issue() {
	local file="$1"
	local line="$2"
	local content="$3"
	local occurrence="${4:-1}"
	local rationale
	local owner
	local removal_condition
	local fingerprint
	local body_file
	local title
	local existing_issue
	local created_issue
	local repo="${SUPPRESSION_GITHUB_REPOSITORY:-${GITHUB_REPOSITORY:-}}"

	rationale="$(extract_metadata_field "$content" "rationale|reason")"
	owner="$(extract_metadata_field "$content" "owner")"
	removal_condition="$(extract_metadata_field "$content" "remove-when|removal-condition|removal")"

	if [[ -z "$rationale" || -z "$owner" || -z "$removal_condition" ]]; then
		echo "Missing inline suppression tracking metadata for ${file}:${line}." >&2
		echo "$content" >&2
		echo "Add same-line metadata: rationale=<why this exception is needed>; owner=<GitHub handle or team>; remove-when=<specific removal condition>." >&2
		return 1
	fi

	if ! command -v "$gh_bin" >/dev/null 2>&1; then
		echo "Unable to track inline suppression ${file}:${line}: GitHub CLI '$gh_bin' was not found." >&2
		echo "Install gh or set GH_BIN; CI must provide GH_TOKEN/GITHUB_TOKEN with issues:write." >&2
		return 1
	fi

	fingerprint="$(fingerprint_for_occurrence "$file" "$content" "$occurrence")"
	body_file="$(create_temp_file)"
	write_tracking_body "$body_file" "$file" "$line" "$content" "$rationale" "$owner" "$removal_condition" "$fingerprint"
	title="ci: track inline suppression in ${file}:${line}"

	existing_issue="$(gh_issue_list "$repo" "$fingerprint" 2>/dev/null)" || {
		rm -f "$body_file"
		echo "Unable to search GitHub tracking issues for ${file}:${line}." >&2
		echo "Ensure gh is authenticated and CI grants issues:write; new inline suppressions fail closed when tracking cannot be verified." >&2
		return 1
	}

	if [[ -n "$existing_issue" ]]; then
		gh_issue_comment "$repo" "$existing_issue" "$body_file" >/dev/null || {
			rm -f "$body_file"
			echo "Unable to update GitHub tracking issue #${existing_issue} for ${file}:${line}." >&2
			echo "Ensure gh is authenticated and CI grants issues:write; new inline suppressions fail closed when tracking cannot be updated." >&2
			return 1
		}
		rm -f "$body_file"
		echo "Updated GitHub tracking issue #${existing_issue} for inline suppression ${file}:${line}."
		return 0
	fi

	created_issue="$(gh_issue_create "$repo" "$title" "$body_file" 2>/dev/null)" || {
		rm -f "$body_file"
		echo "Unable to create GitHub tracking issue for inline suppression ${file}:${line}." >&2
		echo "Ensure gh is authenticated and CI grants issues:write; new inline suppressions fail closed when tracking cannot be created." >&2
		return 1
	}

	rm -f "$body_file"
	echo "Opened GitHub tracking issue for inline suppression ${file}:${line}: ${created_issue}"
	return 0
}

json_escape() {
	local value="$1"
	value="${value//\\/\\\\}"
	value="${value//\"/\\\"}"
	value="${value//$'\t'/\\t}"
	value="${value//$'\r'/\\r}"
	value="${value//$'\n'/\\n}"
	printf '%s' "$value"
}

write_tracking_records() (
	local output_file="$1"
	local records_file="$2"
	local output_dir
	local tmp_output
	local first=1
	local file
	local line
	local content
	local rationale
	local owner
	local removal_condition
	local fingerprint
	local location_url
	local occurrence

	output_dir="$(dirname "$output_file")"
	mkdir -p "$output_dir"
	# Keep the temporary file on the destination filesystem so publication is
	# one atomic rename, including when TMPDIR is on a different mount.
	tmp_output="$(mktemp "$output_dir/.inline-suppressions.XXXXXX")"
	trap 'rm -f -- "$tmp_output"' EXIT

	{
		printf '{\n'
		printf '  "schema": "lopper-inline-suppressions-v1",\n'
		printf '  "suppressions": [\n'
	} >"$tmp_output"

	while IFS= read -r -d '' file && IFS= read -r -d '' line && IFS= read -r -d '' content; do
		rationale="$(extract_metadata_field "$content" "rationale|reason")"
		owner="$(extract_metadata_field "$content" "owner")"
		removal_condition="$(extract_metadata_field "$content" "remove-when|removal-condition|removal")"

		if [[ -z "$rationale" || -z "$owner" || -z "$removal_condition" ]]; then
			rm -f "$tmp_output"
			echo "Missing inline suppression tracking metadata for ${file}:${line}." >&2
			echo "$content" >&2
			echo "Add same-line metadata: rationale=<why this exception is needed>; owner=<GitHub handle or team>; remove-when=<specific removal condition>." >&2
			return 1
		fi

		occurrence="$(occurrence_in_file "$file" "$line" "$content")"
		fingerprint="$(fingerprint_for_occurrence "$file" "$content" "$occurrence")"
		location_url="$(source_url_for_match "$file" "$line")"

		if [[ "$first" -eq 0 ]]; then
			printf ',\n' >>"$tmp_output"
		fi
		first=0
		{
			printf '    {\n'
			printf '      "fingerprint": "%s",\n' "$(json_escape "$fingerprint")"
			printf '      "file": "%s",\n' "$(json_escape "$file")"
			printf '      "line": %s,\n' "$line"
			printf '      "source": "%s",\n' "$(json_escape "$location_url")"
			printf '      "content": "%s",\n' "$(json_escape "$content")"
			printf '      "rationale": "%s",\n' "$(json_escape "$rationale")"
			printf '      "owner": "%s",\n' "$(json_escape "$owner")"
			printf '      "remove_when": "%s"\n' "$(json_escape "$removal_condition")"
			printf '    }'
		} >>"$tmp_output"
	done <"$records_file"

	{
		printf '\n'
		printf '  ]\n'
		printf '}\n'
	} >>"$tmp_output"

	mv -- "$tmp_output" "$output_file"
)

track_records_with_gh() {
	local records_file="$1"
	local file
	local line
	local content
	local occurrence

	while IFS= read -r -d '' file && IFS= read -r -d '' line && IFS= read -r -d '' content; do
		occurrence="$(occurrence_in_file "$file" "$line" "$content")"
		if ! ensure_tracking_issue "$file" "$line" "$content" "$occurrence"; then
			return 1
		fi
	done <"$records_file"
}

if ! git diff --cached --quiet --exit-code -- .; then
	diff_scope="staged changes"
	diff_mode="staged"
	# core.quotePath=false stops git from C-style-quoting/escaping non-ASCII
	# path bytes in the "+++ b/<path>" header; the awk parser below only
	# strips a plain trailing tab, so a quoted/escaped path wouldn't match
	# it at all and the file's suppressions would go undetected.
	diff_args=(git -c core.quotePath=false diff --cached --unified=0 --no-color --diff-filter=AMR --relative --)
elif ! git diff --quiet --exit-code -- .; then
	diff_scope="working tree changes"
	diff_mode="worktree"
	diff_args=(git -c core.quotePath=false diff --unified=0 --no-color --diff-filter=AMR --relative --)
else
	diff_target="HEAD"
	if [[ "${GITHUB_EVENT_NAME:-}" == "pull_request" && -n "${PR_HEAD_SHA:-}" ]]; then
		current_head_sha="$(git rev-parse --verify HEAD)"
		second_parent_sha="$(git rev-parse --verify -q HEAD^2 2>/dev/null || true)"
		# A pull_request checkout normally points at GitHub's synthetic merge
		# commit. Only use its second parent when that exact commit is the PR's
		# advertised head; topic branches can themselves contain a merge commit.
		# Keep source links bound to the same PR-head tree used for the diff.
		if [[ "$current_head_sha" != "$PR_HEAD_SHA" && "$second_parent_sha" == "$PR_HEAD_SHA" ]]; then
			diff_target="HEAD^2"
			source_sha="$PR_HEAD_SHA"
		elif [[ "$current_head_sha" == "$PR_HEAD_SHA" ]]; then
			source_sha="$PR_HEAD_SHA"
		fi
	fi
	base_ref="$requested_base_ref"
	if ! resolved_base="$(git rev-parse --verify -q --end-of-options "$base_ref^{commit}" 2>/dev/null)"; then
		if [[ -n "$tracking_output" ]]; then
			echo "suppression base ref '$base_ref' not found; cannot produce suppression evidence." >&2
		else
			echo "Suppression base ref '$base_ref' does not resolve to a commit." >&2
		fi
		exit 1
	fi
	if ! base_commit="$(git merge-base "$resolved_base" "$diff_target" 2>/dev/null)"; then
		if [[ -n "$tracking_output" ]]; then
			echo "Base ref '$base_ref' is not related to HEAD; cannot produce suppression evidence." >&2
		else
			echo "Base ref '$base_ref' cannot establish a merge base with HEAD." >&2
		fi
		exit 1
	fi
	diff_scope="branch changes vs $base_ref"
	diff_mode="branch"
	diff_args=(git -c core.quotePath=false diff --unified=0 --no-color --diff-filter=AMR --relative "$base_commit..$diff_target" --)
fi

tmp_matches="$(create_temp_file)"
tmp_diff="$(create_temp_file)"
tmp_bundle="$(create_temp_file)"

"${diff_args[@]}" >"$tmp_diff"

# GitHub's default 3-line diff context can hide a multi-line construct (e.g.
# an open template literal) that begins further above a hunk than that
# window reaches; seeding every hunk's quote state as "no open quote" would
# make a closing delimiter later in the hunk look like a fresh opener,
# masking a real suppression comment after it -- or the reverse. Read each
# changed source file's complete content once, up front, so the main scan
# below can derive each hunk's starting quote state from it instead of
# guessing. \001-prefixed marker lines (mirroring the NUL-delimited match
# records below) delimit one file's content from the next; a bare filename
# could otherwise collide with real file content.
: >"$tmp_bundle"
while IFS= read -r -d '' bundle_file; do
	lower_bundle_file="$(printf '%s' "$bundle_file" | tr '[:upper:]' '[:lower:]')"
	if [[ "$lower_bundle_file" =~ $source_file_pattern ]]; then
		{
			printf '\001%s\n' "$bundle_file"
			read_full_file_content "$bundle_file"
			printf '\n'
		} >>"$tmp_bundle"
	fi
done < <(awk '/^\+\+\+ b\// { f = substr($0, 7); sub(/\t$/, "", f); printf "%s%c", f, 0 }' "$tmp_diff")

set +e
awk \
	-v pattern_hash_yaml="$marker_pattern_hash_yaml" \
	-v pattern_hash_shell="$marker_pattern_hash_shell" \
	-v pattern_hash_lenient="$marker_pattern_hash_lenient" \
	-v pattern_slash="$marker_pattern_slash" \
	-v go_pattern="$go_marker_pattern" \
	-v pattern_all="$marker_pattern_all" \
	-v file_pattern="$source_file_pattern" \
	-v yaml_file_pattern="$yaml_file_pattern" \
	-v shell_file_pattern="$shell_file_pattern" \
	-v lenient_hash_file_pattern="$lenient_hash_file_pattern" \
	-v slash_style_file_pattern="$slash_style_file_pattern" '
BEGIN {
	file = ""
	line = 0
	found = 0
	check_file = 0
	quote_state = ""
	shell_state = ""
	go_block_state = 0
	active_pattern = pattern_all
	bundle_file = ""
}
# The first ARGV file is the \001-delimited content bundle built above;
# FNR==NR is true only while reading it (FNR resets to 1 when awk moves on
# to the diff, the second ARGV file, while NR keeps counting), so this rule
# never fires once the actual diff scan below begins.
FNR == NR {
	if (substr($0, 1, 1) == "\001") {
		bundle_file = substr($0, 2)
		full_line_count[bundle_file] = 0
		next
	}
	full_line_count[bundle_file]++
	full_lines[bundle_file, full_line_count[bundle_file]] = $0
	next
}
# The quote state to seed a hunk beginning at 1-indexed `line`: derived from
# the complete head file bundled above, not just the surrounding diff
# context window. Mirrors quoteStateSeedFromLines in the trusted tracker.
function seed_scan_states(   idx, prior_count, seed_quote, seed_go_state, seed_shell_state) {
	seed_quote = ""
	seed_go_state = ""
	seed_shell_state = ""
	prior_count = line - 1
	if (full_line_count[file] + 0 < prior_count) {
		prior_count = full_line_count[file] + 0
	}
	for (idx = 1; idx <= prior_count; idx++) {
		go_colon_match(full_lines[file, idx], seed_go_state)
		seed_go_state = final_go_state
		shell_masked = shell_mask_expansion_closers(full_lines[file, idx], seed_shell_state)
		seed_shell_state = final_shell_state
		mask_quoted_regions(shell_masked, seed_quote)
		seed_quote = final_quote_state
		if (go_colon_line) seed_quote = ""
	}
	seeded_quote_state = seed_quote
	seeded_go_block_state = seed_go_state
	seeded_shell_state = seed_shell_state
}
# Checking only the character immediately preceding a candidate comment
# delimiter misses a marker preceded by ordinary text inside an otherwise
# still-open string literal, e.g. `"Use //nolint to suppress"`. Blanking
# out the interior of every quoted region (single/double/backtick, with
# backslash-escaping) before matching removes any comment-delimiter-shaped
# text found only inside a string, while leaving real code -- including a
# delimiter immediately after a *closed* string, e.g. `"done" //nosec` --
# untouched. Mirrors isInsideQuotedRegion in the trusted tracker exactly so
# both detectors agree on what counts as a suppression.
function is_unescaped_shell_operator_boundary(s, pos,    prior, backslashes) {
	prior = substr(s, pos - 1, 1)
	if (prior !~ /[;|&()]/) {
		return 0
	}
	backslashes = 0
	for (pos -= 2; pos >= 1 && substr(s, pos, 1) == "\\"; pos--) {
		backslashes++
	}
	return (backslashes % 2) == 0
}
# Mark only the final delimiter of command/arithmetic substitutions. A shell
# comment after that delimiter is still attached to the surrounding word;
# grouping and case-clause parentheses remain visible to the boundary regex.
function shell_word_boundary(c) { return c == "" || c ~ /[[:space:];|&()]/ }
function shell_hash_boundary(s, pos,    prior, backslashes, original_pos) {
	original_pos = pos
	prior = substr(s, pos - 1, 1)
	if (pos == 1 || prior ~ /[[:space:]]/) return 1
	if (prior !~ /[;|&()]/) return 0
	backslashes = 0
	for (pos -= 2; pos >= 1 && substr(s, pos, 1) == "\\"; pos--) backslashes++
	return backslashes % 2 == 0 && !(prior == ")" && shell_expansion_close == original_pos - 1)
}
function shell_dialect(path, first,    ext) {
	ext = tolower(path); sub(/^.*[.]/, "", ext)
	if (ext != "sh" || first !~ /^#!/) return ext
	sub(/^#![ \t]*/, "", first)
	if (first ~ /^\/usr\/bin\/env[ \t]+/) sub(/^\/usr\/bin\/env[ \t]+/, "", first)
	else if (first ~ /^\/(usr\/)?bin\//) sub(/^\/(usr\/)?bin\//, "", first)
	else return ext
	sub(/[ \t\r].*$/, "", first)
	return first ~ /^(bash|dash|ksh|zsh)$/ ? first : ext
}
function shell_case_terminator_width(s, i, dialect,    pair) {
	if (substr(s, i, 3) == ";;&") return dialect == "bash" ? 3 : 0
	pair = substr(s, i, 2)
	if (pair == ";&") return dialect ~ /^(bash|ksh|zsh)$/ ? 2 : 0
	return (pair == ";;" || (dialect == "zsh" && pair == ";|")) ? 2 : 0
}
function shell_top_mode() { return substr(shell_modes, length(shell_frames), 1) }
function shell_set_top_mode(mode) { shell_modes = substr(shell_modes, 1, length(shell_frames) - 1) mode }
function shell_make_word_ineligible() { if (substr(shell_frames, length(shell_frames), 1) ~ /[cur]/) shell_eligibles = substr(shell_eligibles, 1, length(shell_frames) - 1) "n" }
function shell_word_closes_case() {
	return shell_word == "esac" && substr(shell_eligibles, length(shell_frames), 1) == "y" && (shell_top_mode() == "p" || (shell_top_mode() == "b" && substr(shell_starts, length(shell_frames), 1) ~ /^[yt]$/))
}
function shell_word_starts_command() {
	return substr(shell_starts, length(shell_frames), 1) ~ /^[yt]$/ && substr(shell_eligibles, length(shell_frames), 1) == "y" && shell_top_mode() != "w" && shell_top_mode() !~ /^[pf]$/ && (shell_word ~ /^(if|then|elif|else|while|until|do|time|!|\{)$/ || (substr(shell_starts, length(shell_frames), 1) == "t" && shell_word == "-p"))
}
function shell_is_assignment() {
	return substr(shell_frames, length(shell_frames), 1) ~ /[cur]/ && substr(shell_starts, length(shell_frames), 1) ~ /^[ytea]$/ && substr(shell_eligibles, length(shell_frames), 1) == "y" && shell_top_mode() !~ /^[pf]$/ && shell_word ~ /^[A-Za-z_][A-Za-z0-9_]*(\[[0-9]+\])?\+?=$/
}
# Preserve conditional state for each command frame across
# substitutions, physical lines and independently seeded hunks.
function shell_read_conditional_state(encoded,    frame, records, fields) {
	split(encoded, records, ",")
	for (frame = 1; frame <= length(shell_frames); frame++) {
		split(records[frame], fields, "/")
		shell_test_phase[frame] = fields[1]
		shell_regex_started[frame] = fields[2] + 0
		shell_regex_groups[frame] = fields[3] + 0
		shell_regex_class[frame] = fields[4]
		shell_regex_special[frame] = fields[5]
	}
}
function shell_write_conditional_state(    frame, result) {
	for (frame = 1; frame <= length(shell_frames); frame++) {
		if (frame > 1) result = result ","
		result = result shell_test_phase[frame]
		if (shell_test_phase[frame] == "regex") {
			result = result "/" (shell_regex_started[frame] + 0) "/" (shell_regex_groups[frame] + 0) "/" shell_regex_class[frame] "/" shell_regex_special[frame]
		}
	}
	return result
}
function shell_begins_conditional(frame) {
	return shell_word == "[[" && substr(shell_frames, frame, 1) ~ /^[cur]$/ &&
		substr(shell_starts, frame, 1) ~ /^[yt]$/ && substr(shell_eligibles, frame, 1) == "y" &&
		shell_top_mode() ~ /^[nb]$/ && current_shell_dialect ~ /^(bash|ksh|sh|zsh)$/
}
function shell_finish_conditional_word(frame,    phase, word) {
	if (shell_begins_conditional(frame)) {
		shell_test_phase[frame] = "left"
		return 1
	}
	phase = shell_test_phase[frame]
	if (phase == "") return 0
	word = substr(shell_eligibles, frame, 1) == "y" ? shell_word : ""
	if (word == "]]") shell_test_phase[frame] = ""
	else if (phase == "left" && word != "!") shell_test_phase[frame] = word ~ /^-[A-Za-z]$/ ? "value" : "operator"
	else if (phase == "operator") {
		shell_test_phase[frame] = word == "=~" ? "regex" : "value"
		shell_regex_started[frame] = shell_regex_groups[frame] = 0
		shell_regex_class[frame] = shell_regex_special[frame] = ""
	} else if (phase == "value") shell_test_phase[frame] = "after"
	return 1
}
function shell_finish_word(    start, frame) {
	frame = length(shell_frames)
	if (substr(shell_frames, frame, 1) !~ /[cur]/ || (shell_word == "" && substr(shell_eligibles, frame, 1) == "y")) return
	if (shell_finish_conditional_word(frame)) start = "n"
	else {
		if (shell_word == "case" && substr(shell_starts, frame, 1) ~ /^[yt]$/ && substr(shell_eligibles, frame, 1) == "y" && shell_top_mode() !~ /^[pf]$/) shell_set_top_mode("w")
		else if (shell_word == "in" && shell_top_mode() == "w") shell_set_top_mode("p")
		else if (shell_word_closes_case()) shell_set_top_mode("n")
		if (substr(shell_starts, frame, 1) == "e") start = "a"
		else start = shell_word_starts_command() ? "y" : "n"
		if (start == "y" && shell_word == "time" && current_shell_dialect ~ /^(bash|sh)$/) start = "t"
	}
	shell_starts = substr(shell_starts, 1, frame - 1) start
	shell_word = ""
	shell_eligibles = substr(shell_eligibles, 1, frame - 1) "y"
}
# Keep one pending word per frame, including the word interrupted by a child.
# Escape the snapshot separators before joining the words in frame order.
function shell_encode_word(word) {
	gsub(/%/, "%25", word)
	gsub(/\//, "%2F", word)
	gsub(SUBSEP, "%1C", word)
	return word
}
function shell_decode_word(word) {
	gsub(/%1C/, SUBSEP, word)
	gsub(/%2F/, "/", word)
	gsub(/%25/, "%", word)
	return word
}
function shell_restore_words(saved,    depth, i, words) {
	depth = length(shell_frames)
	for (i in shell_saved_words) delete shell_saved_words[i]
	split(saved, words, "/")
	for (i = 1; i < depth; i++) shell_saved_words[i] = shell_decode_word(words[i])
	shell_word = shell_decode_word(words[depth])
}
function shell_snapshot_words(    depth, i, words) {
	depth = length(shell_frames)
	for (i = 1; i < depth; i++) words = words shell_encode_word(shell_saved_words[i]) "/"
	return words shell_encode_word(shell_word)
}
function shell_push(kind) {
	shell_saved_words[length(shell_frames)] = shell_word
	shell_word = ""
	shell_frames = shell_frames kind
	shell_returns = shell_returns (shell_quote == "" ? "n" : shell_quote)
	shell_modes = shell_modes "n"
	shell_starts = shell_starts "y"
	shell_eligibles = shell_eligibles "y"
	shell_test_phase[length(shell_frames)] = ""
}
function shell_pop() {
	shell_quote = substr(shell_returns, length(shell_returns), 1)
	if (shell_quote == "n") shell_quote = ""
	shell_frames = substr(shell_frames, 1, length(shell_frames) - 1)
	shell_returns = substr(shell_returns, 1, length(shell_returns) - 1)
	shell_modes = substr(shell_modes, 1, length(shell_modes) - 1)
	shell_starts = substr(shell_starts, 1, length(shell_frames))
	shell_eligibles = substr(shell_eligibles, 1, length(shell_frames))
	shell_word = shell_saved_words[length(shell_frames)]
	delete shell_saved_words[length(shell_frames)]
}
function shell_open_group(top) {
	if (top ~ /[cur]/ && shell_top_mode() ~ /^[pf]$/) { shell_set_top_mode("f"); return }
	if (top ~ /[cur]/ && substr(shell_starts, length(shell_frames), 1) ~ /^[yt]$/) {
		shell_starts = substr(shell_starts, 1, length(shell_frames) - 1) "n"
		shell_push("u")
	} else shell_push("g")
}
function shell_regex_continues(frame) {
	return shell_regex_groups[frame] > 0 || (current_shell_dialect == "ksh" && shell_regex_class[frame] != "")
}
function shell_finish_regex(frame) {
	shell_test_phase[frame] = "after"
	shell_word = ""
	shell_eligibles = substr(shell_eligibles, 1, frame - 1) "y"
}
function shell_regex_class_width(frame, c, next_char) {
	if (shell_regex_special[frame] != "") {
		if (c != shell_regex_special[frame] || next_char != "]") return 1
		shell_regex_special[frame] = ""
		return 2
	}
	if (c == "[" && next_char ~ /^[:.=]$/) {
		shell_regex_class[frame] = "body"
		shell_regex_special[frame] = next_char
		return 2
	}
	if (c == "^" && shell_regex_class[frame] == "first") shell_regex_class[frame] = "member"
	else if (c == "]" && shell_regex_class[frame] == "body") shell_regex_class[frame] = ""
	else shell_regex_class[frame] = "body"
	return 1
}
function shell_regex_uses_lexer(c, next_char) {
	return c == "\\" || c == sprintf("%c", 39) || c == "\"" || c == sprintf("%c", 96) ||
		(c == "$" && (next_char ~ /^[({]$/ || next_char == sprintf("%c", 39))) ||
		(c ~ /^[<>]$/ && next_char == "(")
}
function shell_regex_width(s, i, frame,    c, next_char, pair) {
	c = substr(s, i, 1)
	next_char = substr(s, i + 1, 1)
	pair = c next_char
	if (!shell_regex_continues(frame) && (c ~ /[[:space:]]/ ||
			(shell_regex_class[frame] == "" && (c ~ /^[);]$/ || pair ~ /^(&&|\|\|)$/)))) {
		if (shell_regex_started[frame]) shell_finish_regex(frame)
		return 0
	}
	if ((c == "#" && !shell_regex_started[frame]) || (c == "\\" && next_char == "")) return 0
	shell_regex_started[frame] = 1
	if (shell_regex_uses_lexer(c, next_char)) {
		if (shell_regex_class[frame] != "") shell_regex_class[frame] = "body"
		return 0
	}
	if (shell_regex_class[frame] != "") return shell_regex_class_width(frame, c, next_char)
	if (c == "[") shell_regex_class[frame] = "first"
	else if (c == "(") shell_regex_groups[frame]++
	else if (c == ")") shell_regex_groups[frame]--
	return 1
}
function shell_conditional_width(s, i,    frame, c, pair, width) {
	frame = length(shell_frames)
	if (shell_quote != "" || (shell_test_phase[frame] == "" && !shell_begins_conditional(frame))) return 0
	c = substr(s, i, 1)
	if (shell_test_phase[frame] != "regex" && shell_word_boundary(c)) shell_finish_word()
	if (shell_test_phase[frame] == "regex") {
		width = shell_regex_width(s, i, frame)
		if (width || shell_test_phase[frame] == "regex") return width
	}
	if (shell_test_phase[frame] == "") return 0
	pair = substr(s, i, 2)
	if (pair == "&&" || pair == "||") { shell_test_phase[frame] = "left"; return 2 }
	if (c == "(" || c == ")") { shell_test_phase[frame] = c == "(" ? "left" : "after"; return 1 }
	return 0
}
function shell_finish_line(frame) {
	if (shell_test_phase[frame] == "regex" && shell_regex_started[frame]) {
		if (shell_regex_continues(frame)) return
		shell_finish_regex(frame)
	}
	shell_finish_word()
	if (substr(shell_frames, frame, 1) ~ /^[cur]$/ && shell_test_phase[frame] == "") shell_starts = substr(shell_starts, 1, frame - 1) "y"
}
function shell_mask_expansion_closers(s, initial_state,    i, c, n, top, arithmetic, result, line_continues, width) {
	shell_comment_index = 0
	if (tolower(file) !~ /\.(bash|ksh|sh|zsh)$/) { final_shell_state = ""; return s }
	current_shell_dialect = shell_dialect(file, full_lines[file, 1])
	split(initial_state, state_parts, SUBSEP)
	shell_quote = state_parts[1]
	shell_frames = state_parts[2]
	shell_returns = state_parts[3]
	shell_modes = state_parts[4]
	shell_restore_words(state_parts[5])
	shell_starts = state_parts[6]
	shell_eligibles = state_parts[7]
	if (shell_frames == "") shell_push("r")
	shell_read_conditional_state(state_parts[8])
	result = ""; n = length(s); i = 1; shell_expansion_close = 0; line_continues = 0
	while (i <= n) {
		c = substr(s, i, 1)
		if (shell_quote != "") {
			if (c == "\\" && shell_quote != "s" && i < n) { result = result c substr(s, i + 1, 1); i += 2; continue }
			if (((shell_quote == "s" || shell_quote == "a") && c == sprintf("%c", 39)) || (shell_quote == "d" && c == "\"") || (shell_quote == "b" && c == "`")) { shell_quote = ""; result = result c; i++; continue }
			if (shell_quote != "d" || c != "$") { result = result c; i++; continue }
		}
		width = shell_conditional_width(s, i)
		if (width) {
			result = result (c == "#" ? "x" : substr(s, i, width))
			i += width
			continue
		}
		if (shell_quote == "" && c == "#" && substr(shell_frames, length(shell_frames), 1) == "p") { result = result "x"; i++; continue }
		if (shell_quote == "" && c == "#" && shell_hash_boundary(s, i)) { shell_comment_index = i; result = result substr(s, i); break }
		if (c == "\\") { if (i < n) shell_make_word_ineligible(); else line_continues = 1; result = result c substr(s, i + 1, 1); i += 2; continue }
		if (shell_quote == "" && c == "$" && substr(s, i + 1, 1) == sprintf("%c", 39)) { shell_make_word_ineligible(); shell_quote = "a"; result = result c substr(s, i + 1, 1); i += 2; continue }
		if (c == sprintf("%c", 39)) { shell_make_word_ineligible(); shell_quote = "s"; result = result c; i++; continue }
		if (c == "\"") { shell_make_word_ineligible(); shell_quote = "d"; result = result c; i++; continue }
		if (c == "`") { shell_make_word_ineligible(); shell_quote = "b"; result = result c; i++; continue }
		if (c ~ /^[<>]$/ && substr(s, i + 1, 1) == "(" && current_shell_dialect ~ /^(bash|ksh|zsh)$/ && substr(shell_frames, length(shell_frames), 1) != "a") {
			shell_make_word_ineligible(); shell_push("c"); result = result c "("; i += 2; continue
		}
		if (c == "$" && substr(s, i + 1, 1) == "(") { shell_make_word_ineligible(); arithmetic = substr(s, i + 2, 1) == "("; shell_push(arithmetic ? "a" : "c"); shell_quote = ""; result = result c substr(s, i + 1, 1); if (arithmetic) result = result substr(s, i + 2, 1); i += (arithmetic ? 3 : 2); continue }
		if (c == "$" && substr(s, i + 1, 1) == "{") { shell_make_word_ineligible(); shell_push("p"); shell_quote = ""; result = result c substr(s, i + 1, 1); i += 2; continue }
		top = substr(shell_frames, length(shell_frames), 1)
		if (c == "(" && current_shell_dialect ~ /^(bash|sh)$/ && shell_is_assignment()) { shell_finish_word(); shell_push("v"); result = result c; i++; continue }
		if (shell_word_boundary(c)) shell_finish_word()
		if (c == "(" && top != "p") shell_open_group(top)
		else if (c == "}" && top == "p") shell_pop()
		else if (c == ")" && top == "a" && substr(s, i + 1, 1) == ")") { shell_pop(); shell_expansion_close = i + 1; result = result c "x"; i += 2; continue }
		else if (c == ")" && top == "c") { if (shell_top_mode() ~ /^[pf]$/) { shell_set_top_mode("b"); shell_starts = substr(shell_starts, 1, length(shell_frames) - 1) "y" } else { shell_pop(); shell_expansion_close = i; result = result "x"; i++; continue } }
		else if (c == ")" && top == "v") { shell_pop(); shell_expansion_close = i; result = result "x"; i++; continue }
		else if (c == ")" && top ~ /^[ur]$/) { if (shell_top_mode() ~ /^[pf]$/) { shell_set_top_mode("b"); shell_starts = substr(shell_starts, 1, length(shell_frames) - 1) "y" } else if (top != "r") shell_pop() }
		else if (c == ")" && top == "g") shell_pop()
		else if (c == ";" && top ~ /[cur]/ && shell_top_mode() == "b" && (width = shell_case_terminator_width(s, i, current_shell_dialect))) {
			shell_set_top_mode("p"); shell_starts = substr(shell_starts, 1, length(shell_frames) - 1) "y"
			result = result substr(s, i, width); i += width; continue
		}
		else if (c == "|" && top ~ /[cur]/ && shell_top_mode() ~ /^[pf]$/) shell_set_top_mode("f")
		else if (c ~ /[;|&]/ && top ~ /[cur]/) shell_starts = substr(shell_starts, 1, length(shell_frames) - 1) "y"
		else if (!shell_word_boundary(c) && top ~ /[cur]/) {
			shell_word = shell_word c
			if (c == "=" && shell_is_assignment()) shell_starts = substr(shell_starts, 1, length(shell_frames) - 1) "e"
		}
		result = result c; i++
	}
	if (shell_quote == "" && !line_continues) shell_finish_line(length(shell_frames))
	final_shell_state = shell_quote SUBSEP shell_frames SUBSEP shell_returns SUBSEP shell_modes SUBSEP shell_snapshot_words() SUBSEP shell_starts SUBSEP shell_eligibles SUBSEP shell_write_conditional_state()
	return result
}
function go_colon_match(s, initial_state,    i, c, state, quote, prefix) {
	go_colon_marker = 0
	go_colon_line = 0
	state = initial_state
	if (tolower(file) !~ /\.go$/) {
		final_go_state = ""
		return 0
	}
	for (i = 1; i <= length(s); i++) {
		c = substr(s, i, 1)
		if (state == "block") {
			if (c == "*" && substr(s, i + 1, 1) == "/") {
				state = ""
				i++
			}
			continue
		}
		if (state == "raw") {
			if (c == "`") state = ""
			continue
		}
		if (c == "/" && (substr(s, i + 1, 1) == "/" || substr(s, i + 1, 1) == "*")) {
			prefix = substr(s, i, 2)
			if (i > 1 && substr(s, i - 1, 1) == ":" && tolower(substr(s, i)) ~ go_pattern) {
				go_colon_marker = i
			}
			if (prefix == "//") {
				if (i > 1 && substr(s, i - 1, 1) == ":") go_colon_line = 1
				break
			}
			state = "block"
			i++
			continue
		}
		if (c == "`") {
			state = "raw"
			continue
		}
		if (c == "\"" || c == "'"'"'") {
			quote = c
			for (i++; i <= length(s); i++) {
				if (substr(s, i, 1) == "\\") {
					i++
				} else if (substr(s, i, 1) == quote) {
					break
				}
			}
		}
	}
	final_go_state = state
	return go_colon_marker != 0
}
function shell_ansi_quote_start(s, idx,    cursor, backslashes) {
	if (substr(s, idx, 1) != "$" || substr(s, idx + 1, 1) != sprintf("%c", 39)) return 0
	backslashes = 0
	for (cursor = idx - 1; cursor >= 1 && substr(s, cursor, 1) == "\\"; cursor--) backslashes++
	return backslashes % 2 == 0
}
function mask_quoted_regions(s, initial_quote,    result, i, c, quote, n, narrow_single_quote, past_comment_start, shell_language, no_escapes_in_this_quote, strict_hash_boundary_language) {
	result = ""
	quote = initial_quote
	n = length(s)
	past_comment_start = 0
	# "#" does not follow one universal boundary rule: Python/Ruby start a
	# comment with "#" anywhere outside a string, but YAML/shell require it
	# free-standing. Mirrors STRICT_HASH_BOUNDARY_EXTENSIONS in the trusted
	# tracker.
	strict_hash_boundary_language = (tolower(file) ~ /\.(bash|ksh|sh|ya?ml|zsh)$/)
	# Rust and C/C++ have no multi-character single-quoted strings: a
	# leading apostrophe is either a self-contained char literal (two or
	# three characters, e.g. x or a backslash escape, between two
	# apostrophes), a Rust lifetime (e.g. static or a), or a C++14 digit
	# separator grouping the digits of a large number -- none of which
	# close the way a real string does. Treating every apostrophe as a
	# string delimiter would let one of these swallow the rest of the
	# line, hiding a real suppression comment after it.
	narrow_single_quote = (tolower(file) ~ /\.(rs|c|cc|cpp|cxx|h|hh|hpp)$/)
	# POSIX shell single-quoted strings have no escape character at all: a
	# backslash inside one is literal, and the string closes at the very
	# next apostrophe -- there is no way to escape a quote within single
	# quotes. Treating "\" as escaping the following character there, the
	# way it does for every other quote/language combination, would let a
	# trailing backslash before the closing quote swallow that quote as
	# escaped content, leaving the string open and masking a real
	# suppression comment that follows it on the same line.
	shell_language = (tolower(file) ~ /\.(bash|ksh|sh|zsh)$/)
	for (i = 1; i <= n; i++) {
		c = substr(s, i, 1)
		if (quote != "") {
			no_escapes_in_this_quote = (quote == "'"'"'" && shell_language)
			if (c == "\\" && i < n && !no_escapes_in_this_quote) {
				result = result "xx"
				i++
				continue
			}
			if (c == quote || (quote == "a" && c == sprintf("%c", 39))) {
				result = result c
				quote = ""
			} else {
				result = result "x"
			}
			continue
		}
		if (shell_language && shell_ansi_quote_start(s, i)) {
			quote = "a"
			result = result "xx"
			i++
			continue
		}
		if (c == "'"'"'" && narrow_single_quote) {
			if (substr(s, i + 1, 1) == "\\" && substr(s, i + 3, 1) == "'"'"'") {
				result = result c "xx" "'"'"'"
				i += 3
			} else if (substr(s, i + 1, 1) != "'"'"'" && substr(s, i + 2, 1) == "'"'"'") {
				result = result c "x" "'"'"'"
				i += 2
			} else {
				result = result c
			}
			continue
		}
		if ((c == "/" && substr(s, i + 1, 1) == "/") || c == "#") {
			# A genuine line-comment delimiter outside any quoted region
			# does not itself change how the rest of the line is masked
			# (a well-formed quoted span later in the same comment, e.g.
			# a backtick-quoted example, still needs its interior masked
			# so example marker text is not mistaken for a real one); it
			# only marks that a quote left dangling at end of line from
			# here on is comment prose, not an unterminated string, and
			# must not carry into the next line.
			if (c == "#" && strict_hash_boundary_language) {
				if (i == 1 || substr(s, i - 1, 1) ~ /[[:space:]]/ || (shell_language && is_unescaped_shell_operator_boundary(s, i))) {
					past_comment_start = 1
				}
			} else if (i == 1 || substr(s, i - 1, 1) != ":") {
				past_comment_start = 1
			}
		}
		# A shell operator escaped by an odd number of backslashes remains
		# part of the current word. Mask its # so the later regex cannot
		# reinterpret literal text as a suppression comment.
		if (c == "#" && strict_hash_boundary_language && !(i == 1 || substr(s, i - 1, 1) ~ /[[:space:]]/ || (shell_language && is_unescaped_shell_operator_boundary(s, i)))) {
			result = result "x"
			continue
		}
		if (c == "\"" || c == "'"'"'" || c == "`") {
			quote = c
			result = result c
			continue
		}
		result = result c
	}
	final_quote_state = (past_comment_start ? "" : quote)
	return result
}
/^\+\+\+ b\// {
	file = substr($0, 7)
	# Git appends a trailing tab to disambiguate a "+++ b/<path>" header
	# when <path> itself needs it (e.g. contains a space); strip it so
	# the extension patterns "$" anchor still matches the real filename.
	sub(/\t$/, "", file)
	check_file = (tolower(file) ~ file_pattern)
	if (tolower(file) ~ yaml_file_pattern) {
		active_pattern = pattern_hash_yaml
	} else if (tolower(file) ~ shell_file_pattern) {
		active_pattern = pattern_hash_shell
	} else if (tolower(file) ~ lenient_hash_file_pattern) {
		active_pattern = pattern_hash_lenient
	} else if (tolower(file) ~ slash_style_file_pattern) {
		active_pattern = pattern_slash
	} else {
		active_pattern = pattern_all
	}
	quote_state = ""
	go_block_state = 0
	shell_state = ""
	next
}
/^@@ / {
	hunk = $0
	sub(/^@@ -[0-9]+(,[0-9]+)? \+/, "", hunk)
	sub(/ .*/, "", hunk)
	split(hunk, parts, ",")
	line = parts[1] + 0
	# A zero-context diff (--unified=0) has no unchanged lines between
	# hunks, so within one hunk consecutive added lines are genuinely
	# adjacent in the resulting file; but across the gap to the next hunk
	# there is unseen content this diff never reads. Derive the state from
	# the complete head file bundled above instead of guessing "no open
	# quote".
	seed_scan_states()
	quote_state = seeded_quote_state
	go_block_state = seeded_go_block_state
	shell_state = seeded_shell_state
	next
}
/^\+/ {
	# The genuine "+++ b/..." file header is already consumed and
	# skipped by the rule above (which reaches this line first and
	# "next"s past it); excluding "^\+\+\+" here too would also discard
	# a real added line whose own content happens to start with two
	# extra plus characters (e.g. an added C/C++ increment statement).
	content = substr($0, 2)
	# A CRLF-encoded file preserves a trailing "\r" as part of a diff
	# line content; stripping it keeps this content -- and the
	# fingerprint/pair record built from it -- identical to what the
	# trusted tracker computes for the same line, which strips it too.
	sub(/\r$/, "", content)
	# Use POSIX tolower() instead of gawk IGNORECASE so this works with BSD awk and mawk.
	# Quote state carries across added lines within a hunk: a multi-line
	# string (e.g. a JavaScript template literal) that closes partway
	# through a later line must not make that later scan think the
	# closing delimiter opens a new quoted region, which would mask a
	# real suppression comment following it on the same line.
	go_match = go_colon_match(content, go_block_state)
	go_block_state = final_go_state
	shell_masked = shell_mask_expansion_closers(content, shell_state)
	shell_state = final_shell_state
	shell_match = shell_comment_index && (" " tolower(substr(content, shell_comment_index)) ~ active_pattern)
	masked = mask_quoted_regions(shell_masked, quote_state)
	quote_state = final_quote_state
	if (go_colon_line) quote_state = ""
	if (check_file && (tolower(masked) ~ active_pattern || go_match || shell_match)) {
		# NUL-delimited fields: a colon or newline delimiter would be ambiguous
		# for file paths or diff content that legitimately contain those bytes.
		printf "%s%c%d%c%s%c", file, 0, line, 0, content, 0
		found = 1
	}
	line++
	next
}
END {
	exit(found ? 1 : 0)
}
' "$tmp_bundle" "$tmp_diff" >"$tmp_matches"
awk_status=$?
set -e

if [[ "$awk_status" -ne 0 ]]; then
	if [[ "$awk_status" -ne 1 || ! -s "$tmp_matches" ]]; then
		exit "$awk_status"
	fi
	echo "Inline suppression markers require tracking metadata in $diff_scope." >&2
	tr '\0' '\n' <"$tmp_matches" >&2
	echo "Each new suppression must include same-line rationale, owner, and remove-when metadata." >&2
	case "$tracking_mode" in
		detect)
			if [[ -n "$tracking_output" ]]; then
				write_tracking_records "$tracking_output" "$tmp_matches"
			else
				validation_output="$(create_temp_file)"
				write_tracking_records "$validation_output" "$tmp_matches"
				rm -f "$validation_output"
			fi
			echo "Inline suppression metadata passed ($diff_scope)"
			exit 0
			;;
		track)
			track_records_with_gh "$tmp_matches"
			if [[ -n "$tracking_output" ]]; then
				write_tracking_records "$tracking_output" "$tmp_matches"
			fi
			echo "Inline suppression tracking passed ($diff_scope)"
			exit 0
			;;
		*)
			echo "Unsupported SUPPRESSION_TRACKING_MODE '$tracking_mode'; expected 'detect' or 'track'." >&2
			exit 1
			;;
	esac
fi

if [[ -n "$tracking_output" ]]; then
	write_tracking_records "$tracking_output" "$tmp_matches"
fi
echo "Inline suppression check passed ($diff_scope)"
