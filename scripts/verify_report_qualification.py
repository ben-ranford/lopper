"""Independently check two hosted report comparisons on the protected checkout."""

import argparse
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from benchmark_transition import (
    CHANNELS, REPORT_GO_PROFILE, REPORT_INPUT_PATHS, REPORT_PACKAGE, REPORT_SELECTION,
    TOOL_NAMES, committed_file, git_output, read_certificate, unique_fields,
    valid_digest, verify_transition,
)

from report_startup_inputs import UNIX, UNIX_ASSEMBLY, compare_overlay, same_native_inputs
from report_startup_qualification import INITIALIZERS, SENTINELS, expected_callbacks, overlay_allowances, probe_sources


SHARED_PACKAGE = "github.com/ben-ranford/lopper/internal/lang/shared"
WORKLOADS = {
    "./internal/lang/shared": [
        "BenchmarkCountUsage", "BenchmarkCountUsageUnicode", "BenchmarkCountUsageLargeGroupedDeclaration",
        "BenchmarkCountUsageRegexPerIdentifier",
    ],
    "./internal/report": ["BenchmarkFormatLargeTable"],
}
FILES = {
    "base.out", "head.out", "base-stock.log", "head-stock.log", "base-stock-summary.md", "head-stock-summary.md",
    "uncertified-stock.log", "uncertified-stock-summary.md", "status.txt", "summary.md",
}
HARNESS_LOG = re.compile(
    rf"^  package={re.escape(REPORT_PACKAGE)} selection={re.escape(REPORT_SELECTION)} "
    r".* harness-fingerprint=(git-hash-object:[0-9a-f]{40}) ", re.MULTILINE,
)
EXPECTED_SAMPLES = {
    (package, name): 3 for package, names in (
        (SHARED_PACKAGE, WORKLOADS["./internal/lang/shared"]),
        (REPORT_PACKAGE, WORKLOADS["./internal/report"]),
    ) for name in names
}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def file_bytes(directory, name):
    path = directory / name
    require(not path.is_symlink() and path.is_file(), f"missing regular evidence file {name}")
    with path.open("rb") as stream:
        contents = stream.read(8 * 1024 * 1024 + 1)
    require(len(contents) <= 8 * 1024 * 1024, f"oversized evidence file {name}")
    return contents


def read_json(data):
    return json.loads(data, object_pairs_hook=unique_fields)


def expect_fields(document, expected):
    for key, value in expected.items():
        require(key in document and document[key] == value, f"receipt mismatch for {key}")


def stock_samples(raw):
    rows = Counter()
    package = None
    for line in raw.decode().splitlines():
        if line.startswith("pkg: "):
            package = line[5:]
        elif line.startswith("Benchmark"):
            fields = line.split()
            require(len(fields) == 8 and fields[3::2] == ["ns/op", "B/op", "allocs/op"], "invalid stock benchmark row")
            require(fields[1].isascii() and fields[1].isdecimal() and int(fields[1]) > 0, "invalid iteration count")
            name, _, cores = fields[0].partition("-")
            require(not cores or cores.isdecimal(), "invalid benchmark processor count")
            rows[package, name] += 1
    require(rows == EXPECTED_SAMPLES, "wrong package, benchmark or number of samples")


def verify_observations(before, after):
    first, last = before["observations"], after["observations"]
    require(set(first["initializers"]) == INITIALIZERS and set(first["sentinels"]) == SENTINELS,
            "wrong initializers or sentinel coverage")
    for key in ("largeTable", "initializers", "sentinels"):
        require(first[key] == last[key], f"different startup outcome for {key}")
    require(valid_digest(first["largeTable"]), "invalid report output digest")
    for observed, moved in ((first, False), (last, True)):
        require(observed["callbacks"] == expected_callbacks(moved), "unexpected callback ownership")

    def external_packages(endpoint):
        order = endpoint["runtimeInitializationOrder"]
        require(REPORT_PACKAGE in order, "missing report initialization")
        return [name for name in order if name != REPORT_PACKAGE and not name.startswith(REPORT_PACKAGE + "/")]

    external = external_packages(before)
    require(external and external == external_packages(after), "external initialization order changed")


def verify_inventory(endpoint, moved):
    expected_probes = {
        name: hashlib.sha256(source.encode("utf-8")).hexdigest() for name, source in probe_sources(moved)
    }
    require(endpoint.get("instrumentation") == expected_probes, "startup probe fingerprints differ")
    plain = endpoint["plainStartup"]
    overlay = endpoint["overlayStartup"]
    test_main = REPORT_PACKAGE + ".test"
    for inventory in (plain, overlay):
        packages = inventory["packages"]
        order = inventory["goListOrder"]
        require(order and order[-1] == test_main and len(order) == len(packages) and set(order) == set(packages),
                "incomplete startup package order")
        expect_fields(packages[test_main], {"generated": True, "defaultGODEBUG": endpoint["defaultGODEBUG"]})
        require(packages[UNIX]["native"]["SFiles"] == UNIX_ASSEMBLY, "missing reviewed native input")
    require(plain["goListOrder"] == overlay["goListOrder"], "startup probe changed package order")
    compare_overlay(plain, overlay, overlay_allowances(plain["packages"], moved))


