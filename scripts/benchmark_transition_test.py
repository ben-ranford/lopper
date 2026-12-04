import hashlib
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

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
                with self.assertRaisesRegex(transition.TransitionError, diagnostic):
                    transition.verify_transition(self.repo, base, self.head())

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
                with self.assertRaisesRegex(transition.TransitionError, "candidate snapshot differs"):
                    transition.verify_transition(self.repo, base, self.head())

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

    def report_inputs(self, base, head, **changes):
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
        return subprocess.run(
            [sys.executable, str(SCRIPT), "report-inputs", "--repo", str(self.repo), base, head, *arguments],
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
