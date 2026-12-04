"""Restore the shared hook setting after the Git common directory moves."""

import os
from pathlib import Path
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time


RECEIPT = 'lopper.managedHookLocation'
HOOKS_PATH = 'core.hooksPath'
GENERATION = re.compile(r'snapshot-[a-z0-9_]{8}')
GIT_TIMEOUT = 30
GIT_WAIT_SLICE = 0.1
interrupted_by = None


def record_interruption(signum, _frame):
    # A signal may arrive during lock acquisition or cleanup.
    global interrupted_by
    if interrupted_by is None:
        interrupted_by = signum


def check_interruption():
    if interrupted_by is not None:
        print(f'Cannot repair managed hooks: interrupted by {signal.Signals(interrupted_by).name}',
              file=sys.stderr)
        sys.exit(128 + interrupted_by)


def git_output(process):
    deadline = time.monotonic() + GIT_TIMEOUT
    while True:
        check_interruption()
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise subprocess.TimeoutExpired(process.args, GIT_TIMEOUT)
        try:
            output, _ = process.communicate(timeout=min(remaining, GIT_WAIT_SLICE))
            return output
        except subprocess.TimeoutExpired:
            continue


def run_git(*args):
    check_interruption()
    with subprocess.Popen(['git', *args], stdout=subprocess.PIPE) as process:
        try:
            output = git_output(process)
        finally:
            if process.poll() is None:
                process.kill()
    check_interruption()
    return subprocess.CompletedProcess(process.args, process.returncode, output)


def git(*args):
    result = run_git(*args)
    result.check_returncode()
    return result.stdout


def config_values(*args):
    result = run_git('config', '--null', *args)
    if result.returncode == 1 and not result.stdout:
        return []
    result.check_returncode()
    return [os.fsdecode(value) for value in result.stdout.split(b'\0')[:-1]]


def shared_location(config, managed):
    records = config_values('--file', config, '--no-includes', '--get-all', RECEIPT)
    if len(records) != 1:
        raise ValueError('expected one location record from a reviewed hook installation')
    digest, separator, previous = records[0].partition(':')
    old = Path(previous)
    if not separator or not old.is_absolute():
        raise ValueError('managed hook does not match its recorded installation')
    if old.name == managed.name:
        destination = managed
    elif old.parent.name == managed.name and GENERATION.fullmatch(old.name):
        destination = managed / old.name
    else:
        raise ValueError('recorded hook path is outside the managed generation layout')
    selected = destination.as_posix()
    hook = destination / 'pre-commit'
    if (not stat.S_ISDIR(managed.lstat().st_mode) or not stat.S_ISDIR(destination.lstat().st_mode) or
            not stat.S_ISREG(hook.lstat().st_mode) or not os.access(hook, os.X_OK)):
        raise ValueError('expected a regular executable managed hook in the shared Git directory')
    observed = git('hash-object', '--no-filters', '--', hook).decode('ascii').strip()
    if digest != observed:
        raise ValueError('managed hook does not match its recorded installation')
    local = config_values('--file', config, '--no-includes', '--get-all', HOOKS_PATH)
    if not local or local[-1] != previous or local.count(previous) != 1 or (previous != selected and selected in local):
        raise ValueError('shared hook setting does not match the recorded location')
    # Worktree-specific settings and includes keep their original precedence.
    active = config_values('--show-origin', '--get', HOOKS_PATH)
    if (len(active) != 2 or active[1] != previous or not active[0].startswith('file:') or
            not os.path.samefile(active[0][5:], config)):
        raise ValueError('the effective hook setting is outside the shared configuration')
    return previous, selected, digest


def release_lock(lock, held):
    identity = os.fstat(held.fileno())
    # Keep the owned inode live until unlink, except where Windows requires closing first.
    if os.name == 'nt':
        held.close()
    try:
        current = lock.lstat()
    except FileNotFoundError:
        return
    if os.path.samestat(identity, current):
        lock.unlink(missing_ok=True)


def preserve_config_access(candidate, original):
    if os.name != 'nt' and candidate.stat().st_gid != original.st_gid:
        os.chown(candidate, -1, original.st_gid)
    os.chmod(candidate, stat.S_IMODE(original.st_mode))


def repair():
    common = Path(os.fsdecode(git('rev-parse', '--path-format=absolute', '--git-common-dir').rstrip(b'\r\n')))
    managed = common / 'lopper-hooks'
    config = common / 'config'
    lock = config.with_name('config.lock')
    # Cooperate with Git's own config writers throughout the read and replacement.
    check_interruption()
    with lock.open('xb') as held:
        try:
            check_interruption()
            original = config.lstat()
            if not stat.S_ISREG(original.st_mode):
                raise ValueError('shared Git configuration must be a regular file')
            previous, selected, digest = shared_location(config, managed)
            if previous == selected:
                return
            with tempfile.TemporaryDirectory(prefix='lopper-hook-repair-', dir=common) as work:
                saved = Path(work) / 'original'
                candidate = Path(work) / 'candidate'
                shutil.copy2(config, saved)
                shutil.copy2(saved, candidate)
                for key, old, new in ((HOOKS_PATH, previous, selected),
                                      (RECEIPT, digest + ':' + previous, digest + ':' + selected)):
                    git('config', '--file', candidate, '--no-includes', '--fixed-value',
                        '--replace-all', key, new, old)
                if (not os.path.samestat(original, config.lstat()) or
                        saved.read_bytes() != config.read_bytes() or
                        shared_location(config, managed) != (previous, selected, digest) or
                        not os.path.samestat(os.fstat(held.fileno()), lock.lstat())):
                    raise ValueError('shared config or repair lock changed during repair')
                preserve_config_access(candidate, original)
                check_interruption()
                os.replace(candidate, config)
        finally:
            release_lock(lock, held)
    check_interruption()
    print('Restored the managed hook location in the shared Git configuration.')


if __name__ == '__main__':
    for name in ('SIGHUP', 'SIGINT', 'SIGTERM'):
        if hasattr(signal, name):
            signal.signal(getattr(signal, name), record_interruption)
    try:
        repair()
        check_interruption()
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        sys.exit(f'Cannot repair managed hooks: {error}')
