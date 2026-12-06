"""Simulate protected startup, interrupted status writes, and retained recovery."""

from contextlib import redirect_stderr, redirect_stdout
from copy import deepcopy
import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import reuse_event as controller
import reuse_status_drain as drain
from reuse_event_test import pull_document
from reuse_status_cursor_test import CursorAPI, SOURCE, schedule
from reuse_status_artifact_fixture import encoded
from reuse_status_inventory_test import REPO, REPO_ID, ROOT, stamp


ACTIVATION = 10
FIRST_ACTIVE = 20
END = stamp(19)
FIRST = "b" * 40
SECOND = "c" * 40


class WriterAPI(CursorAPI):
    def __init__(self):
        super().__init__([])
        self.pulls = []
        self.appended = []
        self.history = {}
        self.status_id = 900
        self.skipped = set()
        self.live_step = None
        self.writer_source = SOURCE

    def scheduler(self, run_id, second, *, attempt=1, status="in_progress", conclusion=None):
        row = {**schedule(run_id, run_id + 200, second, attempt, status=status, conclusion=conclusion),
               "head_branch": "main"}
        self.rows[:] = [item for item in self.rows if item["id"] != run_id]
        self.rows.append(row)
        self.add_attempt(row)

    def set_shared_head(self, head, numbers):
        for number in numbers:
            pull = pull_document()
            pull.update(number=number, draft=False)
            pull["head"].update(sha=head, ref=f"fixture-{number}")
            pull["base"].update(sha=SOURCE, repo={"id": REPO_ID, "full_name": REPO})
            self.pulls.append(pull)
        self.add_status(head, "success", "Old certification")

    def add_status(self, head, state, description, target_url=None):
        self.status_id += 1
        row = {"id": self.status_id, "context": controller.CONTEXT, "state": state,
               "description": description, "target_url": target_url}
        self.history.setdefault(head, []).insert(0, row)
        return row

    def request(self, path, data=None):
        if data is not None and path.startswith(ROOT + "/statuses/"):
            head = path.rsplit("/", 1)[1]
            self.appended.append((head, deepcopy(data)))
            return self.add_status(head, data["state"], data["description"], data["target_url"])
        if path == ROOT:
            return {"id": REPO_ID, "full_name": REPO, "default_branch": "main", "owner": {"login": "ben-ranford"}}
        if path == ROOT + "/git/ref/heads/main":
            return {"object": {"sha": SOURCE}}
        if path == ROOT + "/pulls?per_page=100&page=1":
            return deepcopy(self.pulls)
        if path.endswith("/jobs?per_page=100&page=1"):
            coordinates = path.removeprefix(ROOT + "/actions/runs/").split("/")
            run_id, attempt = int(coordinates[0]), int(coordinates[2])
            if self.attempts[run_id, attempt]["status"] == "in_progress":
                steps = [{"name": self.live_step, "status": "in_progress"}]
                if self.live_step in (drain.ownership.COPY_STEP, drain.APPLY_STEP):
                    names = (drain.STAGE_STEP, drain.ownership.MANIFEST_STEP, drain.ownership.CURSOR_STEP)
                    if self.live_step == drain.APPLY_STEP:
                        names += (drain.ownership.BACKUP_STEP,)
                    steps = [{"name": name, "status": "completed", "conclusion": "success"} for name in names] + steps
                return {"total_count": 1, "jobs": [{
                    "name": drain.WRITER_JOB, "status": "in_progress", "head_sha": self.writer_source,
                    "run_id": run_id, "run_attempt": attempt,
                    "steps": steps,
                }]}
            skipped = (run_id, attempt) in self.skipped
            stage = drain.ownership.SEED_STEP if run_id == ACTIVATION else drain.STAGE_STEP
            names = (stage, drain.ownership.MANIFEST_STEP, drain.ownership.CURSOR_STEP,
                     drain.ownership.COPY_STEP, drain.ownership.BACKUP_STEP)
            if not skipped:
                names += (drain.ownership.RECEIPT_STEP,)
            steps = [{"name": name, "status": "completed", "conclusion": "success"} for name in names]
            timestamp = stamp(9) if (not skipped or run_id == ACTIVATION) else None
            steps.append({"name": drain.APPLY_STEP, "status": "completed",
                          "conclusion": "skipped" if skipped else "success",
                          "started_at": timestamp, "completed_at": timestamp})
            return {"total_count": 1, "jobs": [{"name": drain.WRITER_JOB, "status": "completed",
                     "run_id": run_id, "run_attempt": attempt, "head_sha": SOURCE, "steps": steps}]}
        return super().request(path, data)

    def pages(self, path):
        if path.endswith("/statuses"):
            return deepcopy(self.history[path.split("/")[-2]])
        raise AssertionError(f"Unexpected additional writer read {path}")

    def graphql(self, query, _variables):
        if query != controller.STATUS_QUERY:
            raise AssertionError("Writer requested unexpected GraphQL")
        nodes = []
        for pull in self.pulls:
            head = pull["head"]["sha"]
            row = self.history[head][0]
            leaf = {"oid": head, "status": {"context": {**row, "state": row["state"].upper()}}}
            nodes.append({"number": pull["number"], "commits": {"nodes": [{"commit": leaf}]}})
        return {"data": {"repository": {"pullRequests": {
            "nodes": nodes, "pageInfo": {"hasNextPage": False, "endCursor": None},
        }}}}

    def publish(self, document, artifact_id):
        kind = document["kind"]
        producer = document["manifest"] if kind == drain.BACKUP else document
        item = (producer["run_id"], producer["attempt"])
        run = self.attempts[item]
        archive = encoded(document, drain.filename(kind))
        self.archives[artifact_id] = archive
        self.artifacts[artifact_id] = {
            "id": artifact_id, "name": drain.artifact_name(kind, *item), "expired": False,
            "size_in_bytes": len(archive), "digest": "sha256:" + hashlib.sha256(archive).hexdigest(),
            "created_at": run["updated_at"], "workflow_run": {
                "id": item[0], "head_sha": SOURCE, "repository_id": REPO_ID, "head_repository_id": REPO_ID,
            },
        }


