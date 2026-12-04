"""Exercise positive proof selection and the protected workflow owner contract."""

from contextlib import redirect_stderr
from copy import deepcopy
import hashlib
import io
import json
import os
from pathlib import Path
import shlex
import tempfile
import unittest
from unittest.mock import patch

import reuse_event as controller
import reuse_status_drain as drain
import reuse_status_owner as owner
import reuse_status_produce as producer
import reuse_status_proof as proof
import reuse_status_reconcile as desired
import reuse_status_custody_test as writer_fixtures
from reuse_event_test import CI_RUNS, HEAD, PREFIX, ci_document, result_document, suppression_artifact, suppression_document
from reuse_status_custody_test import ACTIVATION, END, FIRST_ACTIVE, SECOND, SOURCE, WriterAPI, eligible_source
from reuse_status_artifact_fixture import encoded
from reuse_status_inventory_test import REPO, REPO_ID
from reuse_status_reconcile_test import ReconciliationAPI, open_pull


class ProofAPI(WriterAPI):
    def __init__(self):
        super().__init__()
        pulls = [open_pull(), open_pull(13, SECOND)]
        for pull in pulls:
            pull["base"]["repo"]["id"] = REPO_ID
        self.live = ReconciliationAPI(pulls)
        self.live.responses[PREFIX]["id"] = REPO_ID
        for index, pull in enumerate(pulls):
            number, head = pull["number"], pull["head"]["sha"]
            run_id, artifact_id = 41 + index, 101 + index
            ci = ci_document()
            ci.update(id=run_id, head_sha=head, pull_requests=[pull], repository={"id": REPO_ID})
            route = CI_RUNS.replace(HEAD, head)
            self.live.responses.update({route: dict(total_count=1, workflow_runs=[ci]),
                                        f"{PREFIX}/actions/runs/{run_id}": ci})
            artifact = suppression_artifact()
            artifact.update(id=artifact_id, name=f"pr-report-inputs-{number}")
            artifact["workflow_run"].update(id=run_id, head_sha=head, repository_id=REPO_ID)
            self.live.responses[f"{PREFIX}/actions/artifacts/{artifact_id}"] = artifact
        self.live.page_responses.update({PREFIX + "/pulls/13/reviews": [], PREFIX + "/commits/" + SECOND + "/pulls": []})
        self.producers = {}

    def request(self, path, data=None):
        if data is not None:
            raise AssertionError("Positive proof selection attempted a mutation")
        if path in self.producers:
            return deepcopy(self.producers[path])
        if path in self.live.responses or path.startswith(PREFIX + "/pulls?per_page="):
            return self.live.request(path)
        return super().request(path)

    def pages(self, path):
        return self.live.pages(path)

    def graphql(self, query, variables):
        return self.live.graphql(query, variables)

    def attach_proof(self, run_id, identifier, entries, *, upload_result="success"):
        run = self.attempts[run_id, 1]
        route = f"{PREFIX}/actions/runs/{run_id}/attempts/1/jobs?per_page=100&page=1"
        self.producers[route] = {"total_count": 1, "jobs": [{
            "name": proof.PROOF_JOB, "status": "completed", "conclusion": "success", "head_sha": SOURCE,
            "run_id": run_id, "run_attempt": 1, "steps": [
                {"name": proof.PROOF_STEP, "status": "completed", "conclusion": upload_result},
            ],
        }]}
        document = {"version": 1, "repository": REPO, "repository_id": REPO_ID, "source": SOURCE,
                    "run_id": run_id, "attempt": 1, "proofs": entries}
        archive = encoded(document, proof.PROOF_FILE)
        self.archives[identifier] = archive
        self.artifacts[identifier] = {
            "id": identifier, "name": proof.artifact_name(run_id, 1), "expired": False, "size_in_bytes": len(archive),
            "digest": "sha256:" + hashlib.sha256(archive).hexdigest(), "created_at": run["updated_at"],
            "workflow_run": {"id": run_id, "head_sha": SOURCE, "repository_id": REPO_ID, "head_repository_id": REPO_ID},
        }


def proof_for(row):
    snapshot, ci = row["snapshot"], row["ci"]
    result = result_document()
    result["snapshot"] = deepcopy(snapshot)
    suppression = suppression_document()
    suppression.update(headSHA=snapshot["head"], runId=ci[0], runAttempt=ci[1], artifactId=89 + snapshot["pull_number"])
    return {"snapshot": snapshot, "ci": ci, "reviews": row["reviews"], "analysis": result, "suppression": suppression}


