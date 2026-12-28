"""Select already retained positive reuse proof for a protected scheduler."""

from datetime import datetime, timedelta, timezone
import http.client

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_custody as custody
import reuse_status_artifacts as artifacts
import reuse_status_inventory as inventory
import reuse_status_reconcile as desired


PROOF_FILE = "reuse-status-positive-proof.json"
PROOF_JOB = "Commit protected status proofs"
PROOF_STEP = "Retain protected status proofs"
PROOF_FIELDS = frozenset(("snapshot", "ci", "reviews", "analysis", "suppression"))
MAX_PROOF_SIZE = 32768
MAX_PROOF_ATTEMPTS = 8
EVIDENCE_ERRORS = (OSError, KeyError, ValueError, TypeError, http.client.HTTPException)


def artifact_name(run_id, attempt):
    return f"reuse-status-positive-proof-{controller.number(run_id)}-{controller.number(attempt)}"


def proof_digest(verified):
    return desired.fingerprint({key: value for key, value in verified.items() if key != "locator"})


def previous_schedules(rows, active):
    """Return bounded first-attempt leads in newest-first workflow order."""
    available = (row for row in rows.values() if row["run_number"] < active["run_number"]
                 and row["status"] == "completed" and row["head_sha"] == active["head_sha"])
    return sorted(available, key=lambda row: row["run_number"], reverse=True)[:MAX_PROOF_ATTEMPTS]


def committed_producer(api, repository, run):
    root = f"/repos/{repository}/actions/runs/{run['id']}/attempts/{run['run_attempt']}"
    document = api.request(f"{root}/jobs?per_page=100&page=1")
    jobs, total = document["jobs"], document["total_count"]
    if not isinstance(jobs, list) or type(total) is not int or total != len(jobs) or not 1 <= total <= 100:
        raise controller.EventError("Positive proof job inventory is incomplete")
    producers = [job for job in jobs if job["name"] == PROOF_JOB]
    if len(producers) != 1:
        raise controller.EventError("Positive proof producer is missing or ambiguous")
    producer = producers[0]
    if (producer["status"] != "completed" or producer["conclusion"] != "success"
            or controller.number(producer["run_id"]) != run["id"]
            or controller.number(producer["run_attempt"]) != run["run_attempt"]
            or producer["head_sha"] != run["head_sha"]):
        raise controller.EventError("Positive proof did not complete in its protected producer")
    steps = [step for step in producer["steps"] if step["name"] == PROOF_STEP]
    if len(steps) != 1 or (steps[0]["status"], steps[0]["conclusion"]) != ("completed", "success"):
        raise controller.EventError("Positive proof upload did not complete")
    return producer


def documented_proofs(archive, repository, repository_id, run):
    document = artifacts.load_document(archive, PROOF_FILE, MAX_PROOF_SIZE)
    expected = {"version": 1, "repository": repository, "repository_id": repository_id,
                "source": run["head_sha"], "run_id": run["id"], "attempt": run["run_attempt"]}
    if (not isinstance(document, dict) or set(document) != {*expected, "proofs"}
            or any(type(document[k]) is not type(v) or document[k] != v for k, v in expected.items())
            or not isinstance(document["proofs"], list) or len(document["proofs"]) > desired.BATCH_SIZE):
        raise controller.EventError("Positive proof archive does not match its protected producer")
    return document["proofs"]


def read_committed(api, repository, repository_id, workflow, row, checker):
    # Proofs on retry attempts cannot supersede custody held by the original schedule.
    item = (row["run_id"], 1)
    run = custody.protected_attempt(api, repository, repository_id, workflow, item, checker)
    if (run["status"] != "completed" or run["conclusion"] not in ("success", *controller.CI_BLOCKED)
            or controller.number(run["run_number"]) != row["run_number"]
            or run["created_at"] != row["created_at"] or run["head_sha"] != row["head_sha"]):
        raise controller.EventError("Positive proof producer moved from its listed identity")
    name = artifact_name(*item)
    located = artifacts.attempt_artifacts(api, repository, item[0], {name})
    if name not in located:
        return None, ()
    producer = committed_producer(api, repository, run)
    locator = (*item, located[name])
    loaded, archive = artifacts.read_run_artifact(api, repository, repository_id, *locator, name)
    proofs = documented_proofs(archive, repository, repository_id, run)
    if (loaded != run or committed_producer(api, repository, run) != producer
            or artifacts.attempt_artifacts(api, repository, item[0], {name}) != located
            or custody.protected_attempt(api, repository, repository_id, workflow, item, checker) != run):
        raise controller.EventError("Positive proof changed during protected artifact readback")
    return locator, proofs


def verify_positive(api, expected, proof, reviewers):
    if not isinstance(proof, dict) or set(proof) != PROOF_FIELDS or expected["outcome"] != "request-proof":
        raise controller.EventError("Malformed positive status proof")
    snapshot = controller.validate_snapshot(proof["snapshot"])
    analysis = controller.validate_result(proof["analysis"], snapshot)
    suppression = controller.validate_suppression(proof["suppression"], snapshot)
    ci = [controller.number(suppression[key]) for key in ("runId", "runAttempt")]
    if (analysis["detector_exit"] != 0 or snapshot != expected["snapshot"]
            or proof["ci"] != ci or ci != expected["ci"] or proof["reviews"] != expected["reviews"]
            or expected["evidence_marker"] != desired.evidence_marker(snapshot, ci, proof["reviews"])):
        raise controller.EventError("Positive status proof does not match the selected revision and evidence")
    if desired.observe_pull(api, snapshot, reviewers) != expected:
        raise controller.EventError("Live positive status evidence moved")
    reviews = controller.review_evidence(api, snapshot, analysis, reviewers)
    producer = controller.suppression_evidence(api, snapshot, suppression)
    if (controller.review_evidence(api, snapshot, analysis, reviewers) != reviews
            or controller.suppression_evidence(api, snapshot, suppression) != producer
            or desired.observe_pull(api, snapshot, reviewers) != expected):
        raise controller.EventError("Live positive status evidence changed during verification")
    return {"snapshot": snapshot, "ci": ci, "reviews": proof["reviews"],
            "evidence_marker": expected["evidence_marker"], "analysis": analysis, "suppression": suppression}