def eligible_source(source):
    return source == SOURCE


def read(root, name):
    return json.loads((root / name).read_text())


class RetainedWriterTest(unittest.TestCase):
    def setUp(self):
        self.api = WriterAPI()
        self.api.scheduler(ACTIVATION, 1, status="completed", conclusion="success")
        self.api.skipped.add((ACTIVATION, 1))
        seed = drain.make_document(drain.MANIFEST, REPO, REPO_ID, ACTIVATION, 1, SOURCE, cursor=0, consumed=[],
                                   plans=[], activation_run_id=ACTIVATION, selection_cursor=0, checkpoint=[])
        seed["version"] = 4
        self.api.publish(seed, 799)
        self.api.scheduler(FIRST_ACTIVE, 3)
        self.api.set_shared_head(FIRST, [12, 13])
        workflow = Path(__file__).resolve().parents[1] / drain.artifacts.WORKFLOW
        self.seed_workflow = drain.ownership.parse_workflow(workflow.read_text(encoding="utf-8"))

    def invoke(self, root, run_id, *arguments, attempt=1, origin=ACTIVATION, through=END):
        self.api.live_step = {"plan-desired": drain.STAGE_STEP, "apply-desired": drain.APPLY_STEP,
                              "copy-desired": drain.ownership.COPY_STEP}[arguments[0]]
        env = {"RUNNER_TEMP": str(root), "GITHUB_EVENT_NAME": "schedule",
               "GITHUB_RUN_ID": str(run_id), "GITHUB_RUN_ATTEMPT": str(attempt),
               "REUSE_WRITER_ACTIVATION_RUN_ID": str(origin)}
        retained = drain.custody.retained

        def closed_interval(*args, **kwargs):
            return retained(*args, through=through, **kwargs)

        with (patch.dict(os.environ, env, clear=True),
              patch.object(drain, "protected_environment",
                           return_value=(self.api, REPO, REPO_ID, SOURCE, eligible_source)),
              patch.object(drain.ownership, "require_ownership"),
              patch.object(drain.ownership, "protected_workflow", return_value=self.seed_workflow),
              patch.object(drain.custody, "retained", side_effect=closed_interval),
              redirect_stderr(io.StringIO()) as errors, redirect_stdout(io.StringIO())):
            exit_code = drain.main(arguments)
            return exit_code, errors.getvalue()

    def prepare(self, root, run_id, artifact_id, *, through=END):
        self.assertEqual(self.invoke(root, run_id, "plan-desired", through=through), (0, ""))
        manifest = read(root, drain.filename(drain.MANIFEST))
        self.api.publish(manifest, artifact_id)
        return manifest, read(root, drain.desired_status.CURSOR_FILE)

    def test_first_authenticated_attempt_stages_and_applies_a_pending_revocation(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            manifest, progress = self.prepare(root, FIRST_ACTIVE, 800)
            self.assertEqual((manifest["selection_cursor"], progress["next_pr"]), (0, 13))
            self.assertEqual(self.invoke(root, FIRST_ACTIVE, "apply-desired", "--manifest-artifact-id", "800"), (0, ""))
            receipt = read(root, drain.filename(drain.RECEIPT))
            self.assertEqual(list(receipt["outcomes"].values()), ["applied"])
        self.assertEqual([head for head, _ in self.api.appended], [FIRST])
        self.assertEqual(self.api.appended[0][1]["state"], "pending")

    def test_seed_with_successful_apply_cannot_authorize_the_first_writer(self):
        self.api.skipped.remove((ACTIVATION, 1))
        with tempfile.TemporaryDirectory() as first:
            code, error = self.invoke(Path(first), FIRST_ACTIVE, "plan-desired")
            self.assertEqual(code, 2)
            self.assertIn("lacks a completed read-only writer seed", error)
        self.assertEqual(self.api.appended, [])

    def test_read_only_seed_checks_skipped_step_timing(self):
        seed = (ACTIVATION, 1)
        writer = drain.writer_job(self.api, REPO, SOURCE, *seed)
        apply = drain.ownership.step_named(writer, drain.APPLY_STEP)
        with (patch.object(drain.ownership, "protected_workflow", return_value=self.seed_workflow),
              patch.object(drain, "writer_job", return_value=writer)):
            for started, ended, expected in ((None, None, True), (stamp(9), stamp(9), True),
                                             (stamp(8), stamp(9), False)):
                with self.subTest(started=started, ended=ended):
                    apply.update(started_at=started, completed_at=ended)
                    self.assertEqual(drain.seed_committed(self.api, REPO, seed, SOURCE), expected)

    def test_retained_uncertainty_does_not_fill_the_batch_for_unrelated_heads(self):
        held = [format(index + 500, "040x") for index in range(70)]
        checkpoint = [[[18, 1, 850], SOURCE, head, 701 + index] for index, head in enumerate(held)]
        for index, head in enumerate(held[:4]):
            self.api.set_shared_head(head, [index * 2 + 1, index * 2 + 2])
        manifest, progress = drain.stage_desired_manifest(
            self.api, REPO, REPO_ID, FIRST_ACTIVE, 1, SOURCE, ACTIVATION, 0, (set(), {}),
            checkpoint=checkpoint, checker=eligible_source,
        )
        self.assertEqual(manifest["checkpoint"], checkpoint)
        self.assertEqual([plan["write"]["head"] for plan in manifest["plans"]], [FIRST])
        self.assertEqual(progress["next_pr"], 13)
        self.assertEqual(self.api.appended, [])

    def test_history_checks_rotate_without_dropping_uncertain_heads(self):
        held = [format(index + 500, "040x") for index in range(70)]
        manifest = {"checkpoint": [[[18, 1, 850], SOURCE, head, 701 + index]
                                   for index, head in enumerate(held)],
                    "repository": REPO, "run_id": FIRST_ACTIVE, "version": 4, "plans": []}
        rows = list(drain.checkpoint_entries(manifest, eligible_source))
        unresolved = {plan.head: [plan] for plan, _, _, _ in rows}
        origins = {plan.target_url: (item, source, binding) for plan, item, source, binding in rows}
        with patch.object(drain, "status_history", return_value=[]) as history:
            retained = drain.compact_operations(self.api, REPO, unresolved, origins)
        self.assertEqual([args.args[-1] for args in history.call_args_list], held[:drain.BATCH_SIZE])
        self.assertEqual([row[2] for row in retained], held[drain.BATCH_SIZE:] + held[:drain.BATCH_SIZE])

    def test_provider_capacity_is_a_no_send_result_and_other_heads_continue(self):
        self.api.set_shared_head(SECOND, [14, 15])
        for _ in range(999):
            self.api.add_status(FIRST, "success", "Old certification")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.prepare(root, FIRST_ACTIVE, 800)
            self.assertEqual(self.invoke(root, FIRST_ACTIVE, "apply-desired", "--manifest-artifact-id", "800"), (0, ""))
            receipt = read(root, drain.filename(drain.RECEIPT))
        self.assertCountEqual(receipt["outcomes"].values(), ["not-sent", "applied"])
        self.assertEqual([head for head, _ in self.api.appended], [SECOND])

    def test_unavailable_authorization_records_a_no_send_receipt(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            manifest, _ = self.prepare(root, FIRST_ACTIVE, 800)
            record, = manifest["plans"]
            _, plan = drain.read_plan(manifest, record)
            with patch.object(drain, "desired_status_still_stale",
                              side_effect=controller.EventError("fixture evidence unavailable")) as authorize:
                self.assertEqual(self.invoke(root, FIRST_ACTIVE, "apply-desired", "--manifest-artifact-id", "800"),
                                 (0, ""))
            authorize.assert_called_once()
            receipt = read(root, drain.filename(drain.RECEIPT))
            self.assertEqual(receipt["outcomes"], {plan.target_url: "not-sent"})
        self.assertEqual(self.api.appended, [])

    def test_expired_primary_recovers_from_the_retained_original_manifest_copy(self):
        with tempfile.TemporaryDirectory() as first:
            root = Path(first)
            _, progress = self.prepare(root, FIRST_ACTIVE, 800)
            self.assertEqual(self.invoke(root, FIRST_ACTIVE, "copy-desired", "--manifest-artifact-id", "800"), (0, ""))
            backup = read(root, drain.filename(drain.BACKUP))
            self.api.publish(backup, 804)
            self.assertEqual(self.invoke(root, FIRST_ACTIVE, "apply-desired", "--manifest-artifact-id", "800"), (0, ""))
            self.api.publish(read(root, drain.filename(drain.RECEIPT)), 801)
            self.api.attach(FIRST_ACTIVE, 1, 802, progress["next_pr"])
        self.api.scheduler(FIRST_ACTIVE, 3, status="completed", conclusion="success")
        self.api.artifacts[800]["expired"] = True
        inspected = drain.inspect_attempt(self.api, REPO, REPO_ID, FIRST_ACTIVE, 1, eligible_source)
        self.assertEqual(inspected["missing"], [drain.MANIFEST])
        self.assertEqual(inspected["artifacts"][drain.BACKUP], (FIRST_ACTIVE, 1, 804))
        self.api.scheduler(30, 5)
        self.api.artifacts[804]["expired"] = True
        with tempfile.TemporaryDirectory() as next_run:
            root = Path(next_run)
            code, error = self.invoke(root, 30, "plan-desired")
            self.assertEqual(code, 2)
            self.assertIn("lacks its protected status manifest and recovery copy", error)
            self.assertFalse((root / drain.filename(drain.MANIFEST)).exists())
        self.api.artifacts[804]["expired"] = False
        with tempfile.TemporaryDirectory() as next_run:
            manifest, _ = self.prepare(Path(next_run), 30, 805)
        self.assertEqual(backup["original"], [FIRST_ACTIVE, 1, 800])
        self.assertEqual(manifest["selection_cursor"], progress["next_pr"])
        self.assertEqual(manifest["plans"], [])
        self.assertEqual([head for head, _ in self.api.appended], [FIRST])

    def test_writer_receipt_advances_cursor_despite_failed_proof_and_unstarted_next_writer(self):
        with tempfile.TemporaryDirectory() as first:
            root = Path(first)
            _, progress = self.prepare(root, FIRST_ACTIVE, 800)
            self.assertEqual(self.invoke(root, FIRST_ACTIVE, "apply-desired", "--manifest-artifact-id", "800"), (0, ""))
            self.api.publish(read(root, drain.filename(drain.RECEIPT)), 801)
            self.api.attach(FIRST_ACTIVE, 1, 802, progress["next_pr"])
        self.api.scheduler(FIRST_ACTIVE, 3, status="completed", conclusion="failure")
        self.api.scheduler(30, 5, status="completed", conclusion="cancelled")
        self.api.skipped.add((30, 1))
        self.api.scheduler(40, 7)
        with tempfile.TemporaryDirectory() as third:
            manifest, _ = self.prepare(Path(third), 40, 803)
            self.assertEqual(manifest["selection_cursor"], 13)
            self.assertEqual(manifest["plans"], [])
        self.assertEqual([head for head, _ in self.api.appended], [FIRST])


if __name__ == "__main__":
    unittest.main()
