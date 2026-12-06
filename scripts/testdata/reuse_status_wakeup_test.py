"""Use realistic provider run and artifact fixtures for the read-only CI wakeup handoff."""
from contextlib import redirect_stderr, redirect_stdout
import hashlib
import io
import json
import os
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

from reuse_event_test import BASE, PREFIX, REPOSITORY, FakeAPI, ci_document
from reuse_status_artifact_fixture import encoded
import reuse_event as controller
import reuse_status_owner as ownership
import reuse_status_wakeup as wakeup


REPO_ID = 10
TIMESTAMP = "2026-01-02T03:05:00Z"


class WakeupAPI(FakeAPI):
    def __init__(self):
        super().__init__()
        self.responses[PREFIX + "/actions/workflows/reuse-ci-wakeup-evidence.yml"] = {
            "id": 75, "path": wakeup.WORKFLOW_PATH, "name": wakeup.WORKFLOW_NAME,
        }
        self.archives = {}
        self.errors = {}
        self.ci = ci_document()
        self.responses[PREFIX + f"/actions/runs/{self.ci['id']}/attempts/{self.ci['run_attempt']}"] = self.ci

    def request(self, path, data=None):
        if data is not None:
            raise AssertionError("CI wakeup fixture received an attempted mutation")
        if path in self.errors:
            error = HTTPError("https://api.github.com" + path, self.errors[path], "fixture error", {}, None)
            raise controller.EventError("GitHub API request failed") from error
        return super().request(path)

    def producer(self, number, attempt, *, state="completed", conclusion="success", **overrides):
        run = {
            "id": number, "run_attempt": attempt, "repository": {"id": REPO_ID}, "head_repository": {"id": REPO_ID},
            "workflow_id": 75, "head_branch": "main", "head_sha": BASE, "event": "workflow_run",
            "path": wakeup.WORKFLOW_PATH, "name": wakeup.WORKFLOW_NAME, "status": state, "conclusion": conclusion,
            "run_started_at": TIMESTAMP, "updated_at": TIMESTAMP, **overrides,
        }
        self.responses[PREFIX + f"/actions/runs/{number}/attempts/{attempt}"] = run
        self.responses.setdefault(PREFIX + f"/actions/runs/{number}/artifacts?per_page=100&page=1", {
            "total_count": 0, "artifacts": [],
        })
        return run

    def retain(self, producer, artifact, document):
        number, attempt = producer
        raw = encoded(document, wakeup.FILE_NAME)
        name = wakeup.artifact_name(*producer)
        self.archives[artifact] = raw
        self.responses[PREFIX + f"/actions/artifacts/{artifact}"] = {
            "id": artifact, "name": name, "expired": False, "size_in_bytes": len(raw),
            "created_at": TIMESTAMP, "digest": "sha256:" + hashlib.sha256(raw).hexdigest(),
            "workflow_run": {"head_sha": BASE, "id": number, "repository_id": REPO_ID, "head_repository_id": REPO_ID},
        }
        inventory = self.responses[PREFIX + f"/actions/runs/{number}/artifacts?per_page=100&page=1"]
        inventory["total_count"] += 1
        inventory["artifacts"].append({"id": artifact, "name": name, "expired": False})

    def artifact_archive(self, repository, artifact):
        if repository != REPOSITORY:
            raise AssertionError("CI wakeup evidence targets an unrelated repository")
        return self.archives[artifact]


