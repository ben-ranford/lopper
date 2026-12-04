"""Run the reviewed Go sources under a dedicated Linux workload identity."""

from contextlib import contextmanager
import filecmp
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile

GO = Path("/go/bin/go")
GO_LAUNCHER = Path("/controller/scripts/report-qualification-go")
MODULES = Path("/modules")
WORKLOAD = 65534
UNPRIVILEGED = ("/usr/bin/setpriv", "--reuid", str(WORKLOAD), "--regid", str(WORKLOAD),
                "--clear-groups", "--bounding-set=-all", "--no-new-privs", "--")
REPORT = "github.com/ben-ranford/lopper/internal/report"
SHARED = "github.com/ben-ranford/lopper/internal/lang/shared"
PACKAGES = (SHARED, REPORT)
ENV_FIELDS = ("GOOS", "GOARCH", "CGO_ENABLED", "GOVERSION", "GOAMD64", "GOEXPERIMENT", "GOTOOLDIR")
NATIVE_FILES = ("CgoFiles", "CFiles", "CXXFiles", "MFiles", "HFiles", "FFiles",
                "SFiles", "SwigFiles", "SwigCXXFiles", "SysoFiles")
CGO_OPTIONS = ("CgoCFLAGS", "CgoCPPFLAGS", "CgoCXXFLAGS", "CgoFFLAGS", "CgoLDFLAGS", "CgoPkgConfig")
LIST_FIELDS = ("ImportPath", "Imports", "ImportMap", "ForTest", "Dir", "Name", "Standard",
               "Module", "Error", "Incomplete", "GoFiles", "EmbedFiles", "DefaultGODEBUG",
               *NATIVE_FILES, *CGO_OPTIONS)
STARTUP_LIST = ("list", "-deps", "-test", "-json=" + ",".join(LIST_FIELDS))
TEST_FILES = (r'{{range .TestGoFiles}}{{printf "test\t%s\n" .}}{{end}}'
              r'{{range .XTestGoFiles}}{{printf "xtest\t%s\n" .}}{{end}}')
LINKER_FLAGS = tuple(f"-X github.com/ben-ranford/lopper/internal/version.buildChannel={channel}"
                     for channel in ("dev", "rolling"))
BENCHMARKS = {
    REPORT: "^(BenchmarkFormatLargeTable)$",
    SHARED: "^(BenchmarkCountUsage|BenchmarkCountUsageLargeGroupedDeclaration|"
            "BenchmarkCountUsageRegexPerIdentifier|BenchmarkCountUsageUnicode)$",
}
WORKLOAD_CACHE = {"build-cache", "go-cache"}


def controller_scratch(path):
    # The workload can traverse the directory. Only the controller can list or change it.
    path.chmod(0o711)


def scratch_path(path):
    root = Path(tempfile.gettempdir())
    candidate = Path(path)
    if candidate == root or candidate != candidate.resolve() or not candidate.is_relative_to(root):
        raise ValueError("invalid report scratch path")
    return candidate


def private_path(parent):
    # Workload data sits below an atomically created controller-owned directory.
    # The unprivileged process cannot replace that directory or its children by renaming them.
    private = parent / "workload"
    private.mkdir(mode=0o755)
    os.chown(private, WORKLOAD, WORKLOAD, follow_symlinks=False)
    return private


def cleanup_workload(directory):
    # The workload owns its files. Keep the controller out of its private
    # paths and let the container discard the tmpfs if the cleanup fails.
    try:
        status = subprocess.run(
            [*UNPRIVILEGED, "/usr/bin/find", str(directory), "-mindepth", "1", "-delete"],
            check=False, timeout=60,
        ).returncode
        if status == 0:
            directory.rmdir()
            return
    except (OSError, subprocess.TimeoutExpired) as error:
        print(f"Report workload scratch cleanup failed: {error}", file=sys.stderr)
        return
    print(f"Report workload scratch cleanup returned {status}", file=sys.stderr)


@contextmanager
def qualification_scratch(prefix):
    with tempfile.TemporaryDirectory(prefix=prefix, ignore_cleanup_errors=True) as directory:
        root = Path(directory)
        controller_scratch(root)
        try:
            yield root
        finally:
            for side in ("base", "head"):
                cache = root / side / "build-cache"
                if cache.is_dir() and not cache.is_symlink():
                    cleanup_workload(cache)


@contextmanager
def invocation_scratch():
    with tempfile.TemporaryDirectory(prefix="report-go-", ignore_cleanup_errors=True) as directory:
        parent = Path(directory)
        controller_scratch(parent)
        private = private_path(parent)
        try:
            yield private
        finally:
            cleanup_workload(private)


def scratch_cache(path):
    cache = scratch_path(path)
    if cache.name not in WORKLOAD_CACHE or cache.parent.stat().st_uid != 0:
        raise ValueError("invalid workload cache directory")
    cache.mkdir(exist_ok=True, mode=0o700)
    if not cache.is_dir() or cache.is_symlink():
        raise ValueError("invalid workload cache directory")
    os.chown(cache, WORKLOAD, WORKLOAD, follow_symlinks=False)
    return cache


