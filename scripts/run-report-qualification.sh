#!/usr/bin/env bash
set -euo pipefail

base=${1:?base commit required}
head=${2:?report commit required}
channel=${3:?channel required}
output=${4:?absolute output directory required}
[[ $channel == stable || $channel == rolling ]]
[[ $output == /* && ! -e $output ]]
[[ $(git rev-parse HEAD) == "$base" ]]
root=$(pwd -P)
[[ -z "$(git status --porcelain --untracked-files=all --ignored=matching)" ]]
python3 -B scripts/benchmark_transition.py verify "$base" "$head"
[[ $(git show "$base:.github/benchmark-transition.json" | jq -er '.version') == 1 ]]

scratch=$(mktemp -d)
image="lopper-report-qualification:run-${GITHUB_RUN_ID:?}-${GITHUB_RUN_ATTEMPT:?}-$channel"
cleanup() {
  docker image rm "$image" >/dev/null 2>&1 || true
  sudo rm -rf -- "$scratch"
}
trap cleanup EXIT
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly
export GOMODCACHE="$scratch/modules"
mkdir -p "$output" "$GOMODCACHE" "$scratch/helpers"
mkdir -p "$scratch/helpers/config/go/telemetry"
printf 'off\n' > "$scratch/helpers/config/go/telemetry/mode"
go mod download
go mod verify
go build -o "$scratch/helpers/benchdelta" ./tools/benchdelta
# Build the selector embedded in the protected shell before exposing any proposed source.
sed -n "/^cat > .*<<'GOEOF';$/,/^GOEOF$/p" scripts/bench-gate.sh | sed '1d;$d' > "$scratch/helpers/benchharness.go"
go build -trimpath -o "$scratch/helpers/benchharness" "$scratch/helpers/benchharness.go"
checkout_snapshot() {
  local checkout=$1 revision=$2
  git -c core.hooksPath=/dev/null clone --quiet --no-local --no-checkout "$root" "$checkout"
  git -C "$checkout" fetch --quiet --no-tags "$root" "$revision"
  git -C "$checkout" -c core.hooksPath=/dev/null checkout --quiet --detach "$revision"
  sudo chown -R root:root "$checkout"
}

# Use the runner's own userspace and toolchain. The container starts with only
# directory mount points and the standard Linux executable/library symlinks.
layout="$scratch/layout"
mkdir -p "$layout"/{usr,etc/alternatives,tmp,go,modules,controller/scripts,helpers,source,out,evidence,startup}
ln -s "$(realpath /usr/bin/awk)" "$layout/etc/alternatives/awk"
ln -s usr/bin "$layout/bin"
ln -s usr/lib "$layout/lib"
ln -s usr/lib64 "$layout/lib64"
tar --numeric-owner --owner=0 --group=0 -C "$layout" -cf - . | docker import - "$image" >/dev/null
sandbox=(--rm --read-only --network none --user 0:0 --cap-drop ALL
  --security-opt no-new-privileges --tmpfs "/tmp:rw,exec,nosuid,nodev,mode=1777"
  -v /usr:/usr:ro -v /etc/ld.so.cache:/etc/ld.so.cache:ro
  -v /etc/passwd:/etc/passwd:ro -v /etc/group:/etc/group:ro
  -v "$root/scripts:/controller/scripts:ro" -v "$scratch/helpers:/helpers:ro"
  -e PATH=/usr/bin:/bin -e HOME=/tmp -e GITHUB_SHA="$base" -e GITHUB_RUN_ID
  -e ImageOS -e ImageVersion)
workload=(--cap-add SETUID --cap-add SETGID --cap-add SETPCAP --cap-add CHOWN
  -v /sys/fs/cgroup:/sys/fs/cgroup:ro -v "$(go env GOROOT):/go:ro" -v "$GOMODCACHE:/modules:ro")
tracing=(--cap-add SYS_PTRACE --cap-add DAC_READ_SEARCH)
startup_command=(python3 -B /controller/scripts/report_startup_qualification.py --channel "$channel")
stock_command=(python3 -B /controller/scripts/report_reference_allocations.py --channel "$channel")

# Each invocation owns its Git checkout and temporary files. Exiting the
# container ends all processes in its PID namespace before the next invocation.
phase_reports="$output/phases"
startup_report="$output/report-startup-$channel"
allocation_report="$output/report-allocations-$channel"
mkdir -p "$phase_reports" "$startup_report" "$allocation_report"
measure_startup() {
  local side=$1 revision=$2
  local checkout="$scratch/startup-$side"
  checkout_snapshot "$checkout" "$revision"
  docker run "${sandbox[@]}" "${workload[@]}" "${tracing[@]}" -v "$checkout:/source:ro" "$image" \
    "${startup_command[@]}" measure --revision "$revision" --side "$side" \
    > "$phase_reports/startup-$side.json"
}

measure_stock() {
  local side=$1 revision=$2 comparison=$3
  local checkout="$scratch/stock-$side" receipt="$phase_reports/$side"
  checkout_snapshot "$checkout" "$revision"
  mkdir "$receipt"
  sudo chown root:root "$receipt"
  # The stock gate registers temporary worktrees in this phase's private clone.
  docker run "${sandbox[@]}" "${workload[@]}" \
    -v "$checkout:/source:ro" -v "$checkout/.git:/source/.git:rw" -v "$receipt:/out:rw" "$image" \
    "${stock_command[@]}" --base-revision "$comparison" measure --revision "$revision" --side "$side"
}
measure_startup base "$base"
measure_stock base "$base" "$base"
measure_startup head "$head"
measure_stock head "$head" "$head"
measure_stock uncertified "$head" "$base"

# The comparison runs with neither report workload present. It receives only
# the baseline source and phase reports, both read-only.
sudo chown root:root "$startup_report" "$allocation_report"
docker run "${sandbox[@]}" -v "$scratch/startup-base:/source:ro" \
  -v "$startup_report:/startup:rw" -v "$phase_reports:/evidence:ro" \
  -v "$allocation_report:/out:rw" "$image" \
  /bin/bash -eu -c '
    python3 -B /controller/scripts/report_startup_qualification.py --channel "$3" compare \
      --base-revision "$1" --head-revision "$2" > /startup/report-startup.json
    python3 -B /controller/scripts/report_reference_allocations.py --channel "$3" \
      --base-revision "$1" compare --head-revision "$2"
  ' report-qualification "$base" "$head" "$channel"