def verify_startup(startup, args, channel, inputs):
    expect_fields(startup, {
        "schema": "report-startup-observations-v2", "baseRevision": args.base, "headRevision": args.head,
        "channel": channel, "buildChannel": CHANNELS[channel], "commonInputBlobs": inputs,
    })
    before, after = startup["base"], startup["head"]
    verify_inventory(before, False)
    verify_inventory(after, True)
    same_native_inputs(before["plainStartup"], after["plainStartup"])
    for key in ("toolchain", "defaultGODEBUG", "runtimeLoader", "runtimeOpenedFiles"):
        require(before[key] == after[key], f"different startup evidence for {key}")
    profile = before["toolchain"]
    expect_fields(profile, {name: REPORT_GO_PROFILE[name] for name in
                            ("GOVERSION", "GOOS", "GOARCH", "GOAMD64", "GOEXPERIMENT", "CGO_ENABLED")})
    tools = profile["executablesSHA256"]
    require(set(tools) == TOOL_NAMES and all(valid_digest(value) for value in tools.values()), "invalid tool identities")
    require(before["runtimeOpenedFiles"] and before["runtimeLoader"], "empty runtime observations")
    verify_observations(before, after)
    return profile


def verify_files(directory, digests):
    require(set(digests) == FILES, "incomplete result file inventory")
    results = {name: file_bytes(directory, name) for name in FILES}
    for name, data in results.items():
        require(hashlib.sha256(data).hexdigest() == digests[name], f"result digest mismatch for {name}")
    return results


def recompute_comparison(directory, results, repo):
    for side in ("base", "head"):
        stock_samples(results[f"{side}.out"])
    require(results["status.txt"] == b"0\n", "allocation run did not pass")
    outcome = subprocess.run([
        "go", "run", "./tools/benchdelta", "-base", str(directory / "base.out"), "-head", str(directory / "head.out"),
        "-max-bytes-pct", "15", "-max-allocs-pct", "10",
    ], cwd=repo, env=os.environ | {"GOENV": "off", "GOTOOLCHAIN": "local", "GOWORK": "off", "GOFLAGS": "-mod=readonly"},
        stdout=subprocess.PIPE, check=True, timeout=300)
    require(outcome.stdout == results["summary.md"], "protected evaluator produced a different summary")


def verify_channel(args, channel, expected, inputs):
    directory = args.artifacts / f"report-allocations-{channel}"
    startup_dir = args.artifacts / f"report-startup-{channel}"
    require(not directory.is_symlink() and not startup_dir.is_symlink(), "invalid artifact directory")
    raw = file_bytes(startup_dir, "report-startup.json")
    profile = verify_startup(read_json(raw), args, channel, inputs)
    receipt = read_json(file_bytes(directory, "runner.json"))
    expect_fields(receipt, expected | {
        "channel": channel, "buildChannel": CHANNELS[channel], "startupSHA256": hashlib.sha256(raw).hexdigest(),
        "toolchain": profile,
    })
    require(isinstance(receipt["version"], str) and re.fullmatch(r"\d+(?:\.\d+)*", receipt["version"], re.ASCII),
            "invalid runner image version")
    results = verify_files(directory, receipt["resultsSHA256"])
    for log, side in (("base", "base"), ("head", "head"), ("uncertified", "head")):
        fingerprints = HARNESS_LOG.findall(results[f"{log}-stock.log"].decode())
        require(fingerprints == [receipt[f"{side}_harness"]], f"wrong stock {log} harness")
    reason = (f"Memory benchmark gate invalid: base benchmark definition for package '{REPORT_PACKAGE}' "
              "does not match the resolved head harness fingerprint.")
    require(reason in results["uncertified-stock.log"].decode().splitlines(), "unexpected stock gate rejection")
    require(receipt["base_harness"] != receipt["head_harness"], "expected a report harness transition")
    recompute_comparison(directory, results, args.repo)
    return {key: receipt[key] for key in ("base_harness", "head_harness", "image", "version", "startupSHA256")}


def verify(args):
    require(args.workflow_sha == args.base and git_output(args.repo, "rev-parse", "HEAD").decode().strip() == args.base,
            "verification requires the protected workflow checkout")
    identity = verify_transition(args.repo, args.base, args.head)
    certificate = read_certificate(args.repo, identity["certificate_oid"])
    require(certificate["version"] == 1, "expected the source-pair review before measurement")
    inputs = {path: committed_file(args.repo, args.base, path) for path in REPORT_INPUT_PATHS}
    for path, oid in inputs.items():
        require(committed_file(args.repo, args.head, path) == oid, f"changed report input {path}")
    gate = "scripts/bench-gate.sh"
    expected = {
        "schema": "report-independent-allocations-v2", "base": args.base, "head": args.head,
        "workflowCommit": args.workflow_sha, "runID": args.run_id, "image": "ubuntu26",
        "count": 3, "duration": "200ms", "maxAllocsPct": 10, "maxBytesPct": 15, "workloads": WORKLOADS,
        "uncertifiedGateStatus": 2, "stockGateScriptBlob": git_output(args.repo, "rev-parse", f"{args.base}:{gate}").decode().strip(),
        "stockGateScriptSHA256": hashlib.sha256(git_output(args.repo, "show", f"{args.base}:{gate}", limit=512*1024)).hexdigest(),
    }
    for side, revision in (("base", args.base), ("head", args.head)):
        expected[f"{side}Tree"] = git_output(args.repo, "rev-parse", revision + "^{tree}").decode().strip()
    return {channel: verify_channel(args, channel, expected, inputs) for channel in CHANNELS}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", type=Path, required=True)
    parser.add_argument("--artifacts", type=lambda value: Path(value).resolve(strict=True), required=True)
    for name in ("base", "head", "run-id", "workflow-sha"):
        parser.add_argument(f"--{name}", required=True)
    try:
        print(json.dumps(verify(parser.parse_args()), indent=2, sort_keys=True))
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as error:
        print(f"Report qualification failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
