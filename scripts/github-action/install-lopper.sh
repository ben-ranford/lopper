#!/usr/bin/env bash
set -euo pipefail

source "$(dirname -- "${BASH_SOURCE[0]}")/common.sh"
readonly WINDOWS_OS="windows"

warn() {
  echo "::warning::$*" >&2
}

validate_windows_path() {
  local value="$1"
  if [[ "$value" == *$'\n'* || "$value" == *$'\r'* ]]; then
    error "The Windows installation path must not contain line breaks."
    exit 2
  fi
}

curl_with_token() {
  local token
  token="$(trim "${LOPPER_GITHUB_TOKEN:-}")"
  local curl_args=()
  if [[ -n "$token" ]]; then
    curl_args=(-H "Authorization: Bearer ${token}")
  fi
  if [[ "${#curl_args[@]}" -gt 0 ]]; then
    curl "${curl_args[@]}" "$@"
    return
  fi
  curl "$@"
}

sha256_file() {
  local file="$1"
  local line=""
  local digest=""
  if command -v sha256sum >/dev/null 2>&1; then
    line="$(sha256sum "$file" | head -n 1)"
  elif command -v shasum >/dev/null 2>&1; then
    line="$(shasum -a 256 "$file" | head -n 1)"
  else
    error "sha256sum or shasum is required to verify the Lopper release archive."
    exit 1
  fi
  line="${line%%$'\r'}"
  # GNU coreutils prefixes an escaped line with a backslash when the path contains one.
  line="${line#\\}"
  digest="${line%% *}"
  digest="${digest#\\}"
  digest="$(printf '%s' "$digest" | tr '[:upper:]' '[:lower:]')"
  if [[ ! "$digest" =~ ^[0-9a-f]{64}$ ]]; then
    error "Unable to compute a SHA-256 digest for the Lopper release archive."
    exit 1
  fi
  printf '%s' "$digest"
}

verify_release_archive() {
  local checksums_path="$1"
  local archive_name="$2"
  local archive_path="$3"
  local checksum_bytes=""
  local line=""
  local matches=0
  local expected=""
  local actual=""
  local entry_pattern='^([0-9a-f]{64})  ([^/[:space:]]+)$'

  if [[ ! -f "$checksums_path" || -L "$checksums_path" ]]; then
    error "Release checksum file is missing or not a regular file."
    exit 1
  fi
  if [[ ! -f "$archive_path" || -L "$archive_path" ]]; then
    error "Release archive is missing or not a regular file."
    exit 1
  fi

  checksum_bytes="$(wc -c < "$checksums_path" | tr -d '[:space:]')"
  if [[ ! "$checksum_bytes" =~ ^[0-9]+$ || "$checksum_bytes" -eq 0 || "$checksum_bytes" -gt 65536 ]]; then
    error "Release checksum file is empty or exceeds 64 KiB."
    exit 1
  fi

  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    if [[ -z "$line" ]]; then
      error "Release checksum file contains a blank line."
      exit 1
    fi
    if [[ ! "$line" =~ $entry_pattern ]]; then
      error "Release checksum file contains an invalid line."
      exit 1
    fi
    if [[ "${BASH_REMATCH[2]}" == "$archive_name" ]]; then
      matches=$((matches + 1))
      expected="${BASH_REMATCH[1]}"
    fi
  done < "$checksums_path"

  if [[ "$matches" -ne 1 ]]; then
    error "Release checksum file does not contain exactly one entry for ${archive_name}."
    exit 1
  fi

  actual="$(sha256_file "$archive_path")"
  if [[ "$actual" != "$expected" ]]; then
    error "Release archive checksum does not match SHA256SUMS."
    exit 1
  fi
}

strict_release_checksum() {
  case "$(lower "$(trim "${LOPPER_CHECKSUM_STRICT:-false}")")" in
    1|true|yes) printf '1' ;;
    0|false|no) printf '0' ;;
    *)
      error "checksum-strict must be true or false."
      exit 2
      ;;
  esac
}

download_release_checksum() {
  local url="$1"
  local dest="$2"
  local http_code=""
  local strict=""
  strict="$(strict_release_checksum)"
  if ! http_code="$(curl_with_token -sS -L --max-filesize 65536 -o "$dest" -w '%{http_code}' "$url")"; then
    error "Release checksum file could not be downloaded. Refusing to install ${archive_name}."
    exit 1
  fi
  http_code="${http_code//$'\r'/}"
  http_code="${http_code//$'\n'/}"
  case "$http_code" in
    200) printf 'present' ;;
    404)
      rm -f "$dest"
      if [[ "$strict" == 1 ]]; then
        error "Release ${tag} does not publish SHA256SUMS. Refusing to install ${archive_name}."
        exit 1
      fi
      warn "Release ${tag} does not publish SHA256SUMS. Installing ${archive_name} without checksum verification."
      printf 'absent'
      ;;
    *)
      error "Release checksum request returned HTTP ${http_code}. Refusing to install ${archive_name}."
      exit 1
      ;;
  esac
}

