"""Drive the hook targets in the disposable repository created by the Go test."""

import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile


ROOT = Path.cwd()
HELPER = Path("scripts/refresh-hook-snapshot.py")
SOURCE = Path(".githooks/pre-commit")
KEY = "core.hooksPath"


def run(*args, directory=ROOT, env=None, success=True):
    result = subprocess.run(args, cwd=directory, env=env, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, timeout=25, text=True)
    if (result.returncode == 0) != success:
        raise AssertionError(f"{args} exited {result.returncode}: {result.stdout}")
    return result.stdout.strip()


def instrument(statement, directory=ROOT):
    script = directory / HELPER
    original = script.read_text()
    prefix, entry, suffix = original.partition('if __name__ == "__main__":')
    assert entry, "missing helper entry point"
    script.write_text(prefix + statement + "\n" + entry + suffix)
    return original


def select(*scope, directory=ROOT):
    return run("git", "config", *scope, "--get", KEY, directory=directory)


def assert_hook(selection, expected, *, directory=ROOT):
    options = ["-c", f"{KEY}={selection}"] if selection else []
    assert run("git", *options, "hook", "run", "pre-commit", directory=directory) == expected


def worktree_override(previous):
    run("git", "config", "--local", "extensions.worktreeConfig", "true")
    linked = ROOT.parent / "linked"
    run("git", "worktree", "add", "--detach", str(linked))
    (linked / SOURCE).write_text("#!/bin/sh\necho new\n")
    instrument("""
check_file = verify_file
def verify_file(path, expected, description):
    if description == "local Git config":
        git("config", "--worktree", KEY, value("--local"))
    check_file(path, expected, description)
""", linked)
    output = run("make", "hooks-install", directory=linked)
    assert "Shared core.hooksPath was updated; this worktree selects a different hook" in output, output
    selected = select("--local", directory=linked)
    assert selected != previous
    assert select("--worktree", directory=linked) == select(directory=linked) == previous
    assert_hook(None, "old", directory=linked)
    assert_hook(None, "new")


def stale_uninstall(previous):
    makefile = Path("Makefile")
    original = makefile.read_text()
    branch = '\tdone; \\\n\t\tcase "$$configured_path"'
    assert original.count(branch) == 1, "missing legacy uninstall branch"
    makefile.write_text(original.replace(branch, branch.replace("\t\tcase", "\t\t$(MAKE) hooks-install; \\\n\t\tcase")))
    output = run("make", "hooks-uninstall", success=False)
    assert "selected core.hooksPath changed before hook update" in output, output
    assert select() != previous
    assert_hook(previous, "old")
    assert_hook(None, "new")


def legacy_cleanup(previous):
    with tempfile.TemporaryDirectory(dir=ROOT.parent) as temporary:
        scratch = Path(temporary)
        global_config = scratch / "global"
        global_config.touch()
        wrapper = scratch / "git"
        original_path = os.environ["PATH"]
        real_git = shutil.which("git")
        marker = scratch / "entered"
        wrapper.write_text(
            "#!/bin/sh\n"
            f"export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL={shlex.quote(str(global_config))}\n"
            'if [ "$1:$2:$3:$4" = "worktree:list:--porcelain:-z" ]; then\n'
            f"    PATH={shlex.quote(original_path)} make hooks-install >&2 || exit 1\n"
            f"    touch {shlex.quote(str(marker))} || exit 1\n"
            "fi\n"
            f'exec {shlex.quote(real_git)} "$@"\n'
        )
        wrapper.chmod(0o755)
        env = dict(os.environ, PATH=f"{scratch}{os.pathsep}{original_path}")
        env.pop("XDG_CONFIG_HOME", None)
        run("make", "hooks-uninstall", env=env)
        assert marker.exists(), "legacy cleanup did not overlap refresh"
    assert select() != previous
    assert_hook(previous, "old")
    assert_hook(None, "new")


def stale_refresh(previous):
    original = instrument("""
activate = stage_activation
def stage_activation(candidate, selected):
    activate(candidate, selected)
    subprocess.run(["make", "hooks-uninstall"], check=True, timeout=15)
""")
    output = run("make", "hooks-install", success=False)
    assert "selected core.hooksPath changed before hook update" in output, output
    run("git", "config", "--local", "--get", KEY, success=False)
    assert_hook(previous, "old")
    HELPER.write_text(original)
    run("make", "hooks-install")
    assert_hook(None, "new")


def interrupted_refresh(previous):
    config = Path(".git/config")
    saved = config.read_bytes()
    original = instrument("""
check_file = verify_file
def verify_file(path, expected, description):
    if description == "local Git config":
        os.kill(os.getpid(), signal.SIGTERM)
    check_file(path, expected, description)
""")
    output = run("make", "hooks-install", success=False)
    assert "refresh interrupted by signal" in output, output
    assert config.read_bytes() == saved
    assert not config.with_name("config.lock").exists()
    assert list(Path(previous).glob("snapshot-*")) == []
    assert_hook(None, "old")
    HELPER.write_text(original)
    run("make", "hooks-install")
    assert_hook(previous, "old")
    assert_hook(None, "new")


def post_publication_error(previous):
    instrument("""
import errno

replace_file = os.replace
read_link = Path.lstat
read_value = value
replaced = False

def replace_lock(source, destination):
    global replaced
    replace_file(source, destination)
    if destination.name == "config":
        replaced = True

def read_lock(path):
    if replaced and path.name == "config.lock":
        raise OSError(errno.EIO, "fixture post-publication lock inspection")
    return read_link(path)

def value(*options):
    if replaced and not options:
        raise OSError(errno.EIO, "fixture worktree readback")
    return read_value(*options)

os.replace = replace_lock
Path.lstat = read_lock
""")
    output = run("make", "hooks-install", success=False)
    assert select() != previous
    assert_hook(previous, "old")
    assert_hook(None, "new")
    assert "shared core.hooksPath was updated" in output and "fixture worktree readback" in output, output


SCENARIOS = {
    "worktree-override": worktree_override,
    "stale-uninstall": stale_uninstall,
    "legacy-cleanup": legacy_cleanup,
    "stale-refresh": stale_refresh,
    "interrupted-refresh": interrupted_refresh,
    "post-publication-error": post_publication_error,
}


if __name__ == "__main__":
    previous = select()
    (Path(previous) / "pre-commit").write_text("#!/bin/sh\necho old\n")
    SOURCE.write_text("#!/bin/sh\necho new\n")
    SCENARIOS[sys.argv[1]](previous)
