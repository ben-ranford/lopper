"""Restore the shared hook setting after the Git common directory moves."""

import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile


RECEIPT = 'lopper.managedHookLocation'
HOOKS_PATH = 'core.hooksPath'


def git(*args):
    return subprocess.check_output(['git', *args], timeout=30)


def config_values(*args):
    result = subprocess.run(['git', 'config', '--null', *args], stdout=subprocess.PIPE,
                            check=False, timeout=30)
    if result.returncode == 1 and not result.stdout:
        return []
    result.check_returncode()
    return [os.fsdecode(value) for value in result.stdout.split(b'\0')[:-1]]


def shared_location(config, managed):
    hook = Path(managed) / 'pre-commit'
    if (not stat.S_ISDIR(hook.parent.lstat().st_mode) or
            not stat.S_ISREG(hook.lstat().st_mode) or not os.access(hook, os.X_OK)):
        raise ValueError('expected a regular executable managed hook in the shared Git directory')
    records = config_values('--file', config, '--no-includes', '--get-all', RECEIPT)
    if len(records) != 1:
        raise ValueError('expected one location record from a reviewed hook installation')
    digest, separator, previous = records[0].partition(':')
    observed = git('hash-object', '--no-filters', '--', hook).decode('ascii').strip()
    if not separator or not os.path.isabs(previous) or digest != observed:
        raise ValueError('managed hook does not match its recorded installation')
    local = config_values('--file', config, '--no-includes', '--get-all', HOOKS_PATH)
    if not local or local[-1] != previous or local.count(previous) != 1 or (previous != managed and managed in local):
        raise ValueError('shared hook setting does not match the recorded location')
    # Worktree-specific settings and includes keep their original precedence.
    active = config_values('--show-origin', '--get', HOOKS_PATH)
    if (len(active) != 2 or active[1] != previous or not active[0].startswith('file:') or
            not os.path.samefile(active[0][5:], config)):
        raise ValueError('the effective hook setting is outside the shared configuration')
    return previous, digest


def repair():
    common = os.fsdecode(git('rev-parse', '--path-format=absolute', '--git-common-dir').rstrip(b'\r\n'))
    managed = common.rstrip('/') + '/lopper-hooks'
    config = Path(common) / 'config'
    lock = config.with_name('config.lock')
    # Cooperate with Git's own config writers throughout the read and replacement.
    with lock.open('xb') as held:
        try:
            original = config.lstat()
            if not stat.S_ISREG(original.st_mode):
                raise ValueError('shared Git configuration must be a regular file')
            previous, digest = shared_location(config, managed)
            if previous == managed:
                return
            with tempfile.TemporaryDirectory(prefix='lopper-hook-repair-', dir=common) as work:
                saved = Path(work) / 'original'
                candidate = Path(work) / 'candidate'
                shutil.copy2(config, saved)
                shutil.copy2(saved, candidate)
                for key, old, new in ((HOOKS_PATH, previous, managed),
                                      (RECEIPT, digest + ':' + previous, digest + ':' + managed)):
                    git('config', '--file', candidate, '--no-includes', '--fixed-value',
                        '--replace-all', key, new, old)
                if (not os.path.samestat(original, config.lstat()) or
                        saved.read_bytes() != config.read_bytes() or
                        shared_location(config, managed) != (previous, digest) or
                        not os.path.samestat(os.fstat(held.fileno()), lock.lstat())):
                    raise ValueError('shared config or repair lock changed during repair')
                os.chmod(candidate, stat.S_IMODE(original.st_mode))
                os.replace(candidate, config)
        finally:
            # Windows requires the lock handle to be closed before unlinking.
            identity = os.fstat(held.fileno())
            held.close()
            if os.path.samestat(identity, lock.lstat()):
                lock.unlink()
    print('Restored the managed hook location in the shared Git configuration.')


if __name__ == '__main__':
    try:
        repair()
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        sys.exit(f'Cannot repair managed hooks: {error}')