class PositiveReceiptTest(unittest.TestCase):
    def setUp(self):
        self.api = ProofAPI()
        self.api.scheduler(ACTIVATION, 1, status="completed", conclusion="cancelled")
        self.api.scheduler(20, 3, status="completed", conclusion="success")
        self.api.scheduler(30, 5)
        self.observation = desired.observe(self.api, REPO, REPO_ID, SOURCE)
        self.first, self.second = [proof_for(row) for row in self.observation["selected"]]

    def select(self):
        return proof.select_committed(self.api, REPO, REPO_ID, self.observation, (30, 1), SOURCE,
                                      eligible_source, through=END)

    def test_chooses_newest_usable_committed_artifact_for_each_selected_pull(self):
        self.api.attach_proof(ACTIVATION, 806, [self.first, self.second])
        self.api.attach_proof(20, 807, [self.first])
        self.api.attach_proof(30, 808, [self.second])
        first, second = self.select()
        self.assertEqual((first["locator"], second["locator"]), ([20, 1, 807], [ACTIVATION, 1, 806]))
        self.assertEqual([first["snapshot"]["head"], second["snapshot"]["head"]], [HEAD, SECOND])
        self.assertEqual(first["evidence_marker"], self.observation["selected"][0]["evidence_marker"])


class DormantPositiveProducerTest(unittest.TestCase):
    def test_prepares_next_rotation_then_commits_only_still_verified_proof(self):
        api = ProofAPI()
        observed = desired.observe(api, REPO, REPO_ID, SOURCE)
        selected = observed["selected"]
        current = (30, 1)
        with tempfile.TemporaryDirectory() as directory:
            runner = Path(directory)
            second_batch = {**observed, "selected": list(reversed(selected))}
            with (patch.object(producer.desired, "observe", side_effect=[{**observed, "next_pr": 27}, second_batch]) as observe,
                  patch.object(producer.controller, "analyze",
                               side_effect=lambda _api, snapshot, _path: {**result_document(), "snapshot": snapshot})):
                producer.prepare(api, REPO, REPO_ID, SOURCE, current, 13, runner, runner)
            self.assertEqual([call.kwargs["cursor"] for call in observe.call_args_list], [13, 27])
            prepared = producer.read_scratch(runner, producer.CANDIDATE_FILE)
            self.assertEqual([row["snapshot"]["pull_number"] for row in prepared["candidates"]], [13, 12])
            suppression = {str(row["number"]): proof_for(row)["suppression"] for row in selected}
            producer.write_scratch(runner, producer.SUPPRESSION_FILE, suppression)
            api.live.page_responses[PREFIX + "/pulls/12/reviews"] = []
            producer.commit(api, REPO, REPO_ID, SOURCE, current, runner)
            result = producer.read_scratch(runner, proof.PROOF_FILE)
            self.assertEqual([row["snapshot"]["pull_number"] for row in result["proofs"]], [13])
            self.assertEqual(current, (result["run_id"], result["attempt"]))
        self.assertEqual(api.appended, [])


def relocated_workflow():
    path = Path(__file__).resolve().parents[1] / ".github/workflows/reuse-check.yml"
    live = owner.parse_workflow(path.read_text(encoding="utf-8"))
    local = deepcopy(live)
    for job in local["jobs"].values():
        if job.get("permissions", {}).get("statuses") == "write":
            job["permissions"]["statuses"] = "read"
    owner.named_job(list(local["jobs"].values()), owner.WRITER_JOB)["permissions"]["statuses"] = "write"
    local["env"][owner.ACTIVATION_ENV] = str(ACTIVATION)
    return live, local


