"""Measure the stock benchmarks against the same runner profile as the startup probes."""

import argparse
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

from report_qualification_sandbox import qualification_scratch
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
    before, after, go, startup_path = (Path(value).resolve(strict=True)
                                      for value in (args.base, args.head, args.go, args.startup))
    output = Path(args.output).resolve()
    output.mkdir()
    require(git(after, "merge-base", args.base_revision, args.head_revision).strip() == args.base_revision,
            "source pair is not ordered")
    startup = json.loads(startup_path.read_text())
    build_channel = "dev" if args.channel == "stable" else "rolling"
    require(startup["schema"] == "report-startup-observations-v2", "wrong startup receipt schema")
    require((startup["baseRevision"], startup["headRevision"], startup["channel"], startup["buildChannel"]) ==
            (args.base_revision, args.head_revision, args.channel, build_channel), "startup receipt mismatch")
    script = before / "scripts" / "bench-gate.sh"
    script_blob = git(before, "rev-parse", f"{args.base_revision}:scripts/bench-gate.sh").strip()
    require(git(before, "hash-object", str(script)).strip() == script_blob, "base gate script differs from Git")
    fingerprints = {}
    with qualification_scratch("lopper-report-reference-") as root:
        for side, checkout, revision in (("base", before, args.base_revision), ("head", after, args.head_revision)):
            require(checked_inputs(checkout, revision) == startup["commonInputBlobs"], "source inputs changed")
            side_root = root / side
            side_root.mkdir()
            environment = controlled_environment(side_root)
            require(toolchain_identity(str(go), checkout, environment) == startup[side]["toolchain"],
                    "benchmark toolchain differs from startup probe")
            command([str(go), "mod", "verify"], checkout, environment)
            run, outputs, summary, code = benchmark_gate(go, script, checkout, environment, build_channel,
                                                          revision, side_root / "self")
            (output / f"{side}-stock.log").write_text(run.stdout)
            (output / f"{side}-stock-summary.md").write_bytes(summary.read_bytes())
            require(run.returncode == code == 0, f"stock {side} benchmark self-comparison failed")
            fingerprints[side] = report_harness(run.stdout)
            results = outputs[side].read_text()
            check_benchmark_samples(results)
            (output / f"{side}.out").write_text(results)
            require(checked_inputs(checkout, revision) == startup["commonInputBlobs"], "source changed during benchmark")

        require(fingerprints["base"] != fingerprints["head"], "expected distinct report harnesses")
        run, outputs, summary, code = benchmark_gate(go, script, after, environment, build_channel,
                                                      args.base_revision, root / "uncertified")
        (output / "uncertified-stock.log").write_text(run.stdout)
        (output / "uncertified-stock-summary.md").write_bytes(summary.read_bytes())
        require(run.returncode == code == 2 and "does not match the resolved head harness fingerprint" in run.stdout,
                "uncertified stock comparator did not stop at the report harness mismatch")
        require(not any(item.exists() for item in outputs.values()), "uncertified stock gate emitted benchmark data")
        require(report_harness(run.stdout) == fingerprints["head"], "uncertified stock head harness differs")
        require(checked_inputs(after, args.head_revision) == startup["commonInputBlobs"], "source changed during stock gate")

        # Compare the selected raw outputs from the two independent exact checkout measurements.
        with (output / "summary.md").open("xb") as summary_file:
            status = subprocess.run(
                ["/helpers/benchdelta", "-base", str(output / "base.out"),
                 "-head", str(output / "head.out"), "-max-bytes-pct", "15", "-max-allocs-pct", "10"],
                cwd=before, env=controlled_delta_environment(root), stdout=summary_file, check=False, timeout=900,
            ).returncode
    (output / "status.txt").write_text(f"{status}\n")
    receipt = {
        "schema": "report-independent-allocations-v2",
        "base": args.base_revision, "head": args.head_revision,
        "baseTree": git(before, "rev-parse", "HEAD^{tree}").strip(),
        "headTree": git(after, "rev-parse", "HEAD^{tree}").strip(),
        "channel": args.channel, "buildChannel": build_channel,
        "image": os.environ["ImageOS"], "version": os.environ["ImageVersion"],
        "workflowCommit": os.environ["GITHUB_SHA"], "runID": os.environ["GITHUB_RUN_ID"],
        "startupSHA256": hashlib.sha256(startup_path.read_bytes()).hexdigest(),
        "toolchain": startup["base"]["toolchain"],
        "base_harness": fingerprints["base"], "head_harness": fingerprints["head"],
        "stockGateScriptBlob": script_blob, "stockGateScriptSHA256": hashlib.sha256(script.read_bytes()).hexdigest(),
        "uncertifiedGateStatus": code,
        "count": COUNT, "duration": DURATION, "maxBytesPct": 15, "maxAllocsPct": 10,
        "workloads": WORKLOADS,
        "resultsSHA256": {name: hashlib.sha256((output / name).read_bytes()).hexdigest()
                          for name in sorted(item.name for item in output.iterdir())},
    }
    (output / "runner.json").write_text(json.dumps(receipt, indent=2, sort_keys=True) + "\n")
    return status


def controlled_delta_environment(root):
    scratch = root / "delta"
    scratch.mkdir()
    return controlled_environment(scratch)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for option in ("go", "startup", "base", "base-revision", "head", "head-revision", "output"):
        parser.add_argument(f"--{option}", required=True)
    parser.add_argument("--channel", required=True, choices=("stable", "rolling"))
    raise SystemExit(measure(parser.parse_args()))
