"""Check protected desired-state observation through its read-only entry point."""

from contextlib import redirect_stdout
from copy import deepcopy
import hashlib
import io
import json
import os
import unittest
from unittest.mock import patch

import reuse_status_artifacts as artifacts
import reuse_status_reconcile as reconcile
from reuse_event_test import BASE, CERTIFIED, HEAD, PREFIX, REPOSITORY, FakeAPI, pull_document
from reuse_status_artifact_fixture import encoded


REPO_ID = 10
CURSOR = (904, 1, 807)


def open_pull(number=12, head=HEAD, *, base=BASE, branch="main", same_repo=False):
    pull = pull_document()
    pull.update(number=number, draft=False)
    pull["base"].update(sha=base, ref=branch)
    pull["head"].update(sha=head, ref=f"test-{number}")
    if same_repo:
        pull["head"]["repo"]["id"] = REPO_ID
    return pull


class ReconciliationAPI(FakeAPI):
    def __init__(self, pulls=None):
        super().__init__()
        self.set_pulls([open_pull()] if pulls is None else pulls)
        self.cursor_archives = {}

    def set_pulls(self, pulls):
        self.page_responses[PREFIX + "/pulls"] = pulls
        for pull in pulls:
            self.responses[f"{PREFIX}/pulls/{pull['number']}"] = deepcopy(pull)

    def request(self, path, data=None):
        if data is not None:
            raise AssertionError("Desired-state observation attempted a mutation")
        if path.startswith(PREFIX + "/pulls?per_page="):
            size, number = map(int, path.split("per_page=", 1)[1].split("&page="))
            rows = self.page_responses[PREFIX + "/pulls"]
            return deepcopy(rows[(number - 1) * size:number * size])
        return super().request(path)

    def attach_cursor(self, document, *, trigger="schedule", conclusion="success"):
        run, attempt, identifier = CURSOR
        timestamp = "2026-01-02T03:05:00Z"
        self.responses[PREFIX + "/actions/workflows/reuse-check.yml"] = {
            "id": 93, "name": artifacts.WORKFLOW_NAME, "path": artifacts.WORKFLOW,
        }
        self.responses[f"{PREFIX}/actions/runs/{run}/attempts/{attempt}"] = {
            "id": run, "run_attempt": attempt, "repository": {"id": REPO_ID}, "head_repository": {"id": REPO_ID},
            "workflow_id": 93, "name": artifacts.WORKFLOW_NAME, "path": artifacts.WORKFLOW,
            "head_sha": BASE, "status": "completed", "conclusion": conclusion, "event": trigger,
            "run_started_at": timestamp, "updated_at": timestamp,
        }
        content = encoded(document, reconcile.CURSOR_FILE)
        self.cursor_archives[identifier] = content
        self.responses[f"{PREFIX}/actions/artifacts/{identifier}"] = {
            "id": identifier, "name": reconcile.cursor_artifact_name(run, attempt), "expired": False,
            "size_in_bytes": len(content), "created_at": timestamp, "digest": "sha256:" + hashlib.sha256(content).hexdigest(),
            "workflow_run": {"id": run, "head_sha": BASE, "repository_id": REPO_ID, "head_repository_id": REPO_ID},
        }

    def artifact_archive(self, repository, artifact_id):
        if repository != REPOSITORY:
            raise AssertionError("Pull request cursor belongs to a different repository")
        return self.cursor_archives[artifact_id]


def observe(api, **options):
    return reconcile.observe(api, REPOSITORY, REPO_ID, BASE, **options)


def stale_reasons(result):
    return [{key: row[key] for key in ("head", "reason")} for row in result["stale_successes"]]


class ReconciliationTest(unittest.TestCase):
    def test_cli_observes_exact_current_pair_ci_and_review_without_authorizing_success(self):
        api = ReconciliationAPI()
        env = {"GITHUB_REPOSITORY": REPOSITORY, "GITHUB_REPOSITORY_ID": str(REPO_ID),
               "REUSE_SOURCE_SHA": BASE, "GH_TOKEN": "fixture"}
        with (patch.dict(os.environ, env, clear=True), patch.object(reconcile, "ReadOnlyGitHub", return_value=api),
              redirect_stdout(io.StringIO()) as stdout):
            self.assertEqual(reconcile.main(["--limit", "1"]), 0)
        result = json.loads(stdout.getvalue())
        selection, = result["selected"]
        self.assertEqual(selection["outcome"], "request-proof")
        self.assertEqual(selection["snapshot"], self.expected_snapshot())
        self.assertEqual(selection["ci"], [41, 2])
        self.assertRegex(selection["reviews"], r"^[A-Za-z0-9_-]{43}$")
        self.assertLessEqual(len(selection["evidence_marker"]), 140)
        self.assertEqual(result["next_pr"], 12)
        self.assertEqual(stale_reasons(result), [{"head": HEAD, "reason": "request-proof"}])
        self.assertEqual(result["stale_successes"][0]["description"], CERTIFIED["description"])
        self.assertNotIn("status", selection)

    def test_round_robin_survives_removed_cursor_and_revisits_each_open_pull(self):
        roster = list(range(10, 22))
        pulls = [open_pull(number, f"{number:040x}") for number in reversed(roster)]
        api = ReconciliationAPI(pulls)
        first = observe(api, cursor=15, limit=4)
        self.assertEqual([row["number"] for row in first["selected"]], [16, 17, 18, 19])
        api.set_pulls([pull for pull in pulls if pull["number"] != first["next_pr"]])
        second = observe(api, cursor=first["next_pr"], limit=4)
        self.assertEqual([row["number"] for row in second["selected"]], [20, 21, 10, 11])
        self.assertEqual(second["next_pr"], 11)

    def test_revision_fingerprint_preserves_matching_certificate_pair(self):
        pull = open_pull()
        snapshot = self.expected_snapshot()
        marker = reconcile.evidence_marker(snapshot, [41, 2], "fixture review evidence")
        certificate = reconcile.CERTIFICATE.fullmatch(marker)
        self.assertIsNotNone(certificate)
        self.assertEqual(certificate.group(1), reconcile.fingerprint(snapshot))
        self.assertNotEqual(certificate.group(1), certificate.group(2))
        statuses = {pull["number"]: (HEAD, "SUCCESS", marker)}
        stale = reconcile.stale_successes(REPOSITORY, REPO_ID, {pull["number"]: pull}, statuses, {}, BASE)
        self.assertEqual(stale, {})
        moved = open_pull(base="c" * 40)
        stale = reconcile.stale_successes(REPOSITORY, REPO_ID, {moved["number"]: moved}, statuses, {}, BASE)
        self.assertEqual(stale, {HEAD: "stale-pair"})

    @staticmethod
    def expected_snapshot():
        return {"version": 2, "repository": REPOSITORY, "repository_id": REPO_ID, "head_repository_id": 20,
                "pull_number": 12, "base": BASE, "head": HEAD, "base_ref": "main", "policy_source": BASE}


if __name__ == "__main__":
    unittest.main()
