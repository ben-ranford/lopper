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
test -z "$(git status --porcelain --untracked-files=all --ignored=matching)"
python3 -B scripts/benchmark_transition.py verify "$base" "$head"
test "$(git show "$base:.github/benchmark-transition.json" | jq -er '.version')" = 1

scratch=$(mktemp -d)
trap 'sudo rm -rf -- "$scratch"' EXIT
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly
export GOMODCACHE="$scratch/modules"
mkdir -p "$output" "$GOMODCACHE" "$scratch/helpers"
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

sandbox=(--die-with-parent --new-session --unshare-pid --unshare-net --unshare-ipc --unshare-uts --unshare-cgroup-try --clearenv
  --cap-add CAP_SETUID --cap-add CAP_SETGID --cap-add CAP_SETPCAP --cap-add CAP_SYS_PTRACE --cap-add CAP_CHOWN
  --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/lib /lib --symlink usr/lib64 /lib64
  --ro-bind /etc/ld.so.cache /etc/ld.so.cache --ro-bind /etc/passwd /etc/passwd --ro-bind /etc/group /etc/group
  --proc /proc --dev /dev --ro-bind /sys/fs/cgroup /sys/fs/cgroup
  --ro-bind /sys/kernel/mm/transparent_hugepage /sys/kernel/mm/transparent_hugepage
  --tmpfs /tmp --ro-bind "$(go env GOROOT)" /go --ro-bind "$GOMODCACHE" /modules
  --ro-bind "$root/scripts" /controller/scripts --ro-bind "$scratch/helpers" /helpers
  --bind "$output" /out --setenv PATH /usr/bin:/bin --setenv HOME /tmp
  --setenv GITHUB_SHA "$base" --setenv GITHUB_RUN_ID "${GITHUB_RUN_ID:?}"
  --setenv ImageOS "${ImageOS:?}" --setenv ImageVersion "${ImageVersion:?}"
  --setenv GIT_CONFIG_COUNT 1 --setenv GIT_CONFIG_KEY_0 safe.directory --setenv GIT_CONFIG_VALUE_0 '*')
# Only the controller needs to register and remove stock-gate temporary worktrees.
for side in before after; do
  sudo chown -R root:root "$scratch/$side"
  sandbox+=(--ro-bind "$scratch/$side" "/$side" --bind "$scratch/$side/.git" "/$side/.git")
done
sudo chown root:root "$output"
sudo bwrap "${sandbox[@]}" -- /bin/bash -eu -c '
  chmod 1777 /tmp
  mkdir -p "/out/report-startup-$3"
  go=/controller/scripts/report-qualification-go
  export PYTHONDONTWRITEBYTECODE=1
  args=(--go "$go" --base /before --base-revision "$1" --head /after --head-revision "$2" --channel "$3")
  receipt="/out/report-startup-$3/report-startup.json"
  python3 -B /controller/scripts/report_startup_qualification.py "${args[@]}" > "$receipt"
  python3 -B /controller/scripts/report_reference_allocations.py "${args[@]}" --startup "$receipt" --output "/out/report-allocations-$3"
' report-qualification "$base" "$head" "$channel"