class ScheduledOwnerTest(unittest.TestCase):
    def test_scheduled_rehearsal_can_record_a_seed_without_writing_statuses(self):
        live, relocated = relocated_workflow()
        triggers = live.get("on", live.get("true"))
        self.assertEqual(triggers["schedule"], [{"cron": "37 * * * *"}])
        self.assertEqual(live["env"]["REUSE_WRITER_ACTIVATION_RUN_ID"], "")
        self.assertIn("github.event_name != 'schedule' &&", live["jobs"]["prepare"]["if"])
        writer = live["jobs"]["drain-scheduled-status"]
        self.assertEqual(writer["permissions"], {
            "actions": "read", "contents": "read", "pull-requests": "read", "statuses": "read",
        })
        self.assertEqual({name for name, job in live["jobs"].items()
                          if job["permissions"].get("statuses") == "write"},
                         {"prepare", "invalidate-base", "publish"})
        owner.verify_proof_producer(live)
        owner.verify_seed_workflow(live)
        with self.assertRaisesRegex(controller.EventError, "exactly one status-writing job"):
            owner.verify_workflow(live)
        owner.verify_workflow(relocated)

    def test_unconfigured_activation_does_not_produce_a_manifest(self):
        live, _ = relocated_workflow()
        writer = live["jobs"]["drain-scheduled-status"]
        arguments = shlex.split(owner.step_named(writer, owner.STAGE_STEP)["run"])[5:]
        fixture = writer_fixtures.RetainedWriterTest()
        fixture.setUp()
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            origin = live["env"]["REUSE_WRITER_ACTIVATION_RUN_ID"]
            code, error = fixture.invoke(root, ACTIVATION, *arguments, origin=origin)
            self.assertEqual(code, 2)
            self.assertIn("activation is not configured", error)
            self.assertFalse((root / drain.filename(drain.MANIFEST)).exists())
            self.assertEqual(fixture.api.appended, [])

    def test_scheduled_rehearsal_stages_an_empty_seed_with_read_only_client(self):
        live, _ = relocated_workflow()
        writer = live["jobs"]["drain-scheduled-status"]
        seed_step = owner.step_named(writer, owner.SEED_STEP)
        self.assertEqual(owner.step_named(writer, owner.APPLY_STEP)["if"], owner.ACTIVATED_ONLY)
        api = WriterAPI()
        api.scheduler(ACTIVATION, 1)
        api.live_step = owner.SEED_STEP
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            environment = {"GITHUB_EVENT_NAME": "schedule", "GITHUB_RUN_ID": str(ACTIVATION),
                           "GITHUB_RUN_ATTEMPT": "1", "RUNNER_TEMP": directory, owner.ACTIVATION_ENV: ""}
            with (patch.dict(os.environ, environment, clear=True),
                  patch.object(owner, "protected_workflow", return_value=live),
                  patch.object(drain, "protected_environment",
                               return_value=(api, REPO, REPO_ID, SOURCE, eligible_source)) as client):
                self.assertEqual(drain.main(shlex.split(seed_step["run"])[5:]), 0)
            client.assert_called_once_with(read_only=True)
            manifest = writer_fixtures.read(root, drain.filename(drain.MANIFEST))
            self.assertEqual((manifest["activation_run_id"], manifest["plans"], manifest["checkpoint"]),
                             (ACTIVATION, [], []))
            self.assertEqual(writer_fixtures.read(root, desired.CURSOR_FILE)["next_pr"], 0)
        self.assertEqual(api.appended, [])

    def test_actual_scheduled_steps_apply_the_uploaded_manifest_in_fixture(self):
        _, relocated = relocated_workflow()
        owner.verify_workflow(relocated)
        writer = relocated["jobs"]["drain-scheduled-status"]
        stage = shlex.split(owner.step_named(writer, owner.STAGE_STEP)["run"])[5:]
        apply = shlex.split(owner.step_named(writer, owner.APPLY_STEP)["run"])[5:]
        self.assertEqual(apply[-1], "$" + "{" + owner.MANIFEST_ID_ENV + "}")
        fixture = writer_fixtures.RetainedWriterTest()
        fixture.setUp()
        with tempfile.TemporaryDirectory() as staging, tempfile.TemporaryDirectory() as applying:
            stage_root, apply_root = Path(staging), Path(applying)
            self.assertEqual(fixture.invoke(stage_root, FIRST_ACTIVE, *stage), (0, ""))
            manifest = writer_fixtures.read(stage_root, drain.filename(drain.MANIFEST))
            self.assertTrue((stage_root / desired.CURSOR_FILE).is_file())
            fixture.api.publish(manifest, 805)
            self.assertEqual(fixture.invoke(apply_root, FIRST_ACTIVE, *apply[:-1], "805"), (0, ""))
            self.assertTrue((apply_root / drain.filename(drain.RECEIPT)).is_file())
            self.assertEqual(len(fixture.api.appended), 1)

    def test_writer_requires_the_configured_activation_before_journal_custody(self):
        _, relocated = relocated_workflow()
        self.assertEqual(owner.verify_workflow(relocated), str(ACTIVATION))
        with tempfile.TemporaryDirectory() as directory:
            environment = {"GITHUB_RUN_ID": str(ACTIVATION), "GITHUB_RUN_ATTEMPT": "1",
                           "RUNNER_TEMP": directory, owner.ACTIVATION_ENV: str(ACTIVATION + 1)}
            api = ProofAPI()
            with (patch.dict(os.environ, environment, clear=True),
                  patch.object(drain, "protected_environment", return_value=(api, REPO, REPO_ID, SOURCE, eligible_source)),
                  patch.object(owner.controller, "git", return_value=json.dumps(relocated)),
                  patch.object(drain, "scheduled_writer") as scheduled,
                  redirect_stderr(io.StringIO()) as stderr):
                self.assertEqual(drain.main(["apply-desired", "--manifest-artifact-id", "805"]), 2)
            self.assertIn("does not match its immutable workflow", stderr.getvalue())
            scheduled.assert_not_called()


if __name__ == "__main__":
    unittest.main()
