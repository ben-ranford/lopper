"""Exercise receipt verification with stock benchmark rows and real Git history."""

from copy import deepcopy
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from scripts import benchmark_transition


REPO = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(REPO / "scripts"))
from report_startup_inputs import UNIX, UNIX_ASSEMBLY, runtime_input
from report_startup_qualification import probe_sources
SCRIPT = REPO / "scripts" / "verify_report_qualification.py"
CERTIFICATE = ".github/benchmark-transition.json"
GATE = "scripts/bench-gate.sh"
RUN_ID = "47254299449"
HARNESS_BASE = "git-hash-object:" + "1" * 40
HARNESS_HEAD = "git-hash-object:" + "2" * 40
SHARED = "github.com/ben-ranford/lopper/internal/lang/shared"
REPORT = "github.com/ben-ranford/lopper/internal/report"
SHARED_BENCHMARKS = (
    ("BenchmarkCountUsage", 25632, 375),
    ("BenchmarkCountUsageUnicode", 25648, 378),
    ("BenchmarkCountUsageLargeGroupedDeclaration", 26416, 386),
    ("BenchmarkCountUsageRegexPerIdentifier", 25680, 378),
)
REPORT_BENCHMARKS = (("BenchmarkFormatLargeTable", 258090, 3086),)
CHANNELS = {"stable": "dev", "rolling": "rolling"}
SENTINELS = (
    "ErrBaselineMissing", "ErrBaselineAmbiguousIdentityBridge", "ErrBaselineAlreadyExists",
    "ErrBaselineKeyMismatch", "ErrIncompleteUsageCoverage", "ErrUnknownFormat",
)
INITIALIZERS = (
    "defaultRemovalCandidateWeights", "orderedConfidenceReasonCodeValues",
    "pypiPackageSeparatorRe", "purlTypeRe", "analyseCSVHeader", "analyseCSVIdentityHeader",
    "prCommentTablePairs", "prCommentCodePairs", "prCommentTableReplacer", "prCommentCodeReplacer",
    "tableWarningReplacer", "summarySectionTemplate", "effectiveThresholdsSectionTemplate",
    "languageBreakdownSectionTemplate", "cycloneDXVEXJustificationValues",
    "baselineSnapshots", "sharedIdentityNormalizationCases", *SENTINELS,
)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def benchmark_output(*, byte_offset=0):
    rows = ["goos: linux", "goarch: amd64"]
    for package, benchmarks in ((SHARED, SHARED_BENCHMARKS), (REPORT, REPORT_BENCHMARKS)):
        rows.append(f"pkg: {package}")
        for name, memory, allocs in benchmarks:
            for sample in range(3):
                rows.append(
                    f"{name}-4\t 5000\t {33000 + sample} ns/op"
                    f"\t {memory + byte_offset + sample} B/op\t {allocs} allocs/op"
                )
        rows.append("PASS")
    return ("\n".join(rows) + "\n").encode()


def write_json(path, document):
    path.write_text(json.dumps(document) + "\n", encoding="utf-8")


def compiler_evidence(moved):
    test_main = REPORT + ".test"
    report_variant = f"{REPORT} [{test_main}]"
    fingerprints = {}
    packages = {
        UNIX: {"imports": [], "native": {"SFiles": UNIX_ASSEMBLY}, "cgoOptions": {}, "module": {}},
        report_variant: {"imports": [], "forTest": REPORT},
        test_main: {"imports": [report_variant], "generated": True, "defaultGODEBUG": ""},
    }
    additions = {}
    for name, source in probe_sources(moved):
        path = Path(name)
        suffix = path.parent.relative_to("internal/report")
        owner = report_variant if suffix == Path(".") else f"{REPORT}/{suffix}"
        packages.setdefault(owner, {"imports": [], "forTest": ""})
        digest = sha256(source.encode("utf-8"))
        fingerprints[name] = digest
        additions.setdefault(owner, {})[path.name] = digest
    overlay = deepcopy(packages)
    for owner, files in additions.items():
        overlay[owner]["go"] = files
    order = [key for key in packages if key != test_main] + [test_main]
    return {
        "instrumentation": fingerprints, "plainStartup": {"packages": packages, "goListOrder": order},
        "overlayStartup": {"packages": overlay, "goListOrder": order},
    }


class RuntimeInputTest(unittest.TestCase):
    def test_rejects_scratch_before_reading_it(self):
        with self.assertRaisesRegex(ValueError, "unexpected runtime input path"):
            runtime_input(Path("/tmp/unrelated"), "1")

    def test_system_directory_requires_a_read_only_mount(self):
        system_bin = Path("/usr/bin")
        with patch("report_startup_inputs.os.statvfs") as mount:
            mount.return_value.f_flag = 0
            with self.assertRaisesRegex(ValueError, "writable mount"):
                runtime_input(system_bin, "1")
            mount.return_value.f_flag = os.ST_RDONLY
            self.assertEqual(runtime_input(system_bin, "1"), (str(system_bin), {"kind": "directory"}))


class VerifyReportQualificationTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        scratch = tempfile.TemporaryDirectory()
        cls.addClassCleanup(scratch.cleanup)
        cls.root = Path(scratch.name)
        cls.repo = cls.root / "source"
        cls.repo.mkdir()
        cls.artifacts = cls.root / "artifacts"
        cls.artifacts.mkdir()
        cls.environment = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
        cls.environment.update(
            GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
            GOENV="off", GOTOOLCHAIN="local", GOWORK="off", GOFLAGS="-mod=readonly",
        )
        cls.make_history()
        cls.write_artifacts()

    @classmethod
    def git(cls, *arguments):
        return subprocess.run(
            ["git", *arguments], cwd=cls.repo, env=cls.environment, check=True, capture_output=True, text=True,
        ).stdout.strip()

    @classmethod
    def commit(cls, message):
        cls.git("add", "--all")
        cls.git("commit", "-qm", message)
        return cls.git("rev-parse", "HEAD")

    @classmethod
    def make_history(cls):
        cls.git("init", "-q", "--template=", "--object-format=sha1")
        cls.git("config", "user.name", "Benchmark fixture")
        cls.git("config", "user.email", "benchmark@example.invalid")
        for relative in ("go.mod", "go.sum", GATE, "internal/report/format_bench_test.go"):
            target = cls.repo / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(REPO / relative, target)
        for relative in ("tools/benchdelta", "internal/safeio", "internal/errutil"):
            shutil.copytree(REPO / relative, cls.repo / relative, ignore=shutil.ignore_patterns("*_test.go"))
        path = cls.repo / "internal/report/render.go"
        path.write_text("package report\n", encoding="utf-8")
        certificate = cls.repo / CERTIFICATE
        certificate.parent.mkdir()
        (certificate.parent / "README.md").write_text("Benchmark review fixture\n", encoding="utf-8")
        original = cls.commit("original report")
        destination = cls.repo / "internal/report/render"
        destination.mkdir()
        cls.git("mv", str(path), str(destination / "render.go"))
        move = cls.commit("reviewed report move")
        cls.git("checkout", "--detach", original)
        write_json(certificate, {
            "version": 1,
            "base_snapshot_sha256": benchmark_transition.read_snapshot(cls.repo, original).sha256,
            "head_snapshot_sha256": benchmark_transition.read_snapshot(cls.repo, move).sha256,
        })
        cls.base = cls.commit("approve source pair")
        cls.git("cherry-pick", move)
        cls.head = cls.git("rev-parse", "HEAD")
        (cls.repo / "unexpected.txt").write_text("different candidate\n", encoding="utf-8")
        cls.different_head = cls.commit("unreviewed candidate")
        cls.git("checkout", "--detach", cls.base)

    @classmethod
    def startup_receipt(cls, channel):
        profile = {
            "CGO_ENABLED": "1", "GOAMD64": "v1", "GOARCH": "amd64",
            "GOEXPERIMENT": "", "GOOS": "linux", "GOVERSION": "go1.27.4",
            "executablesSHA256": {
                name: sha256(name.encode()) for name in ("go", "compile", "link", "asm", "cgo", "cc", "cxx")
            },
        }
        observations = {
            "largeTable": sha256(b"fixed report output"),
            "initializers": {name: sha256(name.encode()) for name in INITIALIZERS},
            "sentinels": {name: name + " message" for name in SENTINELS},
        }
        endpoint = {
            "toolchain": profile, "defaultGODEBUG": "",
            "runtimeLoader": {"NEEDED": ["libc.so.6"], "RPATH": [], "RUNPATH": []},
            "runtimeOpenedFiles": {"/etc/ld.so.cache": {"kind": "regular", "sha256": sha256(b"loader")}},
        }
        shared_order = ["internal/bytealg", "runtime", "testing"]
        base = endpoint | compiler_evidence(False) | {
            "runtimeInitializationOrder": [*shared_order, REPORT],
            "observations": observations | {
                "callbacks": {
                    "Normalize": f"{REPORT}.normalizeSnapshotReport",
                    "Repair": f"{REPORT}.repairSnapshotReport",
                    "UnsupportedSchema": f"{REPORT}.unsupportedBaselineSnapshotSchemaError",
                    "ValidateKey": f"{REPORT}.ValidateBaselineSnapshotKey",
                },
            },
        }
        head = endpoint | compiler_evidence(True) | {
            "runtimeInitializationOrder": [*shared_order, f"{REPORT}/internal/domain", f"{REPORT}/baseline",
                                           f"{REPORT}/render", REPORT],
            "observations": observations | {
                "callbacks": {
                    "Normalize": f"{REPORT}/baseline.normalizeSnapshotReport",
                    "Repair": f"{REPORT}/baseline.repairSnapshotReport",
                    "UnsupportedSchema": f"{REPORT}/baseline.unsupportedBaselineSnapshotSchemaError",
                    "ValidateKey": f"{REPORT}/baseline.ValidateSnapshotKey",
                },
            },
        }
        return {
            "schema": "report-startup-observations-v2", "baseRevision": cls.base, "headRevision": cls.head,
            "channel": channel, "buildChannel": CHANNELS[channel], "base": base, "head": head,
            "commonInputBlobs": {
                name: cls.git("rev-parse", f"{cls.base}:{name}")
                for name in ("go.mod", "go.sum", "internal/report/format_bench_test.go")
            },
        }

    @classmethod
    def allocation_receipt(cls, channel, startup, startup_sha256):
        return {
            "schema": "report-independent-allocations-v2", "base": cls.base, "head": cls.head,
            "baseTree": cls.git("rev-parse", cls.base + "^{tree}"),
            "headTree": cls.git("rev-parse", cls.head + "^{tree}"),
            "base_harness": HARNESS_BASE, "head_harness": HARNESS_HEAD,
            "channel": channel, "buildChannel": CHANNELS[channel], "image": "ubuntu26", "version": "20261129.15.1",
            "workflowCommit": cls.base, "runID": RUN_ID, "startupSHA256": startup_sha256,
            "toolchain": startup["base"]["toolchain"],
            "stockGateScriptBlob": cls.git("rev-parse", f"{cls.base}:{GATE}"),
            "stockGateScriptSHA256": sha256((cls.repo / GATE).read_bytes()),
            "uncertifiedGateStatus": 2, "count": 3, "duration": "200ms", "maxBytesPct": 15, "maxAllocsPct": 10,
            "workloads": {
                "./internal/lang/shared": [name for name, _, _ in SHARED_BENCHMARKS],
                "./internal/report": [name for name, _, _ in REPORT_BENCHMARKS],
            },
        }

    @classmethod
    def write_artifacts(cls):
        for channel in CHANNELS:
            allocation = cls.artifacts / f"report-allocations-{channel}"
            startup_dir = cls.artifacts / f"report-startup-{channel}"
            allocation.mkdir()
            startup_dir.mkdir()
            startup = cls.startup_receipt(channel)
            startup_file = startup_dir / "report-startup.json"
            write_json(startup_file, startup)
            report = cls.allocation_receipt(channel, startup, sha256(startup_file.read_bytes()))
            for side, harness, offset in (("base", HARNESS_BASE, 0), ("head", HARNESS_HEAD, 5)):
                (allocation / f"{side}.out").write_bytes(benchmark_output(byte_offset=offset))
                (allocation / f"{side}-stock.log").write_text(
                    f"  package={REPORT} selection=^(BenchmarkFormatLargeTable)$ "
                    f"fixture rows=3 harness-fingerprint={harness} count=3\n",
                    encoding="utf-8",
                )
                (allocation / f"{side}-stock-summary.md").write_text("Fixture self-comparison passed\n", encoding="utf-8")
            (allocation / "uncertified-stock.log").write_text(
                (allocation / "head-stock.log").read_text(encoding="utf-8")
                + f"Memory benchmark gate invalid: base benchmark definition for package '{REPORT}' "
                "does not match the resolved head harness fingerprint.\n", encoding="utf-8",
            )
            (allocation / "uncertified-stock-summary.md").write_text("Comparison status: invalid\n", encoding="utf-8")
            (allocation / "status.txt").write_bytes(b"0\n")
            evaluation = subprocess.run(
                [
                    "go", "run", "./tools/benchdelta", "-base", str(allocation / "base.out"),
                    "-head", str(allocation / "head.out"), "-max-bytes-pct", "15", "-max-allocs-pct", "10",
                ],
                cwd=cls.repo, env=cls.environment, stdout=subprocess.PIPE, check=True, timeout=300,
            )
            (allocation / "summary.md").write_bytes(evaluation.stdout)
            report["resultsSHA256"] = {path.name: sha256(path.read_bytes()) for path in allocation.iterdir()}
            write_json(allocation / "runner.json", report)

    def setUp(self):
        scratch = tempfile.TemporaryDirectory(dir=self.root)
        self.addCleanup(scratch.cleanup)
        self.evidence = Path(scratch.name) / "artifacts"
        shutil.copytree(self.artifacts, self.evidence)
        self.stable = self.evidence / "report-allocations-stable"

    def verify(self, **overrides):
        options = {
            "repo": self.repo, "artifacts": self.evidence, "base": self.base, "head": self.head,
            "run-id": RUN_ID, "workflow-sha": self.base,
        }
        options.update(overrides)
        return subprocess.run(
            [sys.executable, "-B", str(SCRIPT), *(f"--{key}={value}" for key, value in options.items())],
            cwd=REPO, env=self.environment, capture_output=True, text=True, check=False, timeout=600,
        )

    def replace_result(self, name, data, *, refresh_digest=True):
        (self.stable / name).write_bytes(data)
        if refresh_digest:
            receipt = self.stable / "runner.json"
            report = json.loads(receipt.read_bytes())
            report["resultsSHA256"][name] = sha256(data)
            write_json(receipt, report)

    def assert_rejected(self, completed, diagnostic):
        self.assertEqual(completed.returncode, 1, completed.stderr)
        self.assertIn(diagnostic, completed.stderr)

    def test_cli_verifies_both_channels_against_protected_checkout(self):
        completed = self.verify()
        self.assertEqual(completed.returncode, 0, completed.stderr)
        receipt = json.loads(completed.stdout)
        self.assertEqual(set(receipt), set(CHANNELS))
        for channel in CHANNELS:
            with self.subTest(channel=channel):
                self.assertEqual(receipt[channel]["base_harness"], HARNESS_BASE)
                self.assertEqual(receipt[channel]["head_harness"], HARNESS_HEAD)

    def test_rejects_rows_in_wrong_package_with_matching_digests(self):
        raw = benchmark_output().replace(f"pkg: {REPORT}".encode(), f"pkg: {REPORT}/render".encode())
        self.replace_result("head.out", raw)
        self.assert_rejected(self.verify(), "wrong package, benchmark or number of samples")

    def test_rejects_missing_sample_with_matching_digests(self):
        raw = (self.stable / "head.out").read_bytes()
        line = next(row for row in raw.splitlines(keepends=True) if row.startswith(b"BenchmarkFormatLargeTable"))
        self.replace_result("head.out", raw.replace(line, b"", 1))
        self.assert_rejected(self.verify(), "wrong package, benchmark or number of samples")

    def test_rejects_changed_raw_result_with_retained_digest(self):
        self.replace_result("head.out", benchmark_output(byte_offset=7), refresh_digest=False)
        self.assert_rejected(self.verify(), "result digest mismatch for head.out")

    def test_rejects_candidate_checkout_as_protected_authority(self):
        self.assert_rejected(
            self.verify(base=self.head, **{"workflow-sha": self.head}),
            "verification requires the protected workflow checkout",
        )

    def test_rejects_candidate_outside_the_reviewed_snapshot(self):
        self.assert_rejected(self.verify(head=self.different_head), "candidate snapshot differs")

    def test_rejects_reordered_external_initializers_with_matching_digests(self):
        def reorder(observation):
            order = observation["head"]["runtimeInitializationOrder"]
            order[0], order[1] = order[1], order[0]

        self.change_startup(reorder)
        self.assert_rejected(self.verify(), "external initialization order changed")

    def change_startup(self, change):
        startup = self.evidence / "report-startup-stable" / "report-startup.json"
        observation = json.loads(startup.read_bytes())
        change(observation)
        write_json(startup, observation)
        receipt = self.stable / "runner.json"
        allocation = json.loads(receipt.read_bytes())
        allocation["startupSHA256"] = sha256(startup.read_bytes())
        write_json(receipt, allocation)

    def test_rejects_missing_compiler_inventory_with_matching_digests(self):
        self.change_startup(lambda evidence: evidence["base"].pop("plainStartup"))
        self.assert_rejected(self.verify(), "plainStartup")

    def test_rejects_wrong_probe_fingerprints_with_matching_digests(self):
        self.change_startup(lambda evidence: evidence["head"]["instrumentation"].clear())
        self.assert_rejected(self.verify(), "startup probe fingerprints differ")

    def test_checks_the_uncertified_harness_and_failure_reason(self):
        original = (self.stable / "uncertified-stock.log").read_bytes()
        wrong = original.replace(HARNESS_HEAD.encode(), HARNESS_BASE.encode())
        self.replace_result("uncertified-stock.log", wrong)
        self.assert_rejected(self.verify(), "wrong stock uncertified harness")
        self.replace_result("uncertified-stock.log", original.splitlines(keepends=True)[0])
        self.assert_rejected(self.verify(), "unexpected stock gate rejection")

    def test_recomputes_summary_even_when_changed_summary_digest_matches(self):
        self.replace_result("summary.md", b"Unverified benchmark summary\n")
        self.assert_rejected(self.verify(), "protected evaluator produced a different summary")


if __name__ == "__main__":
    unittest.main()
