#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

requested_base_ref="${SUPPRESSION_BASE:-origin/main}"
source_file_pattern="(^\\.githooks/|.*\\.(go|sh|bash|zsh|ksh|py|rb|php|js|jsx|cjs|mjs|ts|tsx|java|kt|kts|swift|rs|c|cc|cpp|cxx|h|hpp|hh|cs|ya?ml)$)"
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
	local scope="$1"
	local value=""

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
	local marker_scope="$5"
	local rationale
	local owner
	local removal_condition
	local fingerprint
	local body_file
	local title
	local existing_issue
	local created_issue
	local repo="${SUPPRESSION_GITHUB_REPOSITORY:-${GITHUB_REPOSITORY:-}}"

	rationale="$(extract_metadata_field "$marker_scope" "rationale|reason")"
	owner="$(extract_metadata_field "$marker_scope" "owner")"
	removal_condition="$(extract_metadata_field "$marker_scope" "remove-when|removal-condition|removal")"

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
	local marker_scope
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

	while IFS= read -r -d '' file && IFS= read -r -d '' line && IFS= read -r -d '' content && IFS= read -r -d '' marker_scope; do
		rationale="$(extract_metadata_field "$marker_scope" "rationale|reason")"
		owner="$(extract_metadata_field "$marker_scope" "owner")"
		removal_condition="$(extract_metadata_field "$marker_scope" "remove-when|removal-condition|removal")"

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
	local marker_scope
	local occurrence

	while IFS= read -r -d '' file && IFS= read -r -d '' line && IFS= read -r -d '' content && IFS= read -r -d '' marker_scope; do
		occurrence="$(occurrence_in_file "$file" "$line" "$content")"
		if ! ensure_tracking_issue "$file" "$line" "$content" "$occurrence" "$marker_scope"; then
			return 1
		fi
	done <"$records_file"
}

if ! git diff --cached --quiet --exit-code -- .; then
	diff_scope="staged changes"
	diff_mode="staged"
	# core.quotePath=false stops git from C-style-quoting/escaping non-ASCII
	# path bytes in the "+++ b/<path>" header; the diff parser below only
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

node "$ROOT_DIR/scripts/inline_suppression_tracker.js" --scan-local-diff <"$tmp_bundle" 3<"$tmp_diff" >"$tmp_matches"

if [[ -s "$tmp_matches" ]]; then
	echo "Inline suppression markers require tracking metadata in $diff_scope." >&2
	while IFS= read -r -d '' file && IFS= read -r -d '' line && IFS= read -r -d '' content && IFS= read -r -d '' marker_scope; do
		printf '%s\n' "$file" "$line" "$content" >&2
	done <"$tmp_matches"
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
