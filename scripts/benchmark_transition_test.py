import hashlib
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from scripts import benchmark_transition as transition


SCRIPT = Path(__file__).with_name("benchmark_transition.py").resolve()
CERTIFICATE = Path(".github/benchmark-transition.json")


class BenchmarkTransitionTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.repo = Path(directory.name)
        self.environment = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
        self.environment.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        self.git("init", "-q", "--template=", "--object-format=sha1")
        self.git("config", "user.name", "Benchmark fixture")
        self.git("config", "user.email", "benchmark@example.invalid")
        self.git("config", "core.autocrlf", "false")
        self.write("go.mod", "module example.invalid/report\n")
        self.write("go.sum", "fixture module checksum\n")
        self.write(".github/workflows/ci.yml", "name: benchmark\n")
        self.write("internal/report/format_bench_test.go", "package report\n")
        self.write("report/fixture.txt", "stable data\n")
        self.write("report/render.go", "package report\n")
        self.initial = self.commit("original package")
        (self.repo / "report" / "render").mkdir()
        self.git("mv", "report/render.go", "report/render/render.go")
        self.write("report/render/render.go", "package render\n")
        self.move = self.commit("move report rendering")

    def git(self, *arguments, input_data=None):
        return subprocess.run(
            ["git", *arguments], cwd=self.repo, env=self.environment,
            input=input_data, capture_output=True, check=True,
        ).stdout

    def write(self, relative, content):
        path = self.repo / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content.encode("utf-8"))

    def commit(self, message):
        self.git("add", "--all")
        self.git("commit", "-qm", message)
        return self.head()

    def head(self):
        return self.git("rev-parse", "HEAD").decode("ascii").strip()

    def install_certificate(self, **fields):
        expected = {
            "version": 1,
            "base_snapshot_sha256": transition.read_snapshot(self.repo, self.initial).sha256,
            "head_snapshot_sha256": transition.read_snapshot(self.repo, self.move).sha256,
        }
        expected.update(fields)
        self.git("checkout", "--detach", self.initial)
        self.write(CERTIFICATE, json.dumps(expected))
        base = self.commit("install reviewed certificate")
        self.git("cherry-pick", self.move)
        return base, self.head(), expected

    def test_snapshot_digest_includes_paths_modes_and_blob_ids(self):
        digest = hashlib.sha256(b"lopper-benchmark-snapshot-v1\0")
        entries = [
            (".github", None),
            (".github/workflows", None),
            (".github/workflows/ci.yml", b"name: benchmark\n"),
            ("go.mod", b"module example.invalid/report\n"),
            ("go.sum", b"fixture module checksum\n"),
            ("internal", None),
            ("internal/report", None),
            ("internal/report/format_bench_test.go", b"package report\n"),
            ("report", None),
            ("report/fixture.txt", b"stable data\n"),
            ("report/render.go", b"package report\n"),
        ]
        for relative, content in entries:
            if content is None:
                header = b"040000 tree -"
            else:
                oid = self.git("hash-object", "--stdin", input_data=content).strip()
                header = b"100644 blob " + oid
            digest.update(header + b"\t" + relative.encode("ascii") + b"\0")
        self.assertEqual(transition.read_snapshot(self.repo, self.initial).sha256, digest.hexdigest())

    def test_cli_verifies_the_committed_pair(self):
        base, head, expected = self.install_certificate()
        self.write(CERTIFICATE, "uncommitted editing must not affect the receipt")
        self.write("report/fixture.txt", "uncommitted fixture edit")
        self.git("add", "report/fixture.txt")
        self.write("untracked.txt", "untracked note")
        command = [sys.executable, str(SCRIPT), "verify", "--repo", str(self.repo), base, head]
        completed = subprocess.run(command, capture_output=True, text=True, check=True)
        result = json.loads(completed.stdout)
        self.assertEqual(result["base_commit"], base)
        self.assertEqual(result["head_commit"], head)
        certificate_oid = self.git("rev-parse", f"{base}:{CERTIFICATE.as_posix()}").decode("ascii").strip()
        self.assertEqual(result["certificate_oid"], certificate_oid)
        self.assertEqual(result["base_snapshot_sha256"], expected["base_snapshot_sha256"])
        self.assertEqual(result["head_snapshot_sha256"], expected["head_snapshot_sha256"])

    def test_rejects_missing_base_certificate_even_when_candidate_supplies_one(self):
        self.write(CERTIFICATE, "{}")
        head = self.commit("candidate adds a certificate")
        with self.assertRaisesRegex(transition.TransitionError, "missing from the protected base"):
            transition.verify_transition(self.repo, self.initial, head)

    def test_rejects_changed_removed_and_executable_certificates(self):
        base, head, _ = self.install_certificate()
        self.write(CERTIFICATE, "{}")
        changed_head = self.commit("edit the certificate")
        with self.assertRaisesRegex(transition.TransitionError, "must retain"):
            transition.verify_transition(self.repo, base, changed_head)

        for arguments, diagnostic in (
            (("rm", CERTIFICATE.as_posix()), "must retain"),
            (("update-index", "--chmod=+x", CERTIFICATE.as_posix()), "regular non-executable"),
        ):
            with self.subTest(command=arguments[0]):
                self.git("checkout", "--detach", head)
                self.git(*arguments)
                self.git("commit", "-qm", "modify the certificate")
                changed_head = self.head()
                with self.assertRaisesRegex(transition.TransitionError, diagnostic):
                    transition.verify_transition(self.repo, base, changed_head)

    def test_rejects_either_incorrect_expected_snapshot(self):
        for side, diagnostic in (
            ("base", "protected base snapshot differs"),
            ("head", "candidate snapshot differs"),
        ):
            with self.subTest(side=side):
                base, head, _ = self.install_certificate(**{f"{side}_snapshot_sha256": "0" * 64})
                with self.assertRaisesRegex(transition.TransitionError, diagnostic):
                    transition.verify_transition(self.repo, base, head)

    def test_rejects_ordinary_changes_outside_the_move(self):
        base, head, _ = self.install_certificate()
        for path in ("go.mod", "report/fixture.txt", ".github/workflows/ci.yml"):
            with self.subTest(path=path):
                self.git("checkout", "--detach", head)
                self.write(path, "unreviewed change\n")
                changed = self.commit(f"edit {path}")
                with self.assertRaisesRegex(transition.TransitionError, "candidate snapshot differs"):
                    transition.verify_transition(self.repo, base, changed)

    def test_rejects_fixture_rename_and_mode_change(self):
        base, head, _ = self.install_certificate()
        for arguments in (
            ("mv", "report/fixture.txt", "report/input.txt"),
            ("update-index", "--chmod=+x", "report/fixture.txt"),
        ):
            with self.subTest(command=arguments[0]):
                self.git("checkout", "--detach", head)
                self.git(*arguments)
                self.git("commit", "-qm", "edit fixture metadata")
                changed_head = self.head()
                with self.assertRaisesRegex(transition.TransitionError, "candidate snapshot differs"):
                    transition.verify_transition(self.repo, base, changed_head)

    def test_rejects_mutable_identifiers_and_unrelated_topology(self):
        base, _, expected = self.install_certificate()
        with self.assertRaisesRegex(transition.TransitionError, "full lowercase commit SHAs"):
            transition.verify_transition(self.repo, base, "HEAD")
        with self.assertRaisesRegex(transition.TransitionError, "distinct revisions"):
            transition.verify_transition(self.repo, base, base)
        self.git("checkout", "--detach", self.move)
        self.write(CERTIFICATE, json.dumps(expected))
        unrelated = self.commit("independent certificate copy")
        with self.assertRaisesRegex(transition.TransitionError, "must be an ancestor"):
            transition.verify_transition(self.repo, base, unrelated)

    def report_inputs(self, base, head, *, script=SCRIPT, admit=False, **changes):
        profile = json.dumps(transition.REPORT_GO_PROFILE)
        flags = {
            "package": transition.REPORT_PACKAGE,
            "selection": transition.REPORT_SELECTION,
            "count": "3",
            "duration": "200ms",
            "base-harness": "git-hash-object:" + "1" * 40,
            "head-harness": "git-hash-object:" + "2" * 40,
            "linker-flags": "-X github.com/ben-ranford/lopper/internal/version.buildChannel=dev",
            "base-godebug": "",
            "head-godebug": "",
            "base-go-profile": profile,
            "head-go-profile": profile,
        }
        flags.update(changes)
        arguments = [f"--{name}={value}" for name, value in flags.items()]
        if admit:
            arguments.append("--admit")
        return subprocess.run(
            [sys.executable, str(script), "report-inputs", "--repo", str(self.repo), base, head, *arguments],
            capture_output=True, text=True, check=False,
        )

    def test_report_inputs_records_source_and_go_configuration(self):
        base, head, _ = self.install_certificate()
        result = self.report_inputs(base, head)
        self.assertEqual(result.returncode, 0, result.stderr)
        receipt = json.loads(result.stdout)
        self.assertEqual(receipt["go_profile"], transition.REPORT_GO_PROFILE)
        self.assertEqual(receipt["default_godebug"], "")
        self.assertEqual(set(receipt["report_inputs"]), set(transition.REPORT_INPUT_PATHS))
        self.assertNotIn("approved", receipt)

    def test_report_profile_checks_the_disabled_go_configuration_file(self):
        base, head, _ = self.install_certificate()
        for configured, allowed in (("off", True), (str(self.repo / "goenv"), False)):
            with self.subTest(configured=configured):
                observed = json.loads(subprocess.check_output(
                    ["go", "env", "-json", "GOENV"], cwd=self.repo,
                    env=dict(self.environment, GOENV=configured, GOTOOLCHAIN="local"), text=True,
                ))
                profile = json.dumps({**transition.REPORT_GO_PROFILE, **observed})
                result = self.report_inputs(base, head, **{"base-go-profile": profile, "head-go-profile": profile})
                self.assertEqual(result.returncode, 0 if allowed else 2, result.stderr)
                if not allowed:
                    self.assertIn("unsupported report benchmark Go profile", result.stderr)

    def test_report_inputs_rejects_profile_and_workload_mismatches(self):
        base, head, _ = self.install_certificate()
        for key, value, diagnostic in (
            ("selection", "^BenchmarkOther$", "unsupported report benchmark invocation"),
            ("count", "4", "unsupported report benchmark invocation"),
            ("base-harness", "unavailable", "invalid report benchmark harness fingerprint"),
            ("linker-flags", "-s", "unsupported report benchmark linker flags"),
            ("head-godebug", "panicnil=1", "GODEBUG defaults differ"),
            ("base-go-profile", "{}", "unsupported report benchmark Go profile"),
            ("head-go-profile", "{}", "unsupported report benchmark Go profile"),
        ):
            with self.subTest(key=key):
                result = self.report_inputs(base, head, **{key: value})
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertEqual(result.stdout, "")
                self.assertIn(diagnostic, result.stderr)

    def test_report_inputs_still_requires_unchanged_workload_with_matching_snapshot_pins(self):
        self.git("checkout", "--detach", self.initial)
        self.write("internal/report/format_bench_test.go", "package report\n\n// benchmark fixture changed\n")
        self.move = self.commit("edit benchmark fixture")
        base, head, _ = self.install_certificate()
        result = self.report_inputs(base, head)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("reviewed report input changed: internal/report/format_bench_test.go", result.stderr)

    def qualification(self):
        tools = {name: "a" * 64 for name in transition.TOOL_NAMES}
        channels = {}
        for offset, name in enumerate(("stable", "rolling")):
            channels[name] = {
                "base_harness": "git-hash-object:" + "1" * 40,
                "head_harness": "git-hash-object:" + "2" * 40,
                "default_godebug": "",
                "toolchain_sha256": tools,
                "runner_image": "ubuntu26",
                "runner_image_version": "20261129.15.1",
                "startup": {"artifact_id": offset * 2 + 101, "sha256": str(offset * 2 + 1) * 64},
                "allocations": {"artifact_id": offset * 2 + 102, "sha256": str(offset * 2 + 2) * 64},
            }
        return {
            "repository": "ben-ranford/lopper",
            "source_base": self.initial,
            "source_head": self.move,
            "run_id": 100,
            "inputs": {
                path: self.git("rev-parse", f"{self.initial}:{path}").decode("ascii").strip()
                for path in transition.REPORT_INPUT_PATHS
            },
            "channels": channels,
        }

    def test_source_identity_receipt_alone_cannot_admit_comparison(self):
        base, head, _ = self.install_certificate()
        with self.assertRaisesRegex(transition.TransitionError, "missing the independent report qualification"):
            transition.verify_transition(self.repo, base, head, require_qualification=True)

    def test_report_admission_binds_both_channels_and_live_profile(self):
        proof = self.qualification()
        base, head, _ = self.install_certificate(version=2, qualification=proof)
        profile = json.dumps(dict(transition.REPORT_GO_PROFILE, GOTOOLDIR="/fixture/tool"))
        flags = {
            "protected_base": base,
            "candidate": head,
            "package": transition.REPORT_PACKAGE,
            "selection": transition.REPORT_SELECTION,
            "count": "3",
            "duration": "200ms",
            "base_harness": "git-hash-object:" + "1" * 40,
            "head_harness": "git-hash-object:" + "2" * 40,
            "base_godebug": "",
            "head_godebug": "",
            "base_go_profile": profile,
            "head_go_profile": profile,
            "go_bin": "/fixture/bin/go",
            "runner_image": "ubuntu26",
            "runner_image_version": "20261129.15.1",
            "admit": True,
        }
        with patch.object(transition, "report_tools", return_value=proof["channels"]["stable"]["toolchain_sha256"]):
            for channel, build in transition.CHANNELS.items():
                with self.subTest(channel=channel):
                    args = SimpleNamespace(
                        **flags, linker_flags=f"-X github.com/ben-ranford/lopper/internal/version.buildChannel={build}",
                    )
                    result = transition.verify_report_inputs(self.repo, args)
                    self.assertEqual(result["qualification_channel"], channel)
                    self.assertEqual(result["qualification_run"], 100)
                    self.assertEqual(result["qualification_artifacts"]["startup"], proof["channels"][channel]["startup"])
                    args.head_harness = "git-hash-object:" + "3" * 40
                    with self.assertRaisesRegex(transition.TransitionError, "differs from the independent qualification"):
                        transition.verify_report_inputs(self.repo, args)
                    args.head_harness = flags["head_harness"]
                    args.runner_image_version = "20261201.1.0"
                    with self.assertRaisesRegex(transition.TransitionError, "differs from the independent qualification"):
                        transition.verify_report_inputs(self.repo, args)

    def test_report_admission_rejects_incomplete_reused_or_different_review_evidence(self):
        for case in ("missing rolling", "reused artifact", "wrong source"):
            with self.subTest(case=case):
                proof = self.qualification()
                if case == "missing rolling":
                    proof["channels"].pop("rolling")
                    diagnostic = "requires stable and rolling"
                elif case == "reused artifact":
                    proof["channels"]["rolling"]["startup"] = proof["channels"]["stable"]["startup"]
                    diagnostic = "artifacts must be distinct"
                else:
                    proof["source_head"] = proof["source_base"]
                    diagnostic = "source head differs"
                base, head, _ = self.install_certificate(version=2, qualification=proof)
                with self.assertRaisesRegex(transition.TransitionError, diagnostic):
                    transition.verify_transition(self.repo, base, head, require_qualification=True)

    def test_report_admission_subprocess_reads_the_verifier_from_the_fixture_base(self):
        if not all(Path(f"/usr/bin/{compiler}").is_file() for compiler in ("gcc", "g++")):
            self.skipTest("native C toolchain paths are unavailable")
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        scratch_path = Path(scratch.name)
        go = scratch_path / "go"
        go.write_bytes(b"fixture Go launcher\n")
        tools = scratch_path / "tools"
        tools.mkdir()
        for name in ("compile", "link", "asm", "cgo"):
            (tools / name).write_bytes(f"fixture Go {name}\n".encode("ascii"))
        verifier_path = "scripts/benchmark_transition.py"
        self.git("checkout", "--detach", self.initial)
        self.write(verifier_path, SCRIPT.read_text(encoding="utf-8"))
        self.initial = self.commit("install verifier in the fixture base")
        self.git("cherry-pick", self.move)
        self.move = self.head()
        proof = self.qualification()
        for channel in proof["channels"].values():
            channel["toolchain_sha256"] = transition.report_tools(str(go), str(tools))
        base, head, _ = self.install_certificate(version=2, qualification=proof)
        verifier = scratch_path / "protected-verifier.py"
        verifier.write_bytes(self.git("cat-file", "blob", f"{base}:{verifier_path}"))
        profile = json.dumps(dict(transition.REPORT_GO_PROFILE, GOTOOLDIR=str(tools)))
        options = {
            "script": verifier,
            "base-go-profile": profile,
            "head-go-profile": profile,
            "go-bin": str(go),
            "runner-image": "ubuntu26",
            "runner-image-version": "20261129.15.1",
        }
        # A committed fixture supplies the source boundary for this subprocess.
        # The production caller still authenticates the live protected ref.
        result = self.report_inputs(base, head, admit=True, **options)
        self.assertEqual(result.returncode, 0, result.stderr)
        receipt = json.loads(result.stdout)
        self.assertEqual(receipt["qualification_artifacts"]["allocations"], proof["channels"]["stable"]["allocations"])

        self.write("unreviewed.txt", "new tracked input\n")
        changed = self.commit("change the candidate outside the qualified pair")
        rejected = self.report_inputs(base, changed, admit=True, **options)
        self.assertEqual(rejected.returncode, 2, rejected.stderr)
        self.assertIn("candidate snapshot differs", rejected.stderr)
