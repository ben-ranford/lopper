"""Measure the stock benchmarks against the same runner profile as the startup probes."""

import argparse
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

from report_qualification_sandbox import GO_LAUNCHER, qualification_scratch
from report_startup_qualification import checked_inputs, command, controlled_environment, git, require, toolchain_identity


WORKLOADS = {
    "./internal/lang/shared": (
        "BenchmarkCountUsage", "BenchmarkCountUsageUnicode",
        "BenchmarkCountUsageLargeGroupedDeclaration", "BenchmarkCountUsageRegexPerIdentifier",
    ),
    "./internal/report": ("BenchmarkFormatLargeTable",),
}
COUNT = 3
DURATION = "200ms"
SOURCE = Path("/source")
STOCK_SIDES = ("base", "head", "uncertified")


REPORT_PACKAGE = "github.com/ben-ranford/lopper/internal/report"
REPORT_SELECTION = "^(BenchmarkFormatLargeTable)$"


def benchmark_gate(go, script, checkout, environment, channel, base_revision, scratch):
    scratch.mkdir()
    summary = scratch / "summary.md"
    status = scratch / "status.txt"
    outputs = {side: scratch / f"{side}.out" for side in ("base", "head")}
    config = {
        **environment,
        "GO_BIN": str(go), "GO_TOOLCHAIN": "local",
        "MEMORY_BENCH_BASE": base_revision, "BUILD_CHANNEL": channel,
        "BENCH_BASE_OUTPUT": str(outputs["base"]), "BENCH_HEAD_OUTPUT": str(outputs["head"]),
        "MEMORY_BENCH_SUMMARY": str(summary), "MEMORY_BENCH_STATUS": str(status),
    }
    result = subprocess.run([str(script)], cwd=checkout, env=config, text=True, check=False,
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=900)
    return result, outputs, summary, int(status.read_text().strip())


def report_harness(log):
    pattern = (rf"^  package={re.escape(REPORT_PACKAGE)} selection={re.escape(REPORT_SELECTION)} "
               r".* harness-fingerprint=(git-hash-object:[0-9a-f]{40}) ")
    fingerprints = re.findall(pattern, log, re.MULTILINE)
    require(len(fingerprints) == 1, "stock gate did not resolve the expected report harness")
    return fingerprints[0]


def check_benchmark_samples(results):
    rows = []
    for line in results.splitlines():
        if line.startswith("Benchmark"):
            fields = line.split()
            require(len(fields) == 8 and fields[3::2] == ["ns/op", "B/op", "allocs/op"], "invalid stock sample")
            rows.append(fields[0].partition("-")[0])
    require(Counter(rows) == {name: COUNT for names in WORKLOADS.values() for name in names},
            "incomplete stock benchmark samples")


def measure(args):
    checkout = SOURCE
    side = next(name for name in STOCK_SIDES if name == args.side)
    output = Path("/out")
    inputs = checked_inputs(checkout, args.revision)
    build_channel = "dev" if args.channel == "stable" else "rolling"
    refusal = side == "uncertified"
    with qualification_scratch("lopper-report-reference-") as root:
        scratch = root / ("head" if refusal else side)
        scratch.mkdir()
        environment = controlled_environment(scratch)
        toolchain = toolchain_identity(str(GO_LAUNCHER), checkout, environment)
        command([str(GO_LAUNCHER), "mod", "verify"], checkout, environment)
        run, outputs, summary, code = benchmark_gate(
            GO_LAUNCHER, Path("/controller/scripts/bench-gate.sh"), checkout, environment,
            build_channel, args.base_revision, scratch / "stock",
        )
        (output / f"{side}-stock.log").write_text(run.stdout)
        (output / f"{side}-stock-summary.md").write_bytes(summary.read_bytes())
        fingerprint = report_harness(run.stdout)
        if refusal:
            require(run.returncode == code == 2 and "does not match the resolved head harness fingerprint" in run.stdout,
                    "uncertified stock comparator did not stop at the report harness mismatch")
            require(not any(item.exists() for item in outputs.values()), "uncertified stock gate emitted benchmark data")
        else:
            require(run.returncode == code == 0, f"stock {side} benchmark self-comparison failed")
            results = outputs[side].read_text()
            check_benchmark_samples(results)
            (output / f"{side}.out").write_text(results)
        require(checked_inputs(checkout, args.revision) == inputs, "source changed during stock gate")
    receipt = {
        "revision": args.revision, "tree": git(checkout, "rev-parse", "HEAD^{tree}").strip(),
        "side": side, "channel": args.channel, "toolchain": toolchain, "inputs": inputs,
        "fingerprint": fingerprint, "status": code,
    }
    (output / "stock.json").write_text(json.dumps(receipt) + "\n")
    return 0


