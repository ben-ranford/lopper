#!/usr/bin/env python3
"""Manage an installed hook without replacing its active executable."""

import argparse
import os
import re
from pathlib import Path
import secrets
import signal
import stat
import subprocess
import sys
import tempfile


KEY = "core.hooksPath"
LOCATION = "lopper.managedHookLocation"
CHECKOUT_HOOKS = ".githooks"
GENERATION = re.compile(r"snapshot-[a-z0-9_]{8}")
CANCELLED = 0


class RefreshError(Exception):
    """Report a conflict or a Git failure without changing a third-party path."""


def interrupt(signum, _frame):
    global CANCELLED
    CANCELLED = signum


def verify_active():
    if CANCELLED:
        raise RefreshError(f"refresh interrupted by signal {CANCELLED}")


def git(*args, missing_ok=False, input_data=None):
    env = dict(os.environ)
    for key in ("GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"):
        env.pop(key, None)
    stdin = subprocess.DEVNULL if input_data is None else None
    completed = subprocess.run(["git", *map(str, args)], env=env, stdin=stdin, input=input_data,
                               stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=10)
    if completed.returncode == 0:
        return completed.stdout
    if missing_ok and completed.returncode == 1 and not completed.stderr:
        return None
    raise RefreshError(os.fsdecode(completed.stderr).strip() or f"git exited {completed.returncode}")


def value(*options):
    result = git("config", *options, "--null", "--get", KEY, missing_ok=True)
    return os.fsdecode(result[:-1]) if result is not None else None


def validate_selection(local, effective):
    current = value()
    if value("--local", "--no-includes") != local or current != effective:
        raise RefreshError("selected core.hooksPath changed before hook update")
    return current


def common_directory():
    output = git("rev-parse", "--path-format=absolute", "--git-common-dir")
    return Path(os.fsdecode(output.removesuffix(b"\n").removesuffix(b"\r")))


def managed_path(directory, root):
    return directory == root or directory.parent == root and GENERATION.fullmatch(directory.name)


def stamp(info, *, across_apis=False):
    # On Windows, path queries can report creation time in st_ctime_ns
    # while open handles report change time. Birth time agrees across both.
    timestamp = info.st_ctime_ns
    if across_apis and os.name == "nt":
        timestamp = getattr(info, "st_birthtime_ns", None)
    return (info.st_dev, info.st_ino, info.st_mode, info.st_size, info.st_mtime_ns, timestamp)


def regular_contents(path):
    before = path.lstat()
    if not stat.S_ISREG(before.st_mode):
        raise RefreshError(f"expected regular file: {path}")
    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0)
    flags |= getattr(os, "O_BINARY", 0)
    with os.fdopen(os.open(path, flags), "rb") as file:
        opened = os.fstat(file.fileno())
        if stamp(opened, across_apis=True) != stamp(before, across_apis=True):
            raise RefreshError(f"file changed while opening: {path}")
        contents = file.read()
        if stamp(os.fstat(file.fileno())) != stamp(opened):
            raise RefreshError(f"file changed while reading: {path}")
    if stamp(path.lstat()) != stamp(before):
        raise RefreshError(f"file changed while reading: {path}")
    return before, contents


def verify_file(path, expected, description):
    actual = regular_contents(path)
    if stamp(actual[0]) != stamp(expected[0]) or actual[1] != expected[1]:
        raise RefreshError(f"{description} changed: {path}")


def set_posix_access(fd, previous, mode):
    if mode & stat.S_IRWXG and os.fstat(fd).st_gid != previous.st_gid:
        os.fchown(fd, -1, previous.st_gid)
    os.fchmod(fd, mode)


def allow_generation_traversal(directory, managed):
    # Git looks up named hooks. A reader needs to traverse the directory,
    # but only the owner needs to enumerate or change its entries.
    previous = managed.stat()
    traverse = previous.st_mode & (stat.S_IXGRP | stat.S_IXOTH)
    fd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        set_posix_access(fd, previous, stat.S_IRWXU | traverse)
    finally:
        os.close(fd)


