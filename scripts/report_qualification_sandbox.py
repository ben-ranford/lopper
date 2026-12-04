"""Run the reviewed Go sources under a dedicated Linux workload identity."""

import filecmp
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile

GO = Path("/go/bin/go")
MODULES = Path("/modules")
WORKLOAD = 65534
UNPRIVILEGED = ("/usr/bin/setpriv", "--reuid", str(WORKLOAD), "--regid", str(WORKLOAD),
                "--clear-groups", "--bounding-set=-all", "--no-new-privs", "--")


def scratch_owner(path):
    path.mkdir(exist_ok=True)
    if path.is_symlink() or not path.is_dir():
        raise ValueError("invalid workload scratch directory")
    os.chown(path, WORKLOAD, WORKLOAD, follow_symlinks=False)


def controller_scratch(path):
    # Permit traversal by the workload while protecting protected fixtures, logs and binaries.
    path.chmod(0o755)


def copy_binary(source, target):
    with os.fdopen(os.open(source, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as binary:
        if not stat.S_ISREG(os.fstat(binary.fileno()).st_mode):
            raise ValueError("Go compiler did not emit a regular file")
        with target.open("xb") as output:
            shutil.copyfileobj(binary, output)
    target.chmod(0o755)


def allow_gate_traversal(path):
    # The stock shell creates private directories with mktemp. Only grant search
    # on controller-owned parents of this invocation's source tree.
    while path.is_relative_to("/tmp") and path != Path("/tmp"):
        if path.stat().st_uid == 0:
            path.chmod(path.stat().st_mode | stat.S_IXOTH)
        path = path.parent


def stock_helper(args, target):
    if args[0] != "build":
        return False
    if args == ["build", "-trimpath", "-o", str(target), str(target.with_suffix(".go"))] and target.name == "benchharness":
        if not filecmp.cmp("/helpers/benchharness.go", target.with_suffix(".go"), shallow=False):
            raise ValueError("selector source differs from protected benchmark gate")
    elif args != ["build", "-o", str(target), "./tools/benchdelta"] or target.name != "benchdelta":
        raise ValueError("unexpected stock helper build")
    # The shell executes these two helpers as its controller. Always use the
    # protected binaries, built before either workload or its cache was used.
    copy_binary(Path("/helpers") / target.name, target)
    return True


def isolated_go(args):
    environment = os.environ.copy()
    allow_gate_traversal(Path.cwd())
    cache = Path(environment["GOCACHE"])
    scratch_owner(cache)
    environment.update(GOROOT="/go", GOMODCACHE=str(MODULES), GOPROXY="off")
    with tempfile.TemporaryDirectory(prefix="report-go-") as directory:
        private = Path(directory)
        scratch_owner(private)
        environment.update(HOME=directory, TMPDIR=directory)
        if "-o" not in args:
            return subprocess.run([*UNPRIVILEGED, GO, *args], env=environment, check=False).returncode
        destination_index = args.index("-o") + 1
        destination = Path(args[destination_index])
        if stock_helper(args, destination):
            return 0
        if args[0] != "test" or "-c" not in args:
            raise ValueError("unexpected workload binary build")
        staged = private / "output"
        args[destination_index] = str(staged)
        status = subprocess.run([*UNPRIVILEGED, GO, *args], env=environment, check=False).returncode
        if status == 0:
            copy_binary(staged, destination)
        return status


if __name__ == "__main__":
    raise SystemExit(isolated_go(sys.argv[1:]))
