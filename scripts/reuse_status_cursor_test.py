"""Verify the protected scheduler selects the latest authenticated PR cursor."""

from copy import deepcopy
import hashlib
import unittest

import reuse_status_reconcile as reconcile
from reuse_status_artifact_fixture import encoded
from reuse_status_inventory_test import REPO, REPO_ID, ROOT, RunAPI, run, stamp


SOURCE = "a" * 40
START, END = stamp(0), stamp(7)
ARTIFACT_IDS = {10: 907, 20: 801, 30: 811}


def schedule(identifier, number, second, attempt=1, *, status="completed", conclusion="success"):
    return {
        **run(identifier, second, attempt), "run_number": number, "event": "schedule",
        "head_sha": SOURCE, "head_repository": {"id": REPO_ID, "full_name": REPO},
        "status": status, "conclusion": conclusion,
    }


class CursorAPI(RunAPI):
    def __init__(self, rows):
        super().__init__(rows)
        self.attempts = {}
        self.artifacts = {}
        self.archives = {}
        for row in rows:
            self.add_attempt(row)

    def add_attempt(self, row):
        self.attempts[row["id"], row["run_attempt"]] = deepcopy(row)

    def attach(self, run_id, attempt, identifier, cursor):
        run = self.attempts[run_id, attempt]
        document = reconcile.cursor_record({"repository": REPO, "repository_id": REPO_ID,
                                            "policy_source": SOURCE, "next_pr": cursor}, run_id, attempt)
        archive = encoded(document, reconcile.CURSOR_FILE)
        self.archives[identifier] = archive
        self.artifacts[identifier] = {
            "id": identifier, "name": reconcile.cursor_artifact_name(run_id, attempt),
            "size_in_bytes": len(archive), "digest": "sha256:" + hashlib.sha256(archive).hexdigest(), "expired": False,
            "created_at": run["updated_at"], "workflow_run": {"id": run_id, "head_sha": SOURCE,
                                                             "repository_id": REPO_ID, "head_repository_id": REPO_ID},
        }

    def request(self, path, data=None):
        if data is not None:
            raise AssertionError("Cursor selector attempted a mutation")
        prefix = ROOT + "/actions/"
        if path.startswith(prefix + "artifacts/"):
            return deepcopy(self.artifacts[int(path.rsplit("/", 1)[1])])
        if path.startswith(prefix + "runs/"):
            run_id, route = path[len(prefix + "runs/"):].split("/", 1)
            if route.startswith("attempts/"):
                return deepcopy(self.attempts[int(run_id), int(route.split("/", 1)[1])])
            if route == "artifacts?per_page=100&page=1":
                items = [item for item in self.artifacts.values() if item["workflow_run"]["id"] == int(run_id)]
                return {"total_count": len(items), "artifacts": deepcopy(items)}
        return super().request(path, data)

    def artifact_archive(self, repository, artifact_id, *, size_limit=65536):
        if repository != REPO:
            raise AssertionError("Cursor selector read outside its repository")
        archive = self.archives[artifact_id]
        if len(archive) > size_limit:
            raise AssertionError("Fixture archive exceeds its configured download bound")
        return archive


def choose(api, current=(30, 1), **options):
    return reconcile.choose_pr_cursor(api, REPO, REPO_ID, current, START, END,
                                     lambda source: source == SOURCE, **options)


class CanonicalCursorTest(unittest.TestCase):
    def setUp(self):
        self.rows = [
            schedule(10, 100, 1), schedule(20, 102, 3),
            schedule(30, 103, 5, status="in_progress", conclusion=None),
            {**run(99, 6), "run_number": 104},
        ]
        self.api = CursorAPI(self.rows)
        self.api.attach(10, 1, ARTIFACT_IDS[10], 15)
        self.api.attach(20, 1, ARTIFACT_IDS[20], 22)
        self.api.attach(30, 1, ARTIFACT_IDS[30], 388)

    def test_chooses_highest_successful_workflow_run_and_excludes_its_own_attempt(self):
        self.assertEqual(choose(self.api), {"next_pr": 22, "locator": [20, 1, 801], "run_number": 102})

    def test_skips_a_failed_rerun_but_uses_its_earlier_successful_attempt(self):
        failed = schedule(20, 102, 3, attempt=2, conclusion="failure")
        self.rows[1] = failed
        self.api.add_attempt(failed)
        self.api.attach(20, 2, 816, 455)
        self.assertEqual(choose(self.api), {"next_pr": 22, "locator": [20, 1, 801], "run_number": 102})


if __name__ == "__main__":
    unittest.main()