def select_committed(api, repository, repository_id, observation, current, source, checker, *, through=None):
    """Resolve retained proofs for this batch without granting write authority."""
    if (observation["repository"], observation["repository_id"], observation["policy_source"]) != (
            repository, repository_id, source):
        raise controller.EventError("Positive proof selection has a different protected observation")
    workflow_id = inventory.workflow_identity(api, repository)
    workflow = {"id": workflow_id, "name": artifacts.WORKFLOW_NAME, "path": artifacts.WORKFLOW}
    active = custody.protected_attempt(api, repository, repository_id, workflow, current, checker)
    if current[1] != 1 or active["status"] != "in_progress" or active["head_sha"] != source:
        raise controller.EventError("Positive proof selection requires the current protected scheduled attempt")
    if through is None:
        now = datetime.now(timezone.utc).replace(tzinfo=None, microsecond=0)
        through = inventory.utc_stamp(now - inventory.SECOND)
    start = inventory.utc_stamp(min(inventory.read_time(active["created_at"]), inventory.read_time(through))
                                - timedelta(days=1))
    rows = custody.discovery(api, repository, repository_id, start, through, workflow_id)
    active_row = rows.get(current[0])
    if (active_row is None or active_row["latest_attempt"] != current[1]
            or (active_row["run_number"], active_row["head_sha"], active_row["status"]) != (
                active["run_number"], source, "in_progress")):
        raise controller.EventError("Positive proof writer is missing from the protected schedule listing")
    owner = controller.live_repository(api, repository, repository_id)["owner"]["login"]
    reviewers = [owner]
    policy.trusted_reviewers(reviewers)
    requested = {row["number"]: {key: value for key, value in row.items() if key not in ("number", "head")}
                 for row in observation["selected"] if row["outcome"] == "request-proof"}
    found = {}
    for row in previous_schedules(rows, active):
        if len(found) == len(requested):
            break
        try:
            locator, proofs = read_committed(api, repository, repository_id, workflow, row, checker)
        except EVIDENCE_ERRORS:
            continue
        select_batch(api, requested, found, locator, proofs, reviewers)
    if (custody.discovery(api, repository, repository_id, start, through, workflow_id) != rows
            or custody.protected_attempt(api, repository, repository_id, workflow, current, checker) != active
            or controller.branch_sha(api, repository, "main") != source):
        raise controller.EventError("Positive proof schedule or protected source changed during selection")
    return [found[number] for number in requested if number in found]


def select_batch(api, requested, found, locator, proofs, reviewers):
    by_pull = {}
    for evidence in proofs:
        try:
            number = controller.number(evidence["snapshot"]["pull_number"])
        except EVIDENCE_ERRORS:
            continue
        by_pull.setdefault(number, []).append(evidence)
    for number, matching in by_pull.items():
        if number not in requested or number in found or len(matching) != 1:
            continue
        try:
            verified = verify_positive(api, requested[number], matching[0], reviewers)
            found[number] = {"locator": list(locator), **verified}
        except EVIDENCE_ERRORS:
            continue


def reread_selected(api, repository, repository_id, current, source, checker, locator, pull, head):
    """Revalidate the exact prior artifact and PR at the moment of publication."""
    workflow_id = inventory.workflow_identity(api, repository)
    workflow = {"id": workflow_id, "name": artifacts.WORKFLOW_NAME, "path": artifacts.WORKFLOW}
    active = custody.protected_attempt(api, repository, repository_id, workflow, current, checker)
    prior = custody.protected_attempt(api, repository, repository_id, workflow, locator[:2], checker)
    if (active["status"] != "in_progress" or active["head_sha"] != source or locator[1] != 1
            or prior["run_number"] >= active["run_number"] or prior["head_sha"] != source):
        raise controller.EventError("Selected positive proof does not precede the protected writer")
    row = {"run_id": prior["id"], "run_number": prior["run_number"],
           "created_at": prior["created_at"], "head_sha": prior["head_sha"]}
    selected, documents = read_committed(api, repository, repository_id, workflow, row, checker)
    if selected != locator:
        raise controller.EventError("Selected positive proof archive no longer matches its staged locator")
    observation = desired.observe(api, repository, repository_id, source, cursor=pull - 1, limit=1)
    matches = [row for row in observation["selected"] if row["number"] == pull and row["head"] == head]
    if len(matches) != 1 or matches[0]["outcome"] != "request-proof":
        raise controller.EventError("Selected positive proof no longer has an eligible live pull")
    expected = {key: value for key, value in matches[0].items() if key not in ("number", "head")}
    reviewers = [controller.live_repository(api, repository, repository_id)["owner"]["login"]]
    found = {}
    select_batch(api, {pull: expected}, found, locator, documents, reviewers)
    if pull not in found:
        raise controller.EventError("Selected positive proof no longer verifies")
    return found[pull]
