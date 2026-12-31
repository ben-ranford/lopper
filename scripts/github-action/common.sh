#!/usr/bin/env bash

error() {
  echo "::error::$*" >&2
}

trim() {
  local value="${1:-}"
  value="${value#"${value%%[![:space:]]*}"}"
  value="${value%"${value##*[![:space:]]}"}"
  printf '%s' "$value"
}

lower() {
  local value="$1"
  printf '%s' "$value" | tr '[:upper:]' '[:lower:]'
}

write_output() {
  local name="$1"
  local value="$2"
  if [[ -z "${GITHUB_OUTPUT:-}" ]]; then
    return
  fi
  if [[ "$value" == *$'\n'* || "$value" == *$'\r'* ]]; then
    local delimiter="lopper_${name}_EOF"
    while [[ "$value" == *"$delimiter"* ]]; do
      delimiter="${delimiter}_x"
    done
    {
      printf '%s<<%s\n' "$name" "$delimiter"
      printf '%s\n' "$value"
      printf '%s\n' "$delimiter"
    } >> "$GITHUB_OUTPUT"
    return
  fi
  printf '%s=%s\n' "$name" "$value" >> "$GITHUB_OUTPUT"
}