def copy_binary(source, target):
    with os.fdopen(os.open(source, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as binary:
        if not stat.S_ISREG(os.fstat(binary.fileno()).st_mode):
            raise ValueError("Go compiler did not emit a regular file")
        with target.open("xb") as output:
            shutil.copyfileobj(binary, output)
    target.chmod(0o755)


def allow_gate_traversal(path):
    # Only the stock gate's detached worktree needs search permission on its
    # controller-owned mktemp directory. Keep checkout, Git data, and other scratch private.
    stock_parent = path.parent
    if (path.name == "base" and stock_parent.parent == Path(tempfile.gettempdir())
            and re.fullmatch(r"tmp\.[A-Za-z0-9]+", stock_parent.name)):
        if stock_parent.stat().st_uid != 0:
            raise ValueError("stock benchmark directory has an unexpected owner")
        controller_scratch(stock_parent)


def stock_helper(args):
    match args:
        case ("build", "-trimpath", "-o", target, source):
            destination = scratch_path(target)
            if destination.name != "benchharness" or destination.with_suffix(".go") != Path(source):
                raise ValueError("unexpected stock selector build")
            if not filecmp.cmp("/helpers/benchharness.go", destination.with_suffix(".go"), shallow=False):
                raise ValueError("selector source differs from protected benchmark gate")
            copy_binary(Path("/helpers/benchharness"), destination)
        case ("build", "-o", target, "./tools/benchdelta"):
            destination = scratch_path(target)
            if destination.name != "benchdelta":
                raise ValueError("unexpected stock evaluator build")
            copy_binary(Path("/helpers/benchdelta"), destination)
        case _:
            raise ValueError("unexpected stock helper build")


def startup_flags(args):
    match args:
        case ("-ldflags", flags) if flags in LINKER_FLAGS:
            return ["-ldflags", LINKER_FLAGS[LINKER_FLAGS.index(flags)]]
        case ("-overlay", overlay, "-ldflags", flags) if flags in LINKER_FLAGS:
            path = scratch_path(overlay)
            if path.name != "overlay.json" or path.parent.stat().st_uid != 0 or not path.is_file():
                raise ValueError("invalid report overlay")
            return ["-overlay", str(path), "-ldflags", LINKER_FLAGS[LINKER_FLAGS.index(flags)]]
        case _:
            raise ValueError("unexpected report Go build flags")


def stock_operations():
    for operation in (("version",), ("env", "GOVERSION"), ("env", "GOROOT"),
                      ("env", "-json", *ENV_FIELDS), ("mod", "verify"),
                      ("list", "./internal/lang/shared", "./internal/report")):
        yield operation
    for package in PACKAGES:
        for operation in (
            ("list", "-json", package),
            ("list", "-f", "{{.ImportPath}}", package),
            ("list", "-f", "{{.Dir}}", package),
            ("list", "-test", "-f", TEST_FILES, package),
        ):
            yield operation
        for flags in LINKER_FLAGS:
            test = ("test", "-ldflags", flags, "-run", "^$")
            for operation in (
                (*test, "-list", "^Benchmark", package),
                (*test, "-bench", BENCHMARKS[package], "-benchmem", "-count=3", "-benchtime=200ms", package),
            ):
                yield operation


def stock_arguments(args):
    for operation in stock_operations():
        if args == operation:
            return operation
    raise ValueError("unsupported report qualification Go command")


def workload_command(args, private):
    if args[:len(STARTUP_LIST)] == STARTUP_LIST and args[-1:] == (REPORT,):
        return (*STARTUP_LIST, *startup_flags(args[len(STARTUP_LIST):-1]), REPORT), None
    if args[:1] == ("test",) and args[-4:-2] == ("-c", "-o") and args[-1:] == (REPORT,):
        target = scratch_path(args[-2])
        if target.name not in ("report.test", "report-uninstrumented.test") or target.parent.stat().st_uid != 0:
            raise ValueError("invalid report compiler output")
        return ("test", *startup_flags(args[1:-4]), "-c", "-o", str(private / "output"), REPORT), target
    return stock_arguments(args), None


def isolated_go(args):
    if args[:1] == ("build",):
        stock_helper(args)
        return 0
    allow_gate_traversal(Path.cwd())
    cache = scratch_cache(os.environ["GOCACHE"])
    with invocation_scratch() as private:
        arguments, target = workload_command(args, private)
        goflags = os.environ["GOFLAGS"]
        if goflags not in ("-buildvcs=false", "-buildvcs=false -mod=readonly"):
            raise ValueError("unsupported GOFLAGS for report qualification")
        environment = {
            "PATH": "/usr/bin:/bin", "LC_ALL": "C", "TZ": "UTC",
            "GOROOT": "/go", "GOMODCACHE": str(MODULES), "GOPROXY": "off", "GOFLAGS": goflags,
            "GOOS": "linux", "GOARCH": "amd64", "GOAMD64": "v1", "CGO_ENABLED": "1",
            "GOENV": "off", "GOWORK": "off", "GOTOOLCHAIN": "local",
            "CC": "/usr/bin/gcc", "CXX": "/usr/bin/g++",
            "GOCACHE": str(cache), "HOME": str(private), "TMPDIR": str(private), "XDG_CONFIG_HOME": "/helpers/config",
        }
        status = subprocess.run([*UNPRIVILEGED, GO, *arguments], env=environment, check=False).returncode
        if status == 0 and target is not None:
            copy_binary(private / "output", target)
        return status


if __name__ == "__main__":
    raise SystemExit(isolated_go(tuple(sys.argv[1:])))