resolve_latest_tag() {
  local effective_url
  effective_url="$(curl_with_token -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/ben-ranford/lopper/releases/latest")"
  local tag="${effective_url##*/}"
  tag="${tag%%\?*}"
  tag="${tag%%#*}"
  if [[ -z "$tag" || "$tag" == "latest" ]]; then
    error "Unable to resolve the latest Lopper release tag."
    exit 1
  fi
  printf '%s' "$tag"
}

is_concrete_release_ref() {
  local value="$1"
  [[ "$value" =~ ^v[0-9]+[.][0-9]+[.][0-9]+([.-][A-Za-z0-9._-]+)?$ || "$value" =~ ^rolling-[A-Za-z0-9._-]+$ ]]
}

is_floating_release_ref() {
  local value="$1"
  [[ "$value" =~ ^v[0-9]+([.][0-9]+)?$ ]]
}

normalize_explicit_version() {
  local value="$1"
  if [[ "$value" =~ ^[0-9]+([.][0-9]+)?([.][0-9]+([.-][A-Za-z0-9._-]+)?)?$ ]]; then
    value="v${value}"
  fi
  printf '%s' "$value"
}

validate_tag() {
  local tag="$1"
  if [[ ! "$tag" =~ ^[A-Za-z0-9._-]+$ ]]; then
    error "Invalid Lopper version '${tag}'. Use latest, action, a floating tag such as v1 or v1.7, or a release tag such as v1.7.0."
    exit 2
  fi
}

resolve_release_series_tag() {
  local series="$1"

  local python="python3"
  if ! command -v "$python" >/dev/null 2>&1 && [[ "$(detect_os)" == "$WINDOWS_OS" ]]; then
    python="python"
  fi
  if ! command -v "$python" >/dev/null 2>&1; then
    error "python3 is required to resolve floating Lopper release ref '${series}'. Use a concrete tag such as v1.7.0 instead."
    exit 1
  fi

  local tag
  if ! tag="$(
    curl_with_token -fsSL "https://api.github.com/repos/ben-ranford/lopper/releases?per_page=100" |
      SERIES="$series" "$python" -c '
import json
import os
import re
import sys

if sys.version_info[0] != 3:
    sys.stderr.write("Python 3 is required to resolve floating Lopper releases.\n")
    sys.exit(2)

series = os.environ["SERIES"]
try:
    releases = json.load(sys.stdin)
except json.JSONDecodeError:
    sys.exit(2)

if not isinstance(releases, list):
    sys.exit(2)

if series.count(".") == 0:
    pattern = re.compile(r"^" + re.escape(series) + r"\.[0-9]+\.[0-9]+$")
else:
    pattern = re.compile(r"^" + re.escape(series) + r"\.[0-9]+$")

def version_key(tag):
    return tuple(int(part) for part in tag[1:].split("."))

candidates = []
for release in releases:
    if not isinstance(release, dict):
        continue
    if release.get("draft") or release.get("prerelease"):
        continue
    tag = release.get("tag_name", "")
    if pattern.fullmatch(tag):
        candidates.append(tag)

if candidates:
    print(max(candidates, key=version_key))
'
  )"; then
    error "Unable to parse GitHub releases while resolving floating ref '${series}'."
    exit 1
  fi

  if [[ -z "$tag" ]]; then
    error "Unable to resolve a stable Lopper release for floating ref '${series}'."
    exit 1
  fi
  printf '%s' "$tag"
}

resolve_requested_tag() {
  local requested
  requested="$(trim "${LOPPER_VERSION:-action}")"
  local requested_lower
  requested_lower="$(lower "$requested")"

  if [[ -z "$requested" || "$requested_lower" == "action" ]]; then
    local action_ref
    action_ref="$(trim "${LOPPER_ACTION_REF:-}")"
    if [[ -n "$action_ref" ]] && is_concrete_release_ref "$action_ref"; then
      printf '%s' "$action_ref"
      return
    fi
    if [[ -n "$action_ref" ]] && is_floating_release_ref "$action_ref"; then
      resolve_release_series_tag "$action_ref"
      return
    fi
    resolve_latest_tag
    return
  fi

  if [[ "$requested_lower" == "latest" ]]; then
    resolve_latest_tag
    return
  fi

  requested="$(normalize_explicit_version "$requested")"
  if is_floating_release_ref "$requested"; then
    resolve_release_series_tag "$requested"
    return
  fi
  printf '%s' "$requested"
}

