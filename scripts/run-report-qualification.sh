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
for side in before after; do
  revision=$base
  if [[ $side == after ]]; then revision=$head; fi
  git -c core.hooksPath=/dev/null clone --quiet --no-local --no-checkout "$root" "$scratch/$side"
  git -C "$scratch/$side" fetch --quiet --no-tags "$root" "$revision"
  git -C "$scratch/$side" -c core.hooksPath=/dev/null checkout --quiet --detach "$revision"
done

# Use the runner's own userspace and toolchain. The container starts with only
# directory mount points and the standard Linux executable/library symlinks.
layout="$scratch/layout"
mkdir -p "$layout"/{usr,etc/alternatives,tmp,go,modules,controller/scripts,helpers,before,after,out}
ln -s "$(realpath /usr/bin/awk)" "$layout/etc/alternatives/awk"
ln -s usr/bin "$layout/bin"
ln -s usr/lib "$layout/lib"
ln -s usr/lib64 "$layout/lib64"
tar --numeric-owner --owner=0 --group=0 -C "$layout" -cf - . | docker import - "$image" >/dev/null
sandbox=(--rm --read-only --network none --user 0:0 --cap-drop ALL
  --cap-add SETUID --cap-add SETGID --cap-add SETPCAP --cap-add SYS_PTRACE --cap-add DAC_READ_SEARCH --cap-add CHOWN
  --security-opt no-new-privileges --tmpfs "/tmp:rw,exec,nosuid,nodev,mode=1777"
  -v /usr:/usr:ro -v /etc/ld.so.cache:/etc/ld.so.cache:ro
  -v /etc/passwd:/etc/passwd:ro -v /etc/group:/etc/group:ro
  -v /sys/fs/cgroup:/sys/fs/cgroup:ro
  -v "$(go env GOROOT):/go:ro" -v "$GOMODCACHE:/modules:ro"
  -v "$root/scripts:/controller/scripts:ro" -v "$scratch/helpers:/helpers:ro" -v "$output:/out:rw"
  -e PATH=/usr/bin:/bin -e HOME=/tmp -e GITHUB_SHA="$base" -e GITHUB_RUN_ID
  -e ImageOS -e ImageVersion)
# Only the controller needs to register and remove stock-gate temporary worktrees.
for side in before after; do
  sudo chown -R root:root "$scratch/$side"
  sandbox+=(-v "$scratch/$side:/$side:ro" -v "$scratch/$side/.git:/$side/.git:rw")
done
sudo chown root:root "$output"
docker run "${sandbox[@]}" "$image" /bin/bash -eu -c '
  mkdir -p "/out/report-startup-$3"
  go=/controller/scripts/report-qualification-go
  export PYTHONDONTWRITEBYTECODE=1
  args=(--go "$go" --base /before --base-revision "$1" --head /after --head-revision "$2" --channel "$3")
  receipt="/out/report-startup-$3/report-startup.json"
  python3 -B /controller/scripts/report_startup_qualification.py "${args[@]}" > "$receipt"
  python3 -B /controller/scripts/report_reference_allocations.py "${args[@]}" --startup "$receipt" --output "/out/report-allocations-$3"
' report-qualification "$base" "$head" "$channel"
