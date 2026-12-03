#!/usr/bin/env bash

set -euo pipefail

case "$(uname -s)" in
    MSYS_NT-*) ;;
    *) printf 'Expected a native Windows MSYS2 runtime.\n' >&2; exit 1 ;;
esac
root=$(cygpath -u -- "$QA_ROOT")
subject=$(cygpath -u -- "$QA_SUBJECT")
git=$(cygpath -u -- "$QA_GIT")
make=$(cygpath -u -- "$QA_MAKE")
go=$(cygpath -u -- "$QA_GO")
QA_PYTHON_EXEC=$(cygpath -u -- "$QA_PYTHON")
export QA_PYTHON_EXEC
git_dir=$(dirname "$git")
go_dir=$(dirname "$go")
export PATH="$git_dir:$go_dir:$root/bin:$root/usr/bin:/usr/bin:/bin"
export GIT_CONFIG_NOSYSTEM=1
GIT_CONFIG_GLOBAL=$(cygpath -m -- "$root/global.gitconfig")
export GIT_CONFIG_GLOBAL
unset GIT_CONFIG GIT_CONFIG_PARAMETERS GIT_CONFIG_COUNT MAKEFLAGS MAKEFILES BASH_ENV ENV
mkdir -p "$root/bin" "$root/tmp" "$root/fixture"
export TMPDIR="$root/tmp"
touch "$root/global.gitconfig"
cat > "$root/bin/python3" <<'PYTHON3'
#!/usr/bin/env bash
exec "$QA_PYTHON_EXEC" "$@"
PYTHON3
chmod 755 "$root/bin/python3"
test "$(command -v git)" = "$git" || test "$(command -v git).exe" = "$git"
"$git" --version | grep -E 'git version .*\.windows\.'
"$go" version | grep -F 'go version go1.27.4 windows/amd64'
"$make" --version | head -n 1
cmp --version | head -n 1
python3 -c 'import platform, sys; assert platform.python_implementation() == "CPython" and sys.platform == "win32"; print(platform.python_version(), sys.platform)'
printf 'Verified subject %s\n' "$("$git" -C "$subject" rev-parse HEAD)"
test "$("$git" -C "$subject" rev-parse HEAD)" = "$EXPECTED_SUBJECT"

cd "$root/fixture"
"$git" init -q
"$git" config --local user.name 'Hook fixture'
"$git" config --local user.email 'hook-fixture@example.test'
"$git" config --local qa.sentinel 'retain this configuration'
mkdir -p scripts .githooks
for file in Makefile .githooks/pre-commit scripts/hook-config-preflight.sh scripts/refresh-hook-snapshot.py scripts/cleanup-hook-snapshot.sh; do
    "$git" -C "$subject" cat-file blob "$EXPECTED_SUBJECT:$file" > "$file"
done
chmod 755 .githooks/pre-commit
cp .githooks/pre-commit "$root/original"

printf 'CASE initial install\n'
"$make" hooks-install
previous=$("$git" config --local --get core.hooksPath)
previous_dir=$(cygpath -u -- "$previous")
test -n "$previous"
cmp "$root/original" "$previous_dir/pre-commit"

printf 'CASE read-only native metadata diagnostic\n'
printf 'ordinary fixture content\n' > "$root/regular.txt"
python3 - "$previous/pre-commit" "$root/regular.txt" <<'PYTHON'
import json
import os
import pathlib
import sys

fields = ("st_dev", "st_ino", "st_mode", "st_size", "st_mtime_ns", "st_ctime_ns",
          "st_birthtime_ns", "st_file_attributes", "st_reparse_tag")
for label, name in zip(("installed hook", "ordinary file"), sys.argv[1:], strict=True):
    path = pathlib.Path(name)
    before = path.lstat()
    with path.open("rb") as first, path.open("rb") as second:
        opened = os.fstat(first.fileno())
        stat = path.stat()
        snapshots = {"path_lstat": before, "path_stat": stat, "fd_fstat": opened,
                     "path_lstat_after_open": path.lstat()}
        print("Native file evidence", label, json.dumps({
            **{name: {field: getattr(snapshot, field, None) for field in fields}
               for name, snapshot in snapshots.items()},
            "samestat": os.path.samestat(before, opened),
            "sameopenfile": os.path.sameopenfile(first.fileno(), second.fileno()),
        }, sort_keys=True))
PYTHON

printf 'CASE changed refresh\n'
printf '\n# Windows refresh fixture.\n' >> .githooks/pre-commit
"$make" hooks-install
current=$("$git" config --local --get core.hooksPath)
current_dir=$(cygpath -u -- "$current")
test "$current" != "$previous"
case "$current" in
    */lopper-hooks/snapshot-*) ;;
    *) printf 'Unexpected refreshed hook directory: %s\n' "$current" >&2; exit 1 ;;
esac
cmp "$root/original" "$previous_dir/pre-commit"
cmp .githooks/pre-commit "$current_dir/pre-commit"

printf 'CASE unchanged refresh\n'
"$make" hooks-install
test "$("$git" config --local --get core.hooksPath)" = "$current"

printf 'CASE uninstall and retain existing snapshots\n'
assert_uninstalled() {
    local selection_status=0
    "$git" config --local --get core.hooksPath || selection_status=$?
    test "$selection_status" -eq 1
    test "$("$git" config --local --get qa.sentinel)" = 'retain this configuration'
    cmp "$root/original" "$previous_dir/pre-commit"
    cmp .githooks/pre-commit "$current_dir/pre-commit"
}
"$make" hooks-uninstall
assert_uninstalled

printf 'CASE repeated uninstall preserves both snapshots\n'
"$make" hooks-uninstall
assert_uninstalled
printf 'PASS native Windows hook install, changed refresh, unchanged refresh and repeated uninstall for %s\n' "$EXPECTED_SUBJECT"