detect_os() {
  local value
  value="$(trim "${LOPPER_ACTION_OS:-}")"
  if [[ -z "$value" ]]; then
    value="$(uname -s)"
  fi

  case "$(lower "$value")" in
    linux) printf 'linux' ;;
    darwin) printf 'darwin' ;;
    "$WINDOWS_OS" | windows_nt | mingw*_nt-* | msys_nt-*) printf '%s' "$WINDOWS_OS" ;;
    *)
      error "Unsupported runner OS '${value}'. Lopper release downloads are available for Linux, macOS and Windows runners."
      exit 1
      ;;
  esac
}

detect_arch() {
  local value
  value="$(trim "${LOPPER_ACTION_ARCH:-}")"
  if [[ -z "$value" ]]; then
    value="$(uname -m)"
  fi

  case "$(lower "$value")" in
    x86_64 | amd64) printf 'amd64' ;;
    arm64 | aarch64) printf 'arm64' ;;
    *)
      error "Unsupported runner architecture '${value}'. Lopper release downloads are available for amd64 and arm64."
      exit 1
      ;;
  esac
}

extract_windows_zip_with_python() {
  local python=python3
  if ! command -v "$python" >/dev/null 2>&1; then
    python=python
  fi
  if ! command -v "$python" >/dev/null 2>&1; then
    error "Windows ZIP installation requires unzip or Python 3."
    exit 1
  fi
  # Git for Windows does not always ship unzip. Only write the four expected
  # files, using destinations derived from the validated release name.
  if ! "$python" -I -S -B - "$archive_path" "$work_dir" "${archive_name%.zip}" <<'PYTHON'
import pathlib
import shutil
import sys
import zipfile

archive, destination, root = sys.argv[1:]
hooks = ("loader.mjs", "require-hook.cjs", "sitecustomize.py")
members = [root + "/lopper.exe"] + [root + "/share/lopper/scripts/runtime/" + name for name in hooks]
with zipfile.ZipFile(archive) as source:
    names = source.namelist()
    if any(names.count(name) != 1 for name in members):
        sys.exit("Missing or duplicate Windows release file")
    for name in members:
        target = pathlib.Path(destination, name)
        target.parent.mkdir(parents=True, exist_ok=True)
        with source.open(name) as reader, target.open("xb") as writer:
            shutil.copyfileobj(reader, writer)
PYTHON
  then
    error "Downloaded ZIP must contain exactly one lopper.exe and each required runtime hook."
    exit 1
  fi
}

tag="$(resolve_requested_tag)"
validate_tag "$tag"

goos="$(detect_os)"
if [[ "$goos" == "$WINDOWS_OS" ]]; then
  validate_windows_path "${LOPPER_INSTALL_DIR:-}"
  validate_windows_path "${RUNNER_TEMP:-}"
  if [[ -z "$(trim "${RUNNER_TEMP:-}")" ]]; then
    validate_windows_path "${TMPDIR:-/tmp}"
  fi
fi
goarch="$(detect_arch)"
archive_extension="tar.gz"
binary_name="lopper"
if [[ "$goos" == "$WINDOWS_OS" ]]; then
  archive_extension="zip"
  binary_name="lopper.exe"
fi
archive_name="lopper_${tag}_${goos}_${goarch}.${archive_extension}"
download_url="https://github.com/ben-ranford/lopper/releases/download/${tag}/${archive_name}"

write_output "resolved-version" "$tag"

if [[ "${LOPPER_INSTALL_DRY_RUN:-}" == "1" ]]; then
  write_output "download-url" "$download_url"
  printf 'resolved-version=%s\n' "$tag"
  printf 'download-url=%s\n' "$download_url"
  exit 0
fi

runner_temp="$(trim "${RUNNER_TEMP:-}")"
if [[ -z "$runner_temp" ]]; then
  runner_temp="${TMPDIR:-/tmp}"
fi
if [[ "$goos" == "$WINDOWS_OS" ]]; then
  runner_temp="$(cygpath -u "$runner_temp")"
fi
runner_temp="${runner_temp%/}"
install_dir="$(trim "${LOPPER_INSTALL_DIR:-}")"
if [[ -z "$install_dir" ]]; then
  install_dir="${runner_temp}/lopper-action/bin"
fi
if [[ "$goos" == "$WINDOWS_OS" ]]; then
  install_dir="$(cygpath -u "$install_dir")"
