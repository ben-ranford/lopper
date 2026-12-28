"""Compare fixed report startup observations in separately instrumented checkouts."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys

from report_qualification_sandbox import (
    ENV_FIELDS, GO, GO_LAUNCHER, MODULES, REPORT, controller_scratch, qualification_scratch,
)
from report_startup_inputs import (
    compare_overlay, elf_loader, opened_files, run_with_startup_trace, same_native_inputs, startup_inventory,
)

REPORT_PATH = "internal/report"
TEST = "^TestLopperReportStartupQualification$"
PREFIX = "LOPPER_REPORT_STARTUP "
PROBES = Path(__file__).resolve().parent / "testdata" / "report_startup"
INITIALIZERS = {
    "defaultRemovalCandidateWeights", "orderedConfidenceReasonCodeValues",
    "pypiPackageSeparatorRe", "purlTypeRe", "analyseCSVHeader", "analyseCSVIdentityHeader",
    "prCommentTablePairs", "prCommentCodePairs", "prCommentTableReplacer", "prCommentCodeReplacer",
    "tableWarningReplacer", "summarySectionTemplate", "effectiveThresholdsSectionTemplate",
    "languageBreakdownSectionTemplate", "cycloneDXVEXJustificationValues",
    "ErrBaselineMissing", "ErrBaselineAmbiguousIdentityBridge", "ErrBaselineAlreadyExists",
    "ErrBaselineKeyMismatch", "ErrIncompleteUsageCoverage", "ErrUnknownFormat",
    "baselineSnapshots", "sharedIdentityNormalizationCases",
}
SENTINELS = {name for name in INITIALIZERS if name.startswith("Err")}
EQUAL_INPUTS = ("go.mod", "go.sum", f"{REPORT_PATH}/format_bench_test.go")
EXPECTED_TOOLCHAIN = {"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "1", "GOVERSION": "go1.27.4"}

# These mappings apply to the reviewed report split. The probe itself remains in
# the protected tree and is materialized only for the qualification compilation.
OWNERS = {
    "scoring.go": ("scoring", "scoring", "Scoring"),
    "identity.go": ("internal/domain", "domain", "Identity"),
    "render.go": ("render", "render", "Render"),
    "baseline.go": ("baseline", "baseline", "Baseline"),
}
BASE_SYMBOLS = {
    "ValidateSnapshotKey": "ValidateBaselineSnapshotKey",
    "ErrMissing": "ErrBaselineMissing",
    "ErrAmbiguousIdentityBridge": "ErrBaselineAmbiguousIdentityBridge",
    "ErrAlreadyExists": "ErrBaselineAlreadyExists",
    "ErrKeyMismatch": "ErrBaselineKeyMismatch",
}
HEAD_SENTINEL_OWNERS = {
    "ErrBaselineMissing": "baseline.ErrMissing",
    "ErrBaselineAmbiguousIdentityBridge": "baseline.ErrAmbiguousIdentityBridge",
    "ErrBaselineAlreadyExists": "baseline.ErrAlreadyExists",
    "ErrBaselineKeyMismatch": "baseline.ErrKeyMismatch",
    "ErrIncompleteUsageCoverage": "baseline.ErrIncompleteUsageCoverage",
    "ErrUnknownFormat": "render.ErrUnknownFormat",
}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def command(args, directory, environment=None):
    if args[0] != str(GO_LAUNCHER):
        raise ValueError("unexpected report qualification program")
    return subprocess.run(
        [GO_LAUNCHER, *args[1:]], cwd=directory, env=environment, text=True, check=True,
        stdout=subprocess.PIPE, timeout=900,
    ).stdout


def git(checkout, *args):
    match args:
        case ("rev-parse", ("--show-toplevel" | "HEAD" | "HEAD^{tree}") as token):
            command_args = ("rev-parse", token)
        case ("rev-parse", token) if re.fullmatch(r"[0-9a-f]{40}:[A-Za-z0-9_./-]+", token):
            command_args = ("rev-parse", "--verify", "--end-of-options", token)
        case ("status", "--porcelain", "--untracked-files=all", "--ignored=matching"):
            command_args = ("status", "--porcelain", "--untracked-files=all", "--ignored=matching")
        case ("hash-object", path) if Path(path) == checkout / "scripts" / "bench-gate.sh":
            command_args = ("hash-object", "--", str(checkout / "scripts" / "bench-gate.sh"))
        case _:
            raise ValueError("unexpected report qualification Git operation")
    return subprocess.run(
        ["/usr/bin/git", "--no-replace-objects", *command_args], cwd=checkout, text=True, check=True,
        stdout=subprocess.PIPE, timeout=900,
    ).stdout


def checked_inputs(checkout, revision):
    require(re.fullmatch(r"[0-9a-f]{40}", revision), "expected a full Git commit SHA")
    require(Path(git(checkout, "rev-parse", "--show-toplevel").strip()).resolve() == checkout,
            "expected the root of the qualification checkout")
    require(git(checkout, "rev-parse", "HEAD").strip() == revision,
            f"checkout does not match {revision}")
    require(not git(checkout, "status", "--porcelain", "--untracked-files=all", "--ignored=matching"),
            f"checkout for {revision} has local or ignored files")
    return {path: git(checkout, "rev-parse", f"{revision}:{path}").strip() for path in EQUAL_INPUTS}


def probe_sources(moved):
    imports = []
    for name, (directory, package, function) in OWNERS.items():
        source = (PROBES / f"{name}.txt").read_text(encoding="utf-8")
        if moved:
            imports.append(f'\n\t"{REPORT}/{directory}"')
            yield f"{REPORT_PATH}/{directory}/zz_lopper_qualification_{name}", source
        else:
            source = source.replace(f"package {package}\n", "package report\n", 1)
            if name == "baseline.go":
                source = re.sub(r"\b(" + "|".join(BASE_SYMBOLS) + r")\b",
                                lambda match: BASE_SYMBOLS[match.group()], source)
            yield f"{REPORT_PATH}/zz_lopper_qualification_{name}", source

    test = (PROBES / "report_test.go.txt").read_text(encoding="utf-8")
    if moved:
        test = test.replace("\nimport (", "\nimport (" + "".join(imports), 1)
        for _, package, function in OWNERS.values():
            call = f"LopperQualification{function}()"
            test = test.replace(call, f"{package}.{call}")
        for name, owner in HEAD_SENTINEL_OWNERS.items():
            test = test.replace(f'"{name}", {name}, {name}', f'"{name}", {name}, {owner}')
    yield f"{REPORT_PATH}/zz_lopper_qualification_test.go", test


def overlay_sources(checkout, scratch, moved):
    replacements = {}
    sha256 = {}
    for index, (relative, source) in enumerate(probe_sources(moved)):
        target = checkout / relative
        require(target.parent.is_dir() and target.parent.resolve() == target.parent,
                f"missing or aliased package directory for {relative}")
        require(not target.exists() and not target.is_symlink(), f"probe collides with {relative}")
        materialized = scratch / f"{index}.go"
        materialized.write_text(source, encoding="utf-8")
        replacements[str(target)] = str(materialized)
        sha256[relative] = hashlib.sha256(source.encode("utf-8")).hexdigest()
    overlay = scratch / "overlay.json"
    overlay.write_text(json.dumps({"Replace": replacements}), encoding="utf-8")
    return overlay, {Path(target): Path(source) for target, source in replacements.items()}, sha256


def overlay_allowances(packages, moved):
    allowances = {}
    imported = re.compile(r'^\s*"([^"]+)"\s*$', re.MULTILINE)
    for relative, source in probe_sources(moved):
        logical = Path(relative)
        directory = logical.parent.relative_to(REPORT_PATH).as_posix()
        package_path = REPORT if directory == "." else f"{REPORT}/{directory}"
        digest = hashlib.sha256(source.encode("utf-8")).hexdigest()
        new_imports = imported.findall(source.partition("import (")[2].partition(")")[0])
        matches = [name for name, row in packages.items()
                   if name.split(" [", 1)[0] == package_path
                   and (not logical.name.endswith("_test.go") or row["forTest"] == REPORT)]
        require(matches, f"probe owner is absent from the linked test graph for {relative}")
        for name in matches:
            files, imports = allowances.setdefault(name, ({}, set()))
            files[logical.name] = digest
            imports.update(new_imports)
    return allowances


def controlled_environment(scratch):
    controller_scratch(scratch)
    (scratch / "home").mkdir()
    return {
        "PATH": "/usr/bin:/bin",
        "HOME": str(scratch / "home"),
        "GOCACHE": str(scratch / "build-cache"),
        "GOMODCACHE": str(MODULES),
        "GOOS": "linux",
        "GOARCH": "amd64",
        "CGO_ENABLED": "1",
        "GOENV": "off",
        "GOWORK": "off",
        "GOTOOLCHAIN": "local",
        "GOFLAGS": "-buildvcs=false -mod=readonly",
        "GOPROXY": "https://proxy.golang.org",
        "GOSUMDB": "sum.golang.org",
        "CC": "/usr/bin/gcc",
        "CXX": "/usr/bin/g++",
        "GODEBUG": "",
        "GOLEAK": "",
        "LC_ALL": "C",
        "TZ": "UTC",
    }


def toolchain_identity(go, checkout, environment):
    identity = json.loads(command(
        [go, "env", "-json", *ENV_FIELDS],
        checkout, environment,
    ))
    require(all(identity[key] == value for key, value in EXPECTED_TOOLCHAIN.items()),
            f"unexpected Go environment {identity}")
    tool_dir = Path(identity.pop("GOTOOLDIR"))
    executables = {
        "go": GO,
        "compile": tool_dir / "compile",
        "link": tool_dir / "link",
        "asm": tool_dir / "asm",
        "cgo": tool_dir / "cgo",
        "cc": Path(environment["CC"]),
        "cxx": Path(environment["CXX"]),
    }
    identity["executablesSHA256"] = {}
    for name, executable in executables.items():
        with executable.open("rb") as source:
            identity["executablesSHA256"][name] = hashlib.file_digest(source, "sha256").hexdigest()
    return identity


def expected_callbacks(moved):
    expected = {
        "Repair": "repairSnapshotReport",
        "Normalize": "normalizeSnapshotReport",
        "UnsupportedSchema": "unsupportedBaselineSnapshotSchemaError",
        "ValidateKey": "ValidateSnapshotKey" if moved else "ValidateBaselineSnapshotKey",
    }
    package = REPORT + ("/baseline" if moved else "")
    return {field: f"{package}.{name}" for field, name in expected.items()}


def observe(go, checkout, scratch, moved, build_channel):
    environment = controlled_environment(scratch)
    toolchain = toolchain_identity(go, checkout, environment)
    linker = ["-ldflags", f"-X github.com/ben-ranford/lopper/internal/version.buildChannel={build_channel}"]
    plain = startup_inventory(command, go, checkout, environment, REPORT, linker, {})
    overlay, replacements, instrumentation = overlay_sources(checkout, scratch, moved)
    flags = ["-overlay", str(overlay), *linker]
    instrumented = startup_inventory(command, go, checkout, environment, REPORT, flags, replacements)
    compare_overlay(plain, instrumented, overlay_allowances(plain["packages"], moved))
    package_dir = checkout / REPORT_PATH
    plain_binary = scratch / "report-uninstrumented.test"
    command([go, "test", *linker, "-c", "-o", str(plain_binary), REPORT], checkout, environment)
    loader = elf_loader(plain_binary, package_dir, environment)
    trace_path = scratch / "runtime-files.log"
    one_iteration = ["-test.run", "^$", "-test.bench", "^BenchmarkFormatLargeTable$",
                     "-test.benchtime", "1x", "-test.count", "1"]
    bench_output, plain_init = run_with_startup_trace(
        plain_binary, package_dir, environment, one_iteration, file_trace=trace_path,
    )
    require(re.search(r"^BenchmarkFormatLargeTable(?:-\d+)?\s+1\s", bench_output, re.MULTILINE),
            "uninstrumented test binary did not run the report benchmark once")
    binary = scratch / "report.test"
    command([go, "test", *flags, "-c", "-o", str(binary), REPORT], checkout, environment)
    output, instrumented_init = run_with_startup_trace(binary, package_dir, environment, ["-test.run", TEST, "-test.v"])
    require(plain_init == instrumented_init, "probe changed the runtime package initialization sequence")
    records = [line[len(PREFIX):] for line in output.splitlines() if line.startswith(PREFIX)]
    require(len(records) == 1, "report test binary did not produce exactly one startup observation")
    record = json.loads(records[0])
    require(set(record["initializers"]) == INITIALIZERS, "unexpected initializer coverage")
    require(set(record["sentinels"]) == SENTINELS, "unexpected sentinel coverage")
    require(re.fullmatch(r"[0-9a-f]{64}", record["largeTable"]), "missing fixed table output digest")
    require(record["callbacks"] == expected_callbacks(moved), "unexpected callback symbol mappings")
    require(toolchain_identity(go, checkout, environment) == toolchain,
            "toolchain changed during startup probe")
    runtime_files, runtime_process = opened_files(trace_path.read_text(), plain_binary)
    return {
        "toolchain": toolchain,
        "defaultGODEBUG": plain["packages"][REPORT + ".test"]["defaultGODEBUG"],
        "instrumentation": instrumentation,
        "plainStartup": plain,
        "overlayStartup": instrumented,
        "runtimeInitializationOrder": plain_init,
        "runtimeLoader": loader,
        "runtimeOpenedFiles": runtime_files,
        "runtimeTraceProcess": runtime_process,
        "observations": record,
    }


def measure(args):
    checkout = Path("/source")
    inputs = checked_inputs(checkout, args.revision)
    build_channel = "dev" if args.channel == "stable" else "rolling"
    with qualification_scratch("lopper-report-startup-") as root:
        scratch = root / args.side
        scratch.mkdir()
        observations = observe(str(GO_LAUNCHER), checkout, scratch, args.side == "head", build_channel)
    require(checked_inputs(checkout, args.revision) == inputs, "source changed during startup probe")
    return {"revision": args.revision, "inputs": inputs, "channel": args.channel, "startup": observations}


def qualify(args):
    base = json.loads(Path("/evidence/startup-base.json").read_text())
    head = json.loads(Path("/evidence/startup-head.json").read_text())
    require(args.base_revision != args.head_revision, "distinct commits required")
    require((base["revision"], head["revision"]) == (args.base_revision, args.head_revision),
            "unexpected startup revisions")
    require(base["channel"] == head["channel"] == args.channel, "startup channels differ")
    require(base["inputs"] == head["inputs"], "benchmark, go.mod or go.sum changed")
    build_channel = "dev" if args.channel == "stable" else "rolling"
    before, after = base["startup"], head["startup"]
    for key in ("toolchain", "defaultGODEBUG", "runtimeLoader", "runtimeOpenedFiles"):
        require(before[key] == after[key], f"{key} changed")
    same_native_inputs(before["plainStartup"], after["plainStartup"])
    for key in ("sentinels", "largeTable"):
        require(before["observations"][key] == after["observations"][key], f"{key} changed")
    for initializer in sorted(INITIALIZERS):
        require(before["observations"]["initializers"][initializer] == after["observations"]["initializers"][initializer],
                f"startup observation changed for {initializer}")
    return {
        "schema": "report-startup-observations-v2",
        "baseRevision": args.base_revision, "headRevision": args.head_revision,
        "channel": args.channel, "buildChannel": build_channel, "commonInputBlobs": base["inputs"],
        "base": before, "head": after,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--channel", required=True, choices=("stable", "rolling"))
    commands = parser.add_subparsers(dest="command", required=True)
    probe = commands.add_parser("measure")
    probe.add_argument("--revision", required=True)
    probe.add_argument("--side", required=True, choices=("base", "head"))
    combine = commands.add_parser("compare")
    combine.add_argument("--base-revision", required=True)
    combine.add_argument("--head-revision", required=True)
    args = parser.parse_args()
    try:
        receipt = measure(args) if args.command == "measure" else qualify(args)
    except (KeyError, OSError, ValueError, subprocess.SubprocessError) as error:
        print(f"Report startup qualification failed: {error}", file=sys.stderr)
        return 1
    print(json.dumps(receipt, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    sys.exit(main())