def edit_selected(config, local, effective, edit, check):
    previous = regular_contents(config)
    validate_selection(local, effective)
    with tempfile.TemporaryDirectory(prefix="lopper-config-", dir=config.parent) as scratch:
        candidate = Path(scratch) / "config"
        candidate.write_bytes(previous[1])
        edit(candidate)
        updated = candidate.read_bytes()
    validate_selection(local, effective)
    verify_active()

    # Reserve Git's canonical lock only for comparing and publishing a fully
    # rendered file. No Git subprocess runs with this lock held.
    lock = config.with_name(config.name + ".lock")
    flags = os.O_CREAT | os.O_EXCL | os.O_WRONLY | getattr(os, "O_BINARY", 0)
    mode = stat.S_IMODE(previous[0].st_mode)
    fd = os.open(lock, flags, mode)
    identity = os.fstat(fd)
    try:
        with os.fdopen(fd, "wb") as output:
            output.write(updated)
            output.flush()
            if os.name != "nt":
                set_posix_access(output.fileno(), previous[0], mode)
            os.fsync(output.fileno())
        check()
        verify_file(config, previous, "local Git config")
        verify_active()
        if not os.path.samestat(lock.lstat(), identity):
            raise RefreshError("local Git config lock changed")
        os.replace(lock, config)
    finally:
        try:
            if os.path.samestat(lock.lstat(), identity):
                lock.unlink()
        except FileNotFoundError:
            pass


def stage_activation(candidate, selected):
    scoped = git("config", "--null", "--show-scope", "--get", KEY, missing_ok=True)
    if scoped is not None and scoped.partition(b"\0")[0] in (b"worktree", b"command"):
        raise RefreshError("higher-priority core.hooksPath prevents shared hook activation")

    # Git's --add can insert into an earlier [core] section before a
    # later include. Append a Git-encoded section after all local entries.
    activation = candidate.with_name("activation")
    git("config", "--file", activation, "--add", KEY, selected)
    with candidate.open("ab") as output:
        output.write(b"\n\n" + activation.read_bytes())
    if value("--file", candidate, "--no-includes") != selected:
        raise RefreshError("candidate config does not select the new hook")


def location_receipt(contents, directory):
    # Hash the same immutable bytes sent to the new executable. Git chooses
    # the repository's object format.
    digest = git("hash-object", "--stdin", input_data=contents).decode("ascii").strip()
    return f"{digest}:{directory}"


def set_location(config, receipt):
    git("config", "--file", config, "--no-includes", "--replace-all", LOCATION, receipt)


def refresh_location_receipt(config, selected, contents, check):
    receipt = location_receipt(contents, selected)
    recorded = git("config", "--file", config, "--no-includes", "--null", "--get-all",
                   LOCATION, missing_ok=True)
    if recorded != os.fsencode(receipt) + b"\0":
        edit_selected(config, selected, selected, lambda candidate: set_location(candidate, receipt), check)


def retire_owned_selection(candidate, config, selected, contents):
    record = git("config", "--file", candidate, "--no-includes", "--null", "--get-all",
                 LOCATION, missing_ok=True)
    if record != os.fsencode(location_receipt(contents, selected)) + b"\0":
        return
    direct = git("config", "--file", candidate, "--no-includes", "--null", "--get-all",
                 KEY, missing_ok=True)
    encoded = os.fsencode(selected)
    if direct is None or direct.split(b"\0")[:-1].count(encoded) != 1:
        return
    # An include can select the same string without proving the direct entry owns the selection.
    active = git("config", "--null", "--show-origin", "--get", KEY)
    origin, _, effective = active.partition(b"\0")
    if (effective == encoded + b"\0" and origin.startswith(b"file:") and
            os.path.samefile(os.fsdecode(origin[5:]), config)):
        git("config", "--file", candidate, "--no-includes", "--fixed-value", "--unset", KEY, selected)


def new_generation(managed):
    while True:
        directory = managed / ("snapshot-" + secrets.token_hex(4))
        try:
            directory.mkdir(mode=0o700)
            return directory
        except FileExistsError:
            continue


