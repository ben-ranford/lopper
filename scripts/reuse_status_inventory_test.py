"""Exercise the protected workflow index without granting status write authority."""

from collections import Counter
from copy import deepcopy
from urllib.parse import parse_qs, urlsplit
import unittest

import reuse_event as controller
import reuse_status_artifacts as intents
import reuse_status_inventory as inventory


REPO = "ben-ranford/lopper"
REPO_ID = 12
WORKFLOW_ID = 23
ROOT = f"/repos/{REPO}"
WORKFLOW = f"{ROOT}/actions/workflows/reuse-check.yml"
RUNS = f"{WORKFLOW}/runs"
ORIGIN = "https://api.github.com"
HEAD = "b" * 40


def stamp(second):
    return f"2026-01-02T03:04:{second:02d}Z"


def run(run_id, second, attempt=1):
    return {
        "id": run_id, "run_number": 100_000 + run_id, "run_attempt": attempt,
        "name": intents.WORKFLOW_NAME, "path": intents.WORKFLOW, "workflow_id": WORKFLOW_ID,
        "url": f"{ORIGIN}{ROOT}/actions/runs/{run_id}", "head_sha": HEAD,
        "repository": {"id": REPO_ID, "full_name": REPO},
        "head_repository": {"id": 19, "full_name": "contributor/lopper"},
        "event": "pull_request_target", "status": "completed", "conclusion": "success",
        "created_at": stamp(second), "run_started_at": stamp(second), "updated_at": stamp(55),
    }


class RunAPI:
    """Model the inclusive API, its filtered page cap, and optional concurrent changes."""

    def __init__(self, rows=(), modify=None, report_capped_total=True):
        self.rows = rows
        self.modify = modify
        self.report_capped_total = report_capped_total
        self.calls = Counter()

    def request(self, path, data=None):
        if data is not None:
            raise AssertionError("The workflow inventory may only read")
        if path == ROOT:
            return {"id": REPO_ID, "full_name": REPO}
        if path == WORKFLOW:
            self.calls[path] += 1
            return {"id": WORKFLOW_ID, "path": intents.WORKFLOW, "name": intents.WORKFLOW_NAME,
                    "url": f"{ORIGIN}{ROOT}/actions/workflows/{WORKFLOW_ID}"}
        url = urlsplit(controller.github_api_url(path))
        if url.path != RUNS:
            raise AssertionError(f"Unexpected inventory endpoint {url.path}")
        query = parse_qs(url.query)
        start, end = query["created"][0].split("..")
        page = int(query["page"][0])
        size = int(query["per_page"][0])
        key = (start, end, page)
        self.calls[key] += 1
        events = query.get("event")
        selected = sorted((row for row in self.rows if start <= row["created_at"] <= end
                           and (events is None or row["event"] in events)),
                          key=lambda row: (row["created_at"], row["id"]), reverse=True)
        capped = selected[:inventory.FILTER_CAP]
        total = len(capped) if self.report_capped_total else len(selected)
        offset = (page - 1) * size
        response = {"total_count": total, "workflow_runs": deepcopy(capped[offset:offset + size])}
        if self.modify:
            self.modify(response, key, self.calls[key])
        return response


def partition_fixture():
    rows = []
    for second, count in enumerate((300, 299, 301, 304)):
        rows.extend(run(index, second, 3 if index == 1 else 1)
                    for index in range(len(rows) + 1, len(rows) + count + 1))
    return rows


def scan(api, start=0, through=3, **options):
    return inventory.discover(api, REPO, REPO_ID, stamp(start), stamp(through), **options)


class RunInventoryTest(unittest.TestCase):
    def test_split_capped_window_and_resume_at_the_first_unread_second(self):
        rows = partition_fixture()
        api = RunAPI(rows)
        first = scan(api, request_limit=14)
        self.assertFalse(first["complete"])
        self.assertEqual(first["run_requests"], 14)
        self.assertEqual(first["resume"]["next_from"], stamp(2))
        self.assertEqual((first["scanned_from"], first["scanned_through"]), (stamp(0), stamp(1)))
        self.assertEqual(len(first["runs"]), 599)
        self.assertEqual(first["runs"][0]["latest_attempt"], 3)
        self.assertEqual(first["runs"][0]["latest_attempt_started_at"], stamp(0))
        self.assertEqual(first["runs"][0]["head_repository"], "contributor/lopper")
        second = scan(api, request_limit=14, cursor=first["resume"])
        self.assertTrue(second["complete"])
        self.assertIsNone(second["resume"])
        self.assertEqual((second["scanned_from"], second["scanned_through"]), (stamp(2), stamp(3)))
        observed = first["runs"] + second["runs"]
        self.assertEqual([row["run_id"] for row in observed], list(range(1, len(rows) + 1)))
        self.assertEqual({row["created_at"] for row in observed}, {stamp(i) for i in range(4)})
        self.assertEqual(api.calls[(stamp(0), stamp(3), 1)], 1)
        self.assertEqual(api.calls[(stamp(0), stamp(1), 6)], 2)
        self.assertEqual(api.calls[(stamp(2), stamp(3), 7)], 2)

    def test_full_page_and_empty_windows_are_confirmed(self):
        for count in (0, 100):
            with self.subTest(count=count):
                api = RunAPI([run(i, 0) for i in range(1, count + 1)])
                result = scan(api, through=0, request_limit=2)
                self.assertEqual(len(result["runs"]), count)
                self.assertTrue(result["complete"])
                self.assertEqual(api.calls[(stamp(0), stamp(0), 1)], 2)


if __name__ == "__main__":
    unittest.main()