class WakeupEvidenceTests(unittest.TestCase):
    def event(self, api, action="in_progress"):
        return {"repository": {"id": REPO_ID}, "action": action,
                "workflow_run": {"id": api.ci["id"], "run_attempt": api.ci["run_attempt"]}}

    def document(self, api, producer, action="in_progress"):
        api.producer(*producer, state="in_progress", conclusion=None)
        return wakeup.collect(api, REPOSITORY, REPO_ID, producer, BASE, self.event(api, action))

    def read(self, api, attempts):
        return wakeup.read_evidence(api, REPOSITORY, REPO_ID, attempts, lambda revision: revision == BASE)

    def test_unresolved_and_resolved_wakeups_collect_without_direct_status_writes(self):
        api = WakeupAPI()
        self.assertEqual(self.document(api, (900, 1))["outcome"], "resolved")
        api.ci["pull_requests"] = None
        actual = self.document(api, (901, 1), "completed")
        self.assertEqual((actual["ci_id"], actual["ci_attempt"]), (api.ci["id"], api.ci["run_attempt"]))
        self.assertEqual((actual["source"], actual["action"], actual["outcome"]), (BASE, "completed", "unresolved"))
        self.assertEqual(api.posts, [])
        self.assertFalse(any("/status" in route for route in api.reads))

    def test_lookalike_ci_attempt_cannot_produce_unresolved_evidence(self):
        for field, value in (("workflow_id", 999), ("run_attempt", 99), ("event", "push")):
            with self.subTest(field=field):
                api = WakeupAPI()
                api.ci[field] = value
                api.producer(900, 1, state="in_progress", conclusion=None)
                payload = {"repository": {"id": REPO_ID}, "action": "in_progress",
                           "workflow_run": ci_document()}
                with self.assertRaises(controller.EventError):
                    wakeup.collect(api, REPOSITORY, REPO_ID, (900, 1), BASE, payload)
                self.assertEqual(api.posts, [])

    def test_duplicate_deliveries_retain_the_same_ci_epoch_and_producer_custody(self):
        api = WakeupAPI()
        api.ci["pull_requests"] = None
        for producer, artifact, action in (((900, 1), 81, "requested"), ((901, 1), 82, "completed")):
            document = self.document(api, producer, action)
            api.producer(*producer)
            api.retain(producer, artifact, document)
        api.producer(900, 2, conclusion="cancelled")
        api.producer(902, 1)
        report = self.read(api, [(901, 1), (900, 2), (900, 1), (902, 1), (900, 1)])
        self.assertEqual(report["unavailable"], [[900, 2], [902, 1]])
        selected, = report["unresolved"]
        self.assertEqual((selected["ci_id"], selected["ci_attempt"]), (api.ci["id"], api.ci["run_attempt"]))
        self.assertEqual(selected["evidence"], [
            {"artifact": [900, 1, 81], "source": BASE, "action": "requested"},
            {"artifact": [901, 1, 82], "source": BASE, "action": "completed"},
        ])
        self.assertEqual(api.posts, [])

    def test_resolved_duplicate_does_not_erase_earlier_unresolved_observation(self):
        api = WakeupAPI()
        resolved = self.document(api, (901, 1), "completed")
        api.ci["pull_requests"] = None
        unresolved = self.document(api, (900, 1), "requested")
        for producer, artifact, document in (((900, 1), 81, unresolved), ((901, 1), 82, resolved)):
            api.producer(*producer)
            api.retain(producer, artifact, document)
        report = self.read(api, [(900, 1), (901, 1)])
        selected, = report["unresolved"]
        self.assertEqual(selected["evidence"], [{"artifact": [900, 1, 81], "source": BASE, "action": "requested"}])

    def test_artifact_identity_and_digest_are_required(self):
        api = WakeupAPI()
        document = self.document(api, (900, 1))
        api.producer(900, 1)
        api.retain((900, 1), 81, {**document, "attempt": 2})
        with self.assertRaisesRegex(controller.EventError, "immutable producer attempt"):
            self.read(api, [(900, 1)])
        api.archives[81] += b"unexpected bytes"
        with self.assertRaisesRegex(controller.EventError, "artifact digest"):
            self.read(api, [(900, 1)])

    def test_collect_cli_retains_original_artifact_on_repeated_execution(self):
        api = WakeupAPI()
        api.ci["pull_requests"] = None
        api.producer(900, 1, state="in_progress", conclusion=None)
        with TemporaryDirectory() as directory:
            root = Path(directory)
            event = root / "event.json"
            event.write_text(json.dumps(self.event(api)), encoding="utf-8")
            env = {
                "GITHUB_REPOSITORY": REPOSITORY, "GITHUB_REPOSITORY_ID": str(REPO_ID),
                "GH_TOKEN": "fixture", "GITHUB_EVENT_NAME": "workflow_run",
                "REUSE_SOURCE_SHA": BASE, "GITHUB_RUN_ID": "900", "GITHUB_RUN_ATTEMPT": "1",
                "GITHUB_EVENT_PATH": str(event), "RUNNER_TEMP": directory,
            }
            errors = io.StringIO()
            with (patch.dict(os.environ, env, clear=True), patch.object(wakeup, "ReadOnlyGitHub", return_value=api),
                  patch.object(wakeup, "collector_source", return_value=BASE), redirect_stderr(errors)):
                self.assertEqual(wakeup.main(["collect"]), 0)
                retained = root / wakeup.FILE_NAME
                contents = retained.read_bytes()
                document = json.loads(contents)
                self.assertEqual((document["run_id"], document["attempt"], document["outcome"]),
                                 (900, 1, "unresolved"))
                api.ci["pull_requests"] = ci_document()["pull_requests"]
                self.assertEqual(wakeup.main(["collect"]), 1)
                self.assertIn("File exists", errors.getvalue())
                self.assertEqual(retained.read_bytes(), contents)
            self.assertEqual(api.posts, [])

    def test_cli_keeps_valid_evidence_when_an_authenticated_exact_attempt_is_missing(self):
        api = WakeupAPI()
        api.ci["pull_requests"] = None
        document = self.document(api, (900, 1))
        api.producer(900, 1)
        api.retain((900, 1), 81, document)
        api.errors[PREFIX + "/actions/runs/900/attempts/2"] = 404
        output = io.StringIO()
        env = {"GITHUB_REPOSITORY": REPOSITORY, "GITHUB_REPOSITORY_ID": str(REPO_ID), "GH_TOKEN": "fixture"}
        with (patch.dict(os.environ, env, clear=True), patch.object(wakeup, "ReadOnlyGitHub", return_value=api),
              patch.object(wakeup.artifacts, "source_checker", return_value=lambda source: source == BASE),
              redirect_stdout(output)):
            actual = wakeup.main(["read", "--attempt", "900:1", "--attempt", "900:2"])
        self.assertEqual(actual, 2)
        report = json.loads(output.getvalue())
        self.assertEqual(report["unavailable"], [[900, 2]])
        self.assertEqual(report["unresolved"][0]["evidence"], [
            {"artifact": [900, 1, 81], "source": BASE, "action": "in_progress"},
        ])
        self.assertEqual(api.posts, [])

    def test_cli_fails_hard_for_an_authenticated_exact_attempt_access_error(self):
        env = {"GITHUB_REPOSITORY": REPOSITORY, "GITHUB_REPOSITORY_ID": str(REPO_ID), "GH_TOKEN": "fixture"}
        for status in (403, 503):
            with self.subTest(status=status):
                api = WakeupAPI()
                api.errors[PREFIX + "/actions/runs/900/attempts/1"] = status
                output, errors = io.StringIO(), io.StringIO()
                with (patch.dict(os.environ, env, clear=True), patch.object(wakeup, "ReadOnlyGitHub", return_value=api),
                      patch.object(wakeup.artifacts, "source_checker", return_value=lambda source: source == BASE),
                      redirect_stdout(output), redirect_stderr(errors)):
                    result = wakeup.main(["read", "--attempt", "900:1"])
                self.assertEqual(result, 1)
                self.assertEqual(output.getvalue(), "")
                self.assertIn("GitHub API request failed", errors.getvalue())

    def test_other_endpoint_404s_are_errors_not_missing_producer_attempts(self):
        for path in ("/actions/workflows/reuse-ci-wakeup-evidence.yml", "/actions/artifacts/81"):
            with self.subTest(path=path):
                api = WakeupAPI()
                document = self.document(api, (900, 1))
                api.producer(900, 1)
                api.retain((900, 1), 81, document)
                api.errors[PREFIX + path] = 404
                with self.assertRaisesRegex(controller.EventError, "GitHub API request failed"):
                    self.read(api, [(900, 1)])

    def test_unrecognized_workflow_cannot_authorize_missing_attempt(self):
        api = WakeupAPI()
        api.responses[PREFIX + "/actions/workflows/reuse-ci-wakeup-evidence.yml"]["name"] = "Lookalike"
        api.errors[PREFIX + "/actions/runs/900/attempts/1"] = 404
        with self.assertRaisesRegex(controller.EventError, "workflow identity changed"):
            self.read(api, [(900, 1)])

    def test_collector_has_read_only_immutable_source_and_no_legacy_concurrency(self):
        root = Path(__file__).resolve().parents[2]
        workflow = ownership.parse_workflow((root / wakeup.WORKFLOW_PATH).read_text(encoding="utf-8"))
        job = workflow["jobs"]["collect"]
        events = workflow.get("on", workflow.get("true"))
        self.assertEqual(events, {"workflow_run": {
            "workflows": ["ci"], "types": ["requested", "in_progress", "completed"],
        }})
        self.assertEqual(workflow["name"], wakeup.WORKFLOW_NAME)
        self.assertEqual(workflow["permissions"], {})
        self.assertNotIn("concurrency", workflow)
        self.assertNotIn("concurrency", job)
        self.assertEqual(" ".join(job["if"].split()),
                         "${{ github.repository == 'ben-ranford/lopper' && github.ref == 'refs/heads/main' && "
                         "github.ref_protected && github.sha == github.workflow_sha && "
                         "github.event.workflow_run.event == 'pull_request' }}")
        self.assertEqual(job["permissions"], {
            "actions": "read", "contents": "read", "pull-requests": "read",
        })
        source, collect, upload = job["steps"]
        self.assertEqual(source["with"], {
            "repository": "ben-ranford/lopper", "fetch-depth": 0, "persist-credentials": False,
        })
        self.assertEqual(collect["run"].splitlines(), [
            'test "$(git rev-parse HEAD)" = "$REUSE_SOURCE_SHA"',
            "python3 -E -S -B scripts/reuse_status_wakeup.py collect",
        ])
        self.assertEqual(collect["env"]["REUSE_SOURCE_SHA"], "${{ github.workflow_sha }}")
        self.assertEqual(upload["with"]["name"],
                         "reuse-ci-wakeup-evidence-${{ github.run_id }}-${{ github.run_attempt }}")
        self.assertEqual(upload["with"]["if-no-files-found"], "error")
        self.assertEqual(upload["with"]["retention-days"], 2)

    def test_wrong_source_and_excessive_selection_fail_closed(self):
        api = WakeupAPI()
        api.producer(900, 1, head_sha="b" * 40)
        with self.assertRaisesRegex(controller.EventError, "protected ancestry"):
            self.read(api, [(900, 1)])
        with self.assertRaisesRegex(controller.EventError, "attempt bound"):
            self.read(api, [(number, 1) for number in range(wakeup.MAX_ATTEMPTS + 1)])


if __name__ == "__main__":
    unittest.main()