def combine_stock(startup, channel, base, head):
    receipts = {}
    output = Path("/out")
    for side, revision in (("base", base), ("head", head), ("uncertified", head)):
        phase = Path("/evidence") / side
        receipt = json.loads((phase / "stock.json").read_text())
        require((receipt["side"], receipt["revision"], receipt["channel"]) == (side, revision, channel),
                f"stock receipt mismatch for {side}")
        observed = startup["head" if side == "uncertified" else side]
        require(receipt["toolchain"] == observed["toolchain"], f"benchmark toolchain differs for {side}")
        require(receipt["inputs"] == startup["commonInputBlobs"], f"source inputs differ for {side}")
        names = [f"{side}-stock.log", f"{side}-stock-summary.md"]
        if side != "uncertified":
            names.append(f"{side}.out")
        for name in names:
            (output / name).write_bytes((phase / name).read_bytes())
        receipts[side] = receipt
    require(receipts["base"]["fingerprint"] != receipts["head"]["fingerprint"],
            "expected distinct report harnesses")
    require(receipts["uncertified"]["fingerprint"] == receipts["head"]["fingerprint"] and
            receipts["uncertified"]["tree"] == receipts["head"]["tree"],
            "uncertified stock head differs from the head self-comparison")
    require([item["status"] for item in receipts.values()] == [0, 0, 2], "unexpected stock statuses")
    return receipts


def qualify(args):
    output = Path("/out")
    startup_path = Path("/startup/report-startup.json")
    startup = json.loads(startup_path.read_text())
    build_channel = "dev" if args.channel == "stable" else "rolling"
    require(startup["schema"] == "report-startup-observations-v2", "wrong startup receipt schema")
    require((startup["baseRevision"], startup["headRevision"], startup["channel"], startup["buildChannel"]) ==
            (args.base_revision, args.head_revision, args.channel, build_channel), "startup receipt mismatch")
    receipts = combine_stock(startup, args.channel, args.base_revision, args.head_revision)
    script = SOURCE / "scripts/bench-gate.sh"
    script_blob = git(SOURCE, "rev-parse", f"{args.base_revision}:scripts/bench-gate.sh").strip()
    require(git(SOURCE, "hash-object", str(script)).strip() == script_blob,
            "base gate script differs from Git")
    require(script.read_bytes() == Path("/controller/scripts/bench-gate.sh").read_bytes(),
            "controller gate script differs from the base")

    # The final evaluator runs in a fresh container with only trusted programs.
    with (output / "summary.md").open("xb") as summary_file:
        status = subprocess.run(
            ["/helpers/benchdelta", "-base", "/out/base.out", "-head", "/out/head.out",
             "-max-bytes-pct", "15", "-max-allocs-pct", "10"],
            cwd=SOURCE, env={"LC_ALL": "C", "TZ": "UTC"}, stdout=summary_file, check=False, timeout=900,
        ).returncode
    (output / "status.txt").write_text(f"{status}\n")
    receipt = {
        "schema": "report-independent-allocations-v2",
        "base": args.base_revision, "head": args.head_revision,
        "baseTree": receipts["base"]["tree"], "headTree": receipts["head"]["tree"],
        "channel": args.channel, "buildChannel": build_channel,
        "image": os.environ["ImageOS"], "version": os.environ["ImageVersion"],
        "workflowCommit": os.environ["GITHUB_SHA"], "runID": os.environ["GITHUB_RUN_ID"],
        "startupSHA256": hashlib.sha256(startup_path.read_bytes()).hexdigest(),
        "toolchain": startup["base"]["toolchain"],
        "base_harness": receipts["base"]["fingerprint"], "head_harness": receipts["head"]["fingerprint"],
        "stockGateScriptBlob": script_blob, "stockGateScriptSHA256": hashlib.sha256(script.read_bytes()).hexdigest(),
        "uncertifiedGateStatus": receipts["uncertified"]["status"],
        "count": COUNT, "duration": DURATION, "maxBytesPct": 15, "maxAllocsPct": 10,
        "workloads": WORKLOADS,
        "resultsSHA256": {name: hashlib.sha256((output / name).read_bytes()).hexdigest()
                          for name in sorted(item.name for item in output.iterdir())},
    }
    (output / "runner.json").write_text(json.dumps(receipt, indent=2, sort_keys=True) + "\n")
    return status


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-revision", required=True)
    parser.add_argument("--channel", required=True, choices=("stable", "rolling"))
    commands = parser.add_subparsers(dest="command", required=True)
    probe = commands.add_parser("measure")
    probe.add_argument("--revision", required=True)
    probe.add_argument("--side", required=True, choices=STOCK_SIDES)
    combine = commands.add_parser("compare")
    combine.add_argument("--head-revision", required=True)
    args = parser.parse_args()
    raise SystemExit(measure(args) if args.command == "measure" else qualify(args))
