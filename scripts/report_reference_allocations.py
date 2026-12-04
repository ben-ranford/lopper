"""Measure the stock benchmarks against the same runner profile as the startup probes."""

import argparse
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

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


def stock_benchmarks(go, checkout, environment, channel, output):
    flags = ["-ldflags", f"-X github.com/ben-ranford/lopper/internal/version.buildChannel={channel}"]
    for package, workloads in WORKLOADS.items():
        selection = "^(" + "|".join(workloads) + ")$"
        result = command([go, "test", *flags, "-run", "^$", "-bench", selection, "-benchmem",
                          f"-count={COUNT}", f"-benchtime={DURATION}", package], checkout, environment)
        output.write(result)
        rows = re.findall(r"^(Benchmark\w+)(?:-\d+)?\s+\d+\s+.* B/op\s+\d+ allocs/op\s*$",
                          result, re.MULTILINE)
        require(Counter(rows) == {name: COUNT for name in workloads}, f"incomplete benchmark samples for {package}")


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
    with tempfile.TemporaryDirectory(prefix="lopper-report-reference-") as scratch:
        root = Path(scratch)
        for side, checkout, revision in (("base", before, args.base_revision), ("head", after, args.head_revision)):
            require(checked_inputs(checkout, revision) == startup["commonInputBlobs"], "source inputs changed")
            side_root = root / side
            side_root.mkdir()
            environment = controlled_environment(side_root)
            require(toolchain_identity(str(go), checkout, environment) == startup[side]["toolchain"],
                    "benchmark toolchain differs from startup probe")
            command([str(go), "mod", "download"], checkout, environment)
            command([str(go), "mod", "verify"], checkout, environment)
            with (output / f"{side}.out").open("w", encoding="utf-8") as rows:
                stock_benchmarks(str(go), checkout, environment, build_channel, rows)
            require(checked_inputs(checkout, revision) == startup["commonInputBlobs"], "source changed during benchmark")

        # The repository's evaluator comes from the pinned base and retains the stock limits.
        status = subprocess.run(
            [str(go), "run", "./tools/benchdelta", "-base", str(output / "base.out"),
             "-head", str(output / "head.out"), "-max-bytes-pct", "15", "-max-allocs-pct", "10",
             "-summary-out", str(output / "summary.md")],
            cwd=before, env=controlled_delta_environment(root), check=False, timeout=900,
        ).returncode
    (output / "status.txt").write_text(f"{status}\n")
    receipt = {
        "schema": "report-independent-allocations-v1",
        "base": args.base_revision, "head": args.head_revision,
        "baseTree": git(before, "rev-parse", "HEAD^{tree}").strip(),
        "headTree": git(after, "rev-parse", "HEAD^{tree}").strip(),
        "channel": args.channel, "buildChannel": build_channel,
        "image": os.environ["ImageOS"], "version": os.environ["ImageVersion"],
        "workflowCommit": os.environ["GITHUB_SHA"], "runID": os.environ["GITHUB_RUN_ID"],
        "startupSHA256": hashlib.sha256(startup_path.read_bytes()).hexdigest(),
        "toolchain": startup["base"]["toolchain"],
        "count": COUNT, "duration": DURATION, "maxBytesPct": 15, "maxAllocsPct": 10,
        "workloads": WORKLOADS,
        "resultsSHA256": {name: hashlib.sha256((output / name).read_bytes()).hexdigest()
                          for name in ("base.out", "head.out", "summary.md", "status.txt")},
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
