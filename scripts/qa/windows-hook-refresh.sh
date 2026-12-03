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
mkdir -p "$root/bin" "$root/tmp"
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

initialize_fixture() {
    local fixture=$1
    local file
    mkdir -p "$root/$fixture"
    cd "$root/$fixture"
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
}

install_fixture() {
    "$make" hooks-install
    previous=$("$git" config --local --get core.hooksPath)
    previous_dir=$(cygpath -u -- "$previous")
    test -n "$previous"
    test "$("$git" config --get core.hooksPath)" = "$previous"
    cmp "$root/original" "$previous_dir/pre-commit"
}

assert_snapshots() {
    cmp "$root/original" "$previous_dir/pre-commit"
    cmp .githooks/pre-commit "$current_dir/pre-commit"
}

refresh_fixture() {
    printf '\n# Windows refresh fixture.\n' >> .githooks/pre-commit
    "$make" hooks-install
    current=$("$git" config --local --get core.hooksPath)
    current_dir=$(cygpath -u -- "$current")
    test "$current" != "$previous"
    if ! [[ "$current" =~ /lopper-hooks/snapshot-[0-9a-f]{8}$ ]]; then
        printf 'Unexpected refreshed hook directory: %s\n' "$current" >&2
        return 1
    fi
    test "$("$git" config --get core.hooksPath)" = "$current"
    assert_snapshots
}

assert_retained_after_uninstall() {
    local selection_status=0
    "$git" config --local --get core.hooksPath || selection_status=$?
    test "$selection_status" -eq 1
    test "$("$git" config --local --get qa.sentinel)" = 'retain this configuration'
    assert_snapshots
}

initialize_fixture fixture
printf 'CASE initial install\n'
install_fixture
printf 'CASE changed refresh selects a new eight-digit generation\n'
refresh_fixture
printf 'CASE unchanged refresh retains the selected generation\n'
"$make" hooks-install
test "$("$git" config --get core.hooksPath)" = "$current"
assert_snapshots
printf 'CASE uninstall retains both snapshots\n'
"$make" hooks-uninstall
assert_retained_after_uninstall
printf 'CASE repeated uninstall retains both snapshots\n'
"$make" hooks-uninstall
assert_retained_after_uninstall

initialize_fixture include-fixture
printf 'CASE changed refresh selects after an ordinary relative config include\n'
install_fixture
"$git" config --file .git/team.config --add core.hooksPath "$previous"
"$git" config --local --add include.path team.config
cp .git/team.config "$root/original-include"
test "$("$git" config --includes --show-origin --get core.hooksPath)" = $'file:.git/team.config\t'"$previous"
refresh_fixture
cmp "$root/original-include" .git/team.config
test "$("$git" config --includes --show-origin --get core.hooksPath)" = $'file:.git/config\t'"$current"
printf 'CASE unchanged refresh preserves the shared selection and relative include\n'
"$make" hooks-install
test "$("$git" config --get core.hooksPath)" = "$current"
cmp "$root/original-include" .git/team.config
assert_snapshots
printf 'CASE uninstall preserves the relative include and both snapshots\n'
"$make" hooks-uninstall
assert_retained_after_uninstall
cmp "$root/original-include" .git/team.config
test "$("$git" config --get core.hooksPath)" = "$previous"

initialize_fixture worktree-fixture
printf 'CASE worktree selection conflict preserves shared configuration\n'
install_fixture
"$git" config --local extensions.worktreeConfig true
"$git" config --worktree core.hooksPath "$previous"
cp .git/config "$root/original-config"
printf '\n# Windows worktree fixture.\n' >> .githooks/pre-commit
if "$make" hooks-install > "$root/worktree-refresh.log" 2>&1; then
    printf 'Expected worktree selection conflict.\n' >&2
    exit 1
fi
grep -F 'higher-priority core.hooksPath prevents shared hook activation' "$root/worktree-refresh.log"
cmp "$root/original-config" .git/config
cmp "$root/original" "$previous_dir/pre-commit"
test "$("$git" config --get core.hooksPath)" = "$previous"
initialize_fixture execution-fixture
printf 'CASE Git executes both saved and current hook selections after refresh\n'
printf '#!/bin/sh\necho previous-generation\n' > .githooks/pre-commit
"$make" hooks-install
saved_selection=$("$git" config --get core.hooksPath)
printf '#!/bin/sh\necho current-generation\n' > .githooks/pre-commit
"$make" hooks-install
test "$("$git" -c "core.hooksPath=$saved_selection" hook run pre-commit 2>&1)" = previous-generation
test "$("$git" hook run pre-commit 2>&1)" = current-generation

printf 'PASS native Windows managed hook selection and lifecycle for %s\n' "$EXPECTED_SUBJECT"