fi
mkdir -p "$install_dir"

work_dir="$(mktemp -d "${runner_temp}/lopper-action.XXXXXX")"
checksums_path=""
cleanup() {
  local status=$?
  rm -rf "$work_dir"
  if [[ -n "${checksums_path}" ]]; then
    rm -f "$checksums_path"
  fi
  return "$status"
}
trap cleanup EXIT INT TERM

archive_path="${work_dir}/${archive_name}"
checksums_path="$(mktemp "${runner_temp}/lopper-checksums.XXXXXX")"
checksums_url="https://github.com/ben-ranford/lopper/releases/download/${tag}/SHA256SUMS"
checksum_state="$(download_release_checksum "$checksums_url" "$checksums_path")"
curl_with_token -fsSL "$download_url" -o "$archive_path"
if [[ "$checksum_state" == present ]]; then
  verify_release_archive "$checksums_path" "$archive_name" "$archive_path"
fi
if [[ "$goos" == "$WINDOWS_OS" ]] && ! command -v unzip >/dev/null 2>&1; then
  extract_windows_zip_with_python
elif [[ "$goos" == "$WINDOWS_OS" ]]; then
  zip_member="${archive_name%.zip}/${binary_name}"
  share_prefix="${archive_name%.zip}/share/lopper/"
  loader_member="${share_prefix}scripts/runtime/loader.mjs"
  require_member="${share_prefix}scripts/runtime/require-hook.cjs"
  site_member="${share_prefix}scripts/runtime/sitecustomize.py"
  share_members=()
  loader_count=0
  require_count=0
  site_count=0
  while IFS= read -r member || [[ -n "$member" ]]; do
    member="${member%$'\r'}"
    case "$member" in
      "$loader_member") loader_count=$((loader_count + 1)) ;;
      "$require_member") require_count=$((require_count + 1)) ;;
      "$site_member") site_count=$((site_count + 1)) ;;
      *) ;;
    esac
    if [[ "$member" == "$zip_member" ]]; then
      continue
    fi
    if [[ "$member" == "$share_prefix"* ]]; then
      share_members+=("$member")
    fi
  done < <(unzip -Z1 "$archive_path")
  if ! member_count="$(unzip -Z1 "$archive_path" | tr -d '\r' | grep -Fxc -- "$zip_member")" || [[ "$member_count" != 1 || "$loader_count" != 1 || "$require_count" != 1 || "$site_count" != 1 ]]; then
    error "Downloaded ZIP must contain exactly one ${zip_member} and exactly one of each runtime hook loader.mjs, require-hook.cjs, and sitecustomize.py."
    exit 1
  fi
  # Info-ZIP does not let '*' cross a slash, so nested hook paths are selected
  # from the member list instead of a one-level glob.
  if ! unzip -q "$archive_path" "$zip_member" "${share_members[@]}" -d "$work_dir"; then
    error "Downloaded ZIP must contain ${zip_member} and its share/lopper runtime hooks."
    exit 1
  fi
else
  tar -xzf "$archive_path" -C "$work_dir"
fi

binary_path="$(find "$work_dir" -type f -name "$binary_name" -print | head -n 1)"
if [[ -z "$binary_path" ]]; then
  error "Downloaded archive did not contain a ${binary_name} binary."
  exit 1
fi

installed_binary="${install_dir}/${binary_name}"
cp "$binary_path" "$installed_binary"
chmod +x "$installed_binary"
# The CLI resolves runtime hooks from share/lopper beside its executable.
share_source="$(dirname "$binary_path")/share/lopper"
if [[ -d "$share_source" ]]; then
  rm -rf "${install_dir}/share/lopper"
  mkdir -p "${install_dir}/share"
  cp -R "$share_source" "${install_dir}/share/lopper"
fi

path_entry="$install_dir"
binary_output="$installed_binary"
if [[ "$goos" == "$WINDOWS_OS" ]]; then
  path_entry="$(cygpath -w "$install_dir")"
  binary_output="$(cygpath -w "$installed_binary")"
  if [[ "$path_entry" == *$'\n'* || "$path_entry" == *$'\r'* ]]; then
    error "The Windows installation path must not contain line breaks."
    exit 2
  fi
fi
if [[ -n "${GITHUB_PATH:-}" ]]; then
  printf '%s\n' "$path_entry" >> "$GITHUB_PATH"
fi

lopper_version="$("$installed_binary" --version)"
write_output "lopper-version" "$lopper_version"
write_output "binary-path" "$binary_output"
printf 'Installed %s at %s\n' "$lopper_version" "$installed_binary"
