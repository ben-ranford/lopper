#!/usr/bin/env python3
"""Manage an installed hook without replacing its active executable."""

import argparse
from contextlib import contextmanager
import hashlib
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


def git(*args, missing_ok=False):
    env = dict(os.environ)
    for key in ("GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"):
        env.pop(key, None)
    completed = subprocess.run(["git", *map(str, args)], env=env, stdin=subprocess.DEVNULL,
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
    mode = stat.S_IMODE(previous[0].st_mode)
    with config_lock(config, mode) as (output, publish, _):
        with output:
            output.write(updated)
            output.flush()
            if os.name != "nt":
                set_posix_access(output.fileno(), previous[0], mode)
            os.fsync(output.fileno())
        check()
        verify_file(config, previous, "local Git config")
        verify_active()
        publish()


@contextmanager
def config_lock(config, mode=0o600):
    lock = config.with_name(config.name + ".lock")
    flags = os.O_CREAT | os.O_EXCL | os.O_WRONLY | getattr(os, "O_BINARY", 0)
    fd = os.open(lock, flags, mode)
    identity = os.fstat(fd)
    published = False

    def verify():
        if not os.path.samestat(lock.lstat(), identity):
            raise RefreshError("local Git config lock changed")

    def publish():
        nonlocal published
        verify()
        os.replace(lock, config)
        published = True

    try:
        with os.fdopen(fd, "wb") as output:
            yield output, publish, verify
    finally:
        if not published:
            try:
                if os.path.samestat(lock.lstat(), identity):
                    lock.unlink()
            except FileNotFoundError:
                pass


def legacy_cleanup_audit(managed):
    if managed.is_symlink() or not managed.is_dir():
        raise RefreshError("expected a managed hook directory")
    digest = hashlib.sha256()
    config = regular_contents(managed.parent / "config")
    hook = regular_contents(managed / "pre-commit")
    for info, contents in (config, hook):
        digest.update(repr(stamp(info)).encode("ascii"))
        digest.update(hashlib.sha256(contents).digest())
    return digest.hexdigest(), hashlib.sha256(hook[1]).hexdigest()


def cleanup_legacy(managed, expected, identity):
    if not re.fullmatch(r"\d+:\d+", identity, re.ASCII):
        raise RefreshError("invalid audited hook identity")
    with config_lock(managed.parent / "config") as (output, _, verify_lock):
        output.close()
        if any(entry.name.startswith("snapshot-") for entry in managed.iterdir()):
            return
        token, hook_digest = legacy_cleanup_audit(managed)
        if token != expected:
            raise RefreshError("managed hook or Git config changed during cleanup")
        verify_active()
        verify_lock()
        # Keep the configuration lock until the audited directory entry has
        # been claimed and checked. Both uninstall paths use the same routine.
        library = Path(__file__).with_name("hook-config-preflight.sh").resolve()
        completed = subprocess.run(
            ["sh", "-ec", '. "$1"; claim_hook_snapshot "$2" "$3" "$4"', "cleanup-legacy",
             library.as_posix(), managed.as_posix(), identity, hook_digest], stdin=subprocess.DEVNULL)
        if completed.returncode:
            return completed.returncode if completed.returncode > 0 else 128 - completed.returncode
        verify_active()
        return 0


def guard_legacy_cleanup(expected, identity):
    managed = common_directory() / "lopper-hooks"
    if expected is None:
        token, _ = legacy_cleanup_audit(managed)
        print(token)
    else:
        if not identity:
            raise RefreshError("missing audited hook identity")
        return cleanup_legacy(managed, expected, identity)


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
    if local == effective == old_dir.as_posix() and prior_record[1] == source_contents:
        return old_dir.as_posix()

    def check():
        verify_file(prior, prior_record, "installed hook")

    def edit(candidate):
        stage_activation(candidate, selected)

    verify_active()
    directory = new_generation(managed)
    hook = directory / "pre-commit"
    selected = directory.as_posix()
    committed = False
    identity = None
    try:
        with hook.open("xb") as output:
            identity = os.fstat(output.fileno())
            output.write(source_contents)
            output.flush()
            if os.name != "nt":
                set_posix_access(output.fileno(), prior_record[0], prior_record[0].st_mode & 0o555)
            os.fsync(output.fileno())
        if os.name != "nt":
            allow_generation_traversal(directory, managed)
        edit_selected(common / "config", local, effective, edit, check)
        committed = True
        report_activation(selected)
        return selected
    finally:
        if not committed:
            discard_unpublished_hook(hook, identity)


def report_activation(selected):
    try:
        verify_active()
        effective = value()
    except (RefreshError, OSError, subprocess.TimeoutExpired) as exc:
        raise RefreshError(f"shared core.hooksPath was updated; cannot verify this worktree's selection: {exc}") from exc
    if effective != selected:
        print("Shared core.hooksPath was updated; this worktree selects a different hook", file=sys.stderr)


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
    cleanup = actions.add_parser("cleanup-legacy")
    cleanup.add_argument("--expected")
    cleanup.add_argument("--identity")
    args = parser.parse_args()
    for name in ("SIGHUP", "SIGINT", "SIGTERM"):
        if hasattr(signal, name):
            signal.signal(getattr(signal, name), interrupt)
    try:
        if args.action == "refresh":
            print(refresh(args.local, args.effective))
        elif args.action == "uninstall":
            uninstall(args.local)
        else:
            return guard_legacy_cleanup(args.expected, args.identity)
    except (RefreshError, OSError, subprocess.TimeoutExpired) as exc:
        print(f"Unable to {args.action} managed hook: {exc}", file=sys.stderr)
        return 128 + CANCELLED if CANCELLED else 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