def refresh(local, effective):
    common = common_directory()
    managed = common / "lopper-hooks"
    current = validate_selection(local, effective)
    old_dir = managed if not current or current == CHECKOUT_HOOKS else Path(current)
    if not managed_path(old_dir, managed) or managed.is_symlink() or old_dir.is_symlink():
        raise RefreshError("refusing to refresh an unsafe managed hook path")
    prior = old_dir / "pre-commit"
    prior_record = regular_contents(prior)
    if os.name != "nt" and not prior_record[0].st_mode & 0o111:
        raise RefreshError(f"installed hook is not executable: {prior}")
    _, source_contents = regular_contents(Path(CHECKOUT_HOOKS) / "pre-commit")

    def check():
        verify_file(prior, prior_record, "installed hook")

    config = common / "config"
    if local == effective == old_dir.as_posix() and prior_record[1] == source_contents:
        refresh_location_receipt(config, local, source_contents, check)
        return local

    def edit(candidate):
        if local == effective == old_dir.as_posix():
            retire_owned_selection(candidate, config, local, prior_record[1])
        stage_activation(candidate, selected)
        set_location(candidate, receipt)

    verify_active()
    directory = new_generation(managed)
    hook = directory / "pre-commit"
    selected = directory.as_posix()
    committed = False
    identity = None
    try:
        receipt = location_receipt(source_contents, selected)
        with hook.open("xb") as output:
            identity = os.fstat(output.fileno())
            output.write(source_contents)
            output.flush()
            if os.name != "nt":
                set_posix_access(output.fileno(), prior_record[0], prior_record[0].st_mode & 0o555)
            os.fsync(output.fileno())
        if os.name != "nt":
            allow_generation_traversal(directory, managed)
        published = regular_contents(hook)
        if published[1] != source_contents:
            raise RefreshError("published hook differs from the reviewed source")

        def check_generation():
            check()
            verify_file(hook, published, "published hook")

        edit_selected(config, local, effective, edit, check_generation)
        committed = True
        check()
        verify_active()
        if value() != selected:
            raise RefreshError("effective core.hooksPath changed after refresh")
        return selected
    finally:
        if not committed:
            discard_unpublished_hook(hook, identity)


def discard_unpublished_hook(hook, identity):
    try:
        if identity is not None and os.path.samestat(hook.lstat(), identity):
            hook.unlink()
    except FileNotFoundError:
        pass
    except OSError as exc:
        print(f"Retaining unpublished hook {hook}: {exc}", file=sys.stderr)
    try:
        hook.parent.rmdir()
    except OSError as exc:
        print(f"Retaining unpublished hook directory {hook.parent}: {exc}", file=sys.stderr)


def uninstall(local):
    common = common_directory()
    effective = value()
    managed = common / "lopper-hooks"
    if local != CHECKOUT_HOOKS and not managed_path(Path(local), managed):
        raise RefreshError("refusing to uninstall a path outside the managed snapshot root")

    def edit(candidate):
        current = git("config", "--file", candidate, "--null", "--get-all", KEY, missing_ok=True)
        if current is None:
            raise RefreshError("local managed hook entries disappeared")
        for encoded in dict.fromkeys(current.split(b"\x00")[:-1]):
            path = os.fsdecode(encoded)
            if path == CHECKOUT_HOOKS or managed_path(Path(path), managed):
                git("config", "--file", candidate, "--fixed-value", "--unset-all", KEY, path)
        if git("config", "--file", candidate, "--no-includes", "--get", LOCATION, missing_ok=True) is not None:
            git("config", "--file", candidate, "--no-includes", "--unset-all", LOCATION)

    edit_selected(common / "config", local, effective, edit, verify_active)
    verify_active()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    update = actions.add_parser("refresh")
    update.add_argument("--local")
    update.add_argument("--effective")
    remove = actions.add_parser("uninstall")
    remove.add_argument("--local", required=True)
    args = parser.parse_args()
    for name in ("SIGHUP", "SIGINT", "SIGTERM"):
        if hasattr(signal, name):
            signal.signal(getattr(signal, name), interrupt)
    try:
        if args.action == "refresh":
            print(refresh(args.local, args.effective))
        else:
            uninstall(args.local)
    except (RefreshError, OSError, subprocess.TimeoutExpired) as exc:
        print(f"Unable to {args.action} managed hook: {exc}", file=sys.stderr)
        return 128 + CANCELLED if CANCELLED else 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
