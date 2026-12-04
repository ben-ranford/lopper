#!/usr/bin/env python3
"""Run a bounded batch of the protected reuse status writer."""

import argparse
from dataclasses import asdict
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_custody as custody
import reuse_status_artifacts as artifacts
import reuse_status_inventory as producer_inventory
import reuse_status_owner as ownership
import reuse_status_produce as proof_producer
import reuse_status_proof as positive_proof
import reuse_status_reconcile as desired_status
from reuse_status_publication import Disposition, StatusPlan, reconcile, write_planned_status
from queue_me_reuse import ReadOnlyGitHub


BATCH_SIZE = 8
MAX_JOURNAL_SIZE = 32768
# Retain the full supported open inventory plus a generation of closed heads.
MAX_CHECKPOINT_OPERATIONS = 2 * desired_status.MAX_OPEN_PULLS + BATCH_SIZE
MAX_CHECKPOINT_SIZE = 1024 * 1024
MAX_CHECKPOINT_ARCHIVE = 2 * 1024 * 1024
SCHEDULED_VERSIONS = (2, 3, 4)
CHECKPOINT_VERSIONS = (3, 4)
MANIFEST = "manifest"
BACKUP = "backup"
RECEIPT = "receipt"
WRITER_JOB = ownership.WRITER_JOB
STAGE_STEP = ownership.STAGE_STEP
APPLY_STEP = ownership.APPLY_STEP
SETTLED_OUTCOMES = frozenset((Disposition.APPLIED.value, Disposition.OBSOLETE.value))
REVALIDATION_PENDING = "Protected reuse evidence changed; awaiting exact revision revalidation"


def encode(document):
    return json.dumps(document, sort_keys=True, separators=(",", ":"))


def artifact_name(kind, run_id, attempt):
    if kind not in (MANIFEST, RECEIPT, BACKUP):
        raise controller.EventError("Unknown status journal type")
    return f"reuse-status-drain-{kind}-{controller.number(run_id)}-{controller.number(attempt)}"


def filename(kind):
    return f"reuse-status-drain-{kind}.json"


def locator(value):
    if not isinstance(value, list) or len(value) != 3:
        raise controller.EventError("Invalid status artifact locator")
    return tuple(map(controller.number, value))


def desired_operation_id(source, head, previous_id):
    return hashlib.sha256(encode(["desired-state", source, head, previous_id]).encode()).hexdigest()


def positive_operation_id(source, head, previous, marker, binding, publisher_run):
    if (not isinstance(binding, dict) or set(binding) != {"pull", "artifact", "digest"}
            or not isinstance(binding["digest"], str) or not re.fullmatch(r"[A-Za-z0-9_-]{43}", binding["digest"])
            or not isinstance(marker, str) or not desired_status.CERTIFICATE.fullmatch(marker)):
        raise controller.EventError("Malformed protected positive status identity")
    producing_run, attempt, _ = locator(binding["artifact"])
    controller.number(binding["pull"])
    if producing_run == publisher_run or attempt != 1:
        raise controller.EventError("Positive status plan requires a prior protected first-attempt proof")
    return hashlib.sha256(encode(["desired-positive", source, head, previous, marker, binding]).encode()).hexdigest()


def status_history(api, repository, head):
    return api.pages(f"/repos/{repository}/commits/{head}/statuses")


def previous_status(history):
    current = current_context(history)
    return None if current is None else controller.number(current["id"])


def current_context(history):
    return next((row for row in history if row["context"].casefold() == controller.CONTEXT), None)


def read_journal(api, repository, repository_id, item, kind, source_is_protected):
    run_id, attempt, artifact_id = item
    archive_limit = MAX_CHECKPOINT_ARCHIVE if kind == MANIFEST else artifacts.MAX_ARCHIVE_SIZE
    size_limit = MAX_CHECKPOINT_SIZE if kind == MANIFEST else MAX_JOURNAL_SIZE
    run, archive = artifacts.read_run_artifact(api, repository, repository_id, run_id, attempt, artifact_id,
                                             artifact_name(kind, run_id, attempt), archive_limit=archive_limit)
    document = artifacts.load_document(archive, filename(kind), size_limit, archive_limit=archive_limit)
    return validate_journal(document, run, repository, repository_id, run_id, attempt, kind, source_is_protected)


def read_backup(api, repository, repository_id, item, checker):
    run_id, attempt, artifact_id = item
    run, archive = artifacts.read_run_artifact(api, repository, repository_id, run_id, attempt, artifact_id,
                                             artifact_name(BACKUP, run_id, attempt), archive_limit=MAX_CHECKPOINT_ARCHIVE)
    backup = artifacts.load_document(archive, filename(BACKUP), MAX_CHECKPOINT_SIZE + 1024,
                                     archive_limit=MAX_CHECKPOINT_ARCHIVE)
    if not isinstance(backup, dict) or set(backup) != {"version", "kind", "manifest", "original"}:
        raise controller.EventError("Malformed protected status recovery copy")
    if type(backup["version"]) is not int or backup["version"] != 1 or backup["kind"] != BACKUP:
        raise controller.EventError("Unsupported protected status recovery copy")
    original = locator(backup["original"])
    if original[:2] != item[:2] or original[2] == artifact_id:
        raise controller.EventError("Protected recovery copy does not identify its original manifest")
    manifest = validate_journal(backup["manifest"], run, repository, repository_id, run_id, attempt, MANIFEST, checker)
    return original, manifest


def validate_journal(document, run, repository, repository_id, run_id, attempt, kind, source_is_protected):
    expected = {"repository": repository, "repository_id": repository_id, "run_id": run_id,
                "attempt": attempt, "kind": kind}
    version = document.get("version") if isinstance(document, dict) else None
    scheduled = kind == MANIFEST and version in SCHEDULED_VERSIONS
    if (not isinstance(document, dict) or type(version) is not int
            or not (scheduled or kind == RECEIPT and version == 1)
            or set(document) != journal_fields(expected, kind, version)
            or any(type(document[key]) is not type(value) or document[key] != value for key, value in expected.items())
            or not source_is_protected(policy.immutable_sha(document["source"]))):
        raise controller.EventError("Status journal does not match the protected producer")
    if run["event"] != "schedule" or document["source"] != run["head_sha"]:
        raise controller.EventError("Status journal does not match the workflow source")
    if kind == MANIFEST:
        validate_scheduled_manifest(document, attempt, source_is_protected)
    elif not isinstance(document["outcomes"], dict) or len(document["outcomes"]) > BATCH_SIZE:
        raise controller.EventError("Status receipt exceeds the drain batch bound")
    return document


def journal_fields(expected, kind, version):
    fields = set(expected) | {"version", "source"}
    if kind == RECEIPT:
        return fields | {"manifest", "outcomes"}
    fields |= {"cursor", "consumed", "plans", "activation_run_id", "selection_cursor"}
    if version in CHECKPOINT_VERSIONS:
        fields.add("checkpoint")
    return fields


def validate_scheduled_manifest(document, attempt, source_is_protected):
    if (type(document["cursor"]) is not int or document["cursor"] < 0
            or not isinstance(document["plans"], list) or len(document["plans"]) > BATCH_SIZE):
        raise controller.EventError("Status manifest exceeds the drain batch bound")
    controller.number(document["activation_run_id"])
    desired_status.pr_cursor(document["selection_cursor"])
    if document["cursor"] != 0 or document["consumed"] != []:
        raise controller.EventError("Scheduled manifest cannot carry a legacy replay cursor or event inventory")
    if document["version"] in CHECKPOINT_VERSIONS:
        if attempt != 1:
            raise controller.EventError("A rerun cannot publish a status checkpoint")
        tuple(checkpoint_entries(document, source_is_protected))


def inspect_attempt(api, repository, repository_id, run_id, attempt, checker):
    """Resolve and authenticate one attempt. An absent artifact remains unresolved."""
    run_id, attempt = controller.number(run_id), controller.number(attempt)
    prefix = f"/repos/{controller.repository_name(repository)}/actions"
    workflow = api.request(f"{prefix}/workflows/reuse-check.yml")
    path = f"{prefix}/runs/{run_id}/attempts/{attempt}"
    run = api.request(path)
    artifacts.validate_run(run, workflow, run_id, attempt, repository_id)
    names = {kind: artifact_name(kind, run_id, attempt) for kind in (MANIFEST, BACKUP, RECEIPT)}
    expected = set(names.values())
    selected = artifacts.attempt_artifacts(api, repository, run_id, expected, skip_expired=True)
    missing = [kind for kind, name in names.items() if name not in selected]
    located = {kind: (run_id, attempt, selected[name]) for kind, name in names.items() if name in selected}
    manifest_key, manifest = custody.retained_manifest(
        api, repository, repository_id, (run_id, attempt), run["head_sha"],
        selected.get(names[MANIFEST]), selected.get(names[BACKUP]), checker,
        read_journal, read_backup, backup_committed,
    )
    if MANIFEST in located and BACKUP in located:
        recovered = custody.retained_manifest(
            api, repository, repository_id, (run_id, attempt), run["head_sha"],
            None, selected[names[BACKUP]], checker, read_journal, read_backup, backup_committed,
        )
        if recovered != (manifest_key, manifest):
            raise controller.EventError("Protected recovery copy does not match its original manifest")
    receipts = {}
    if RECEIPT in located:
        receipt = read_journal(api, repository, repository_id, located[RECEIPT], RECEIPT, checker)
        if locator(receipt["manifest"]) != manifest_key:
            raise controller.EventError("Status receipt lacks its authenticated attempt manifest")
        receipts[manifest_key] = receipt
    if manifest is not None:
        replay_history({manifest_key: manifest}, receipts)
    if (artifacts.attempt_artifacts(api, repository, run_id, expected, skip_expired=True) != selected
            or api.request(path) != run):
        raise controller.EventError("Selected status producer or artifacts moved during inspection")
    return {"run_id": run_id, "attempt": attempt, "status": run["status"], "artifacts": located, "missing": missing}


def make_document(kind, repository, repository_id, run_id, attempt, source, **contents):
    return dict(version=1, kind=kind, repository=repository, repository_id=repository_id,
                run_id=run_id, attempt=attempt, source=source, **contents)


def read_plan(manifest, record):
    positive = manifest["version"] == 4 and set(record) == {"desired", "positive", "write"}
    if manifest["version"] not in SCHEDULED_VERSIONS or not (positive or set(record) == {"desired", "write"}):
        raise controller.EventError("Unknown protected status plan source")
    item = controller.number(record["desired"])
    plan = StatusPlan(**record["write"])
    allowed = {"pending"}
    if positive:
        binding = record["positive"]
        expected = positive_operation_id(manifest["source"], plan.head, plan.expected_status_id,
                                         plan.description, binding, manifest["run_id"])
        if binding["pull"] != item:
            raise controller.EventError("Positive status proof is bound to a different pull")
        allowed = {"success"}
    else:
        expected = desired_operation_id(manifest["source"], plan.head, controller.number(plan.expected_status_id))
        if plan.description != REVALIDATION_PENDING:
            raise controller.EventError("Desired-state manifest may only stage a pending revocation")
    if (plan.repository != manifest["repository"] or plan.publisher_run != manifest["run_id"]
            or plan.publisher_attempt != manifest["attempt"] or plan.state not in allowed
            or plan.intent_id != expected):
        raise controller.EventError("Status write does not belong to its protected manifest")
    return item, plan


def checkpoint_entries(manifest, source_is_protected):
    """Restore the original operation identity from a compacted pre-send manifest."""
    pending = manifest["checkpoint"]
    if not isinstance(pending, list) or len(pending) + len(manifest["plans"]) > MAX_CHECKPOINT_OPERATIONS:
        raise controller.EventError("Status checkpoint exceeded its operation bound")
    seen = set()
    for row in pending:
        plan, item, source, binding = read_checkpoint_operation(manifest, row, source_is_protected)
        if plan.target_url in seen:
            raise controller.EventError("Duplicate uncertain status checkpoint operation")
        seen.add(plan.target_url)
        yield plan, item, source, binding


def read_checkpoint_operation(manifest, row, source_is_protected):
    allowed_lengths = (4, 6) if manifest["version"] == 4 else (4,)
    if not isinstance(row, list) or len(row) not in allowed_lengths:
        raise controller.EventError("Malformed uncertain status checkpoint operation")
    origin, source, head, previous = row[:4]
    item = locator(origin)
    source = policy.immutable_sha(source)
    if item[0] == manifest["run_id"] or not source_is_protected(source):
        raise controller.EventError("Status checkpoint operation does not precede its protected producer")
    binding = None
    if len(row) == 6:
        marker, binding = row[4:]
        identifier = positive_operation_id(source, head, previous, marker, binding, item[0])
        state = "success"
    else:
        controller.number(previous)
        marker, state = REVALIDATION_PENDING, "pending"
        identifier = desired_operation_id(source, head, previous)
    plan = StatusPlan(manifest["repository"], head, previous, *item[:2], identifier, state, marker)
    return plan, item, source, binding


def replay_history(manifests, receipts, unstarted=frozenset(), *, origins=None, checker=lambda _source: True):
    completed, unresolved = set(), {}
    first = next(iter(manifests), None)
    for item, manifest in manifests.items():
        if manifest["version"] in CHECKPOINT_VERSIONS:
            restore_replay_checkpoint(manifest, item, first, unresolved, origins, checker)
        receipt = receipts.get(item)
        if receipt is not None and ((receipt["run_id"], receipt["attempt"]) != item[:2]
                                    or receipt["source"] != manifest["source"]):
            raise controller.EventError("Status receipt does not share its manifest producer")
        if receipt is None and item in unstarted:
            continue
        replay_manifest_plans(manifest, item, receipt, completed, unresolved, origins)
    if set(receipts) - set(manifests):
        raise controller.EventError("A status receipt lacks an authenticated manifest")
    return completed, unresolved


def restore_replay_checkpoint(manifest, item, first, unresolved, origins, checker):
    if item != first:
        raise controller.EventError("Status checkpoint must be the replay root")
    for plan, original, source, binding in checkpoint_entries(manifest, checker):
        remember_unresolved(unresolved, origins, plan, original, source, binding)


def remember_unresolved(unresolved, origins, plan, item, source, binding):
    unresolved.setdefault(plan.head, []).append(plan)
    if origins is not None:
        origins[plan.target_url] = (item, source, binding)


def replay_manifest_plans(manifest, item, receipt, completed, unresolved, origins):
    records = {} if receipt is None else receipt["outcomes"]
    expected = set()
    for record in manifest["plans"]:
        _, plan = read_plan(manifest, record)
        key = plan.target_url
        if key in expected:
            raise controller.EventError("Duplicate operation in status manifest")
        expected.add(key)
        outcome = records.get(key)
        if outcome is None or outcome == Disposition.QUARANTINED.value:
            remember_unresolved(unresolved, origins, plan, item, manifest["source"], record.get("positive"))
        elif outcome in SETTLED_OUTCOMES:
            completed.add(plan.intent_id)
        elif outcome != Disposition.NOT_SENT.value:
            raise controller.EventError("Unknown status receipt disposition")
    if receipt is not None and set(records) != expected:
        raise controller.EventError("Status receipt does not account for its whole manifest")


def stage_desired_manifest(api, repository, repository_id, run_id, attempt, source, activation, cursor, history,
                           *, checkpoint=None, checker=None):
    """Stage revocations and independent PR progress after establishing retained custody."""
    held = held_heads(checkpoint)
    observation = desired_status.observe(api, repository, repository_id, source, cursor=cursor, excluded_heads=held)
    if (observation["repository"], observation["repository_id"], observation["policy_source"]) != (
            repository, repository_id, source):
        raise controller.EventError("Desired-state observation does not match the protected writer")
    plans = stage_revocations(api, observation, (run_id, attempt), history, checkpoint)
    if checkpoint is not None and checker is not None:
        limit = min(BATCH_SIZE, MAX_CHECKPOINT_OPERATIONS - len(checkpoint)) - len(plans)
        plans.extend(stage_positive_operations(api, observation, (run_id, attempt), checker, history, limit))
    if controller.branch_sha(api, repository, "main") != source:
        raise controller.EventError("Protected policy changed during desired-state staging")
    manifest = make_document(MANIFEST, repository, repository_id, run_id, attempt, source,
                             cursor=0, consumed=[], plans=plans, activation_run_id=activation, selection_cursor=cursor)
    manifest["version"] = 2
    if checkpoint is not None:
        manifest.update(version=4 if checker is not None else 3, checkpoint=checkpoint)
    return manifest, desired_status.cursor_record(observation, run_id, attempt)


def stage_revocations(api, observation, current, history, checkpoint):
    repository, source = observation["repository"], observation["policy_source"]
    stale = {row["head"]: row["description"] for row in observation["stale_successes"]}
    heads = {}
    for row in observation["selected"]:
        if row["head"] in stale:
            heads.setdefault(row["head"], row["number"])
    plans = []
    for head, pull in heads.items():
        if len(plans) == BATCH_SIZE or checkpoint is not None and len(checkpoint) + len(plans) == MAX_CHECKPOINT_OPERATIONS:
            break
        operation = revocation_identity(api, repository, source, head, stale[head], history)
        if operation is not None:
            previous, identifier = operation
            plan = StatusPlan(repository, head, previous, *current, identifier, "pending", REVALIDATION_PENDING)
            plans.append({"desired": pull, "write": asdict(plan)})
    return plans


def revocation_identity(api, repository, source, head, stale_description, history):
    completed, unresolved = history
    try:
        statuses = status_history(api, repository, head)
        current = current_context(statuses)
        if current is None or current["state"] != "success" or current.get("description") != stale_description:
            return None
        previous = controller.number(current["id"])
        identifier = desired_operation_id(source, head, previous)
        if identifier in completed or not prior_operations_settled(statuses, unresolved.get(head, ())):
            return None
        return previous, identifier
    except positive_proof.EVIDENCE_ERRORS:
        return None


def stage_positive_operations(api, observation, current, checker, history, limit):
    if limit <= 0:
        return []
    stale = {row["head"] for row in observation["stale_successes"]}
    selected = [row for row in observation["selected"] if row["outcome"] == "request-proof" and row["head"] not in stale]
    if not selected:
        return []
    repository, repository_id, source = (observation[key] for key in ("repository", "repository_id", "policy_source"))
    try:
        evidence = positive_proof.select_committed(api, repository, repository_id,
                                                   {**observation, "selected": selected}, current, source, checker)
    except positive_proof.EVIDENCE_ERRORS:
        # A failed positive-evidence read must not strand unrelated revocations.
        return []
    result = []
    for proof in evidence:
        record = stage_positive_record(api, repository, source, current, history, proof)
        if record is None:
            continue
        result.append(record)
        if len(result) == limit:
            break
    return result


def stage_positive_record(api, repository, source, current, history, proof):
    completed, unresolved = history
    snapshot, marker = proof["snapshot"], proof["evidence_marker"]
    head, pull = snapshot["head"], snapshot["pull_number"]
    try:
        statuses = status_history(api, repository, head)
        prior = current_context(statuses)
        if prior is not None and prior["state"] == "success":
            # An existing success stays unchanged or takes the revocation path.
            return None
        if not prior_operations_settled(statuses, unresolved.get(head, ())):
            return None
        previous = previous_status(statuses)
    except positive_proof.EVIDENCE_ERRORS:
        return None
    binding = {"pull": pull, "artifact": proof["locator"], "digest": positive_proof.proof_digest(proof)}
    identifier = positive_operation_id(source, head, previous, marker, binding, current[0])
    if identifier in completed:
        return None
    plan = StatusPlan(repository, head, previous, *current, identifier, "success", marker)
    return {"desired": pull, "positive": binding, "write": asdict(plan)}


def prior_operations_settled(statuses, pending):
    return all(reconcile(old, statuses, write_may_have_started=True) is Disposition.APPLIED for old in pending)


def desired_status_still_stale(api, plan, repository_id, source, pull):
    observation = desired_status.observe(api, plan.repository, repository_id, source, cursor=pull - 1, limit=1)
    if not any(row["number"] == pull and row["head"] == plan.head for row in observation["selected"]):
        return False
    current = current_context(status_history(api, plan.repository, plan.head))
    return (current is not None and current["id"] == plan.expected_status_id and current["state"] == "success"
            and any(row["head"] == plan.head and row["description"] == current["description"]
                    for row in observation["stale_successes"]))


def apply_desired_manifest(api, manifest, manifest_locator, unresolved, checker):
    if manifest["version"] not in CHECKPOINT_VERSIONS or len(manifest["plans"]) > BATCH_SIZE:
        raise controller.EventError("Apply requires a scheduled desired-state manifest")
    repository_id, source = manifest["repository_id"], manifest["source"]
    records = [read_plan(manifest, record) for record in manifest["plans"]]
    if len({plan.head for _, plan in records}) != len(records):
        raise controller.EventError("Status manifest repeats a commit")
    outcomes = {}
    for (pull, plan), record in zip(records, manifest["plans"], strict=True):
        pending = unresolved.get(plan.head, ())
        if pending:
            try:
                settled = prior_operations_settled(status_history(api, plan.repository, plan.head), pending)
            except positive_proof.EVIDENCE_ERRORS:
                settled = False
            if not settled:
                outcomes[plan.target_url] = Disposition.NOT_SENT.value
                continue

        def authorized(current, record=record, pull=pull):
            if current.state == "success":
                return positive_status_still_authorized(api, current, repository_id, source, checker, record["positive"])
            return desired_status_still_stale(api, current, repository_id, source, pull)

        result = write_planned_status(api, plan, write_may_have_started=False, still_authorized=authorized)
        outcomes[plan.target_url] = result.value
    return make_document(RECEIPT, manifest["repository"], repository_id, manifest["run_id"], manifest["attempt"],
                         source, manifest=list(manifest_locator), outcomes=outcomes)


def positive_status_still_authorized(api, plan, repository_id, source, checker, binding):
    try:
        evidence = positive_proof.reread_selected(api, plan.repository, repository_id,
                                                  (plan.publisher_run, plan.publisher_attempt), source, checker,
                                                  locator(binding["artifact"]), binding["pull"], plan.head)
        return (evidence["evidence_marker"] == plan.description
                and positive_proof.proof_digest(evidence) == binding["digest"]
                and previous_status(status_history(api, plan.repository, plan.head)) == plan.expected_status_id)
    except positive_proof.EVIDENCE_ERRORS:
        return False


def protected_environment(*, read_only=False):
    repository = os.environ["GITHUB_REPOSITORY"]
    repository_id = controller.number(int(os.environ["GITHUB_REPOSITORY_ID"]))
    client = ReadOnlyGitHub if read_only else controller.GitHub
    api = client(os.environ["GH_TOKEN"])
    controller.live_repository(api, repository, repository_id)
    source = controller.branch_sha(api, repository, "main")
    checker = artifacts.source_checker(Path(__file__).resolve().parents[1], source)
    return api, repository, repository_id, source, checker


def write_document(root, document):
    contents = (encode(document) + "\n").encode()
    limits = {MANIFEST: MAX_CHECKPOINT_SIZE, BACKUP: MAX_CHECKPOINT_SIZE + 1024, RECEIPT: MAX_JOURNAL_SIZE}
    if len(contents) > limits[document["kind"]]:
        raise controller.EventError("Status journal exceeded its safety bound")
    with (root / filename(document["kind"])).open("xb") as stream:
        stream.write(contents)


def apply_was_skipped(api, repository, item):
    """Recover an uploaded plan only when GitHub proves its apply step never ran."""
    try:
        return skipped_writer_step(api, repository, item)
    except (OSError, KeyError, TypeError, ValueError):
        # An unavailable or incomplete job inventory gives no proof that the
        # writer did not run. Keep only that manifest's commit quarantined.
        return False


def skipped_writer_step(api, repository, item):
    run_id, attempt, _ = item
    root = f"/repos/{repository}/actions/runs/{run_id}/attempts/{attempt}"
    run = api.request(root)
    if run["status"] != "completed":
        return False
    response = api.request(f"{root}/jobs?per_page=100&page=1")
    jobs = response["jobs"]
    if not isinstance(jobs, list) or len(jobs) != response["total_count"] or len(jobs) > 100:
        return False
    writers = [job for job in jobs if job["name"] == WRITER_JOB]
    if len(writers) != 1 or writers[0]["status"] != "completed":
        return False
    steps = writers[0]["steps"]
    if not isinstance(steps, list):
        return False
    apply = [step for step in steps if step["name"] == APPLY_STEP]
    return (len(apply) == 1 and apply[0]["status"] == "completed"
            and apply[0]["conclusion"] == "skipped" and "started_at" in apply[0]
            and apply[0]["started_at"] is None)


def journal_readers():
    return custody.JournalReaders(
        read_journal=read_journal, names=artifact_name, never_applied=apply_was_skipped,
        writer_committed=writer_committed, seed_committed=seed_committed,
        read_backup=read_backup, backup_committed=backup_committed,
    )


def require_head_custody(api, snapshot, root):
    source = snapshot["policy_source"]
    checker = artifacts.source_checker(root, source)
    document = ownership.protected_workflow(source, root)
    writer, _ = ownership.scheduled_job(document)
    if ownership.workflow_activation(document, writer) == "":
        ownership.verify_seed_workflow(document)
        return
    activation = ownership.activation_number(ownership.verify_workflow(document))
    _, manifests, receipts, unstarted = custody.retained(
        api, snapshot["repository"], snapshot["repository_id"], None, activation, source, checker, journal_readers(),
    )
    _, unresolved = replay_history(manifests, receipts, unstarted, checker=checker)
    if snapshot["head"] in unresolved:
        raise controller.EventError("Protected status journal holds this commit")


def scheduled_writer(api, repository, repository_id, current, source, checker):
    if os.environ.get("GITHUB_EVENT_NAME") != "schedule":
        raise controller.EventError("Desired-state writer requires the protected scheduled job")
    activation = ownership.activation_number(os.environ.get(ownership.ACTIVATION_ENV))
    cursor, manifests, receipts, unstarted = custody.retained(
        api, repository, repository_id, current, activation, source, checker, journal_readers(),
    )
    origins = {}
    history = replay_history(manifests, receipts, unstarted, origins=origins, checker=checker)
    checkpoint = compact_operations(api, repository, history[1], origins)
    return activation, cursor, history, checkpoint


def held_heads(checkpoint):
    return frozenset(row[2] for row in checkpoint or ())


def compact_operations(api, repository, unresolved, origins):
    """Carry uncertain operations until authenticated status history confirms them."""
    checkpoint = []
    ordered = list(unresolved)
    probe = frozenset(ordered[:BATCH_SIZE])
    # Retain the order in the durable checkpoint. Probed heads move to the tail
    # so a later attempt can handle another bounded group without losing custody.
    for head in ordered[BATCH_SIZE:] + ordered[:BATCH_SIZE]:
        statuses = retained_status_history(api, repository, head) if head in probe else []
        for plan in sorted(unresolved[head], key=lambda record: record.target_url):
            if operation_confirmed(plan, statuses):
                continue
            item, source, binding = origins[plan.target_url]
            row = [list(item), source, head, plan.expected_status_id]
            if binding is not None:
                row.extend((plan.description, binding))
            checkpoint.append(row)
    if len(checkpoint) > MAX_CHECKPOINT_OPERATIONS:
        raise controller.EventError("Status checkpoint exceeded its operation bound")
    return checkpoint


def retained_status_history(api, repository, head):
    try:
        return status_history(api, repository, head)
    except positive_proof.EVIDENCE_ERRORS:
        # An unavailable history cannot release a retained operation.
        return []


def operation_confirmed(plan, statuses):
    try:
        return reconcile(plan, statuses, write_may_have_started=True) is Disposition.APPLIED
    except positive_proof.EVIDENCE_ERRORS:
        # Preserve this operation while the rest of the journal advances.
        return False


def writer_job(api, repository, source, run_id, attempt):
    endpoint = f"/repos/{repository}/actions/runs/{run_id}/attempts/{attempt}/jobs?per_page=100&page=1"
    response = api.request(endpoint)
    jobs, total = response["jobs"], response["total_count"]
    if not isinstance(jobs, list) or type(total) is not int or total != len(jobs) or not 1 <= total <= 100:
        raise controller.EventError("Protected scheduled writer job inventory is incomplete")
    writer = ownership.named_job(jobs, WRITER_JOB)
    if (writer["head_sha"] != source or controller.number(writer["run_id"]) != run_id
            or controller.number(writer["run_attempt"]) != attempt):
        raise controller.EventError("Protected scheduled writer job does not match its attempt")
    return writer


def successful_steps(writer, *names):
    steps = (ownership.step_named(writer, name) for name in names)
    return all((step["status"], step["conclusion"]) == ("completed", "success") for step in steps)


def writer_committed(api, repository, item, source):
    writer = writer_job(api, repository, source, *item)
    return writer["status"] == "completed" and successful_steps(
        writer, STAGE_STEP, ownership.MANIFEST_STEP, ownership.CURSOR_STEP, ownership.BACKUP_STEP,
        APPLY_STEP, ownership.RECEIPT_STEP,
    )


def backup_committed(api, repository, item, source):
    writer = writer_job(api, repository, source, *item)
    return successful_steps(writer, ownership.MANIFEST_STEP, ownership.COPY_STEP, ownership.BACKUP_STEP)


def seed_committed(api, repository, item, source):
    checkout = Path(__file__).resolve().parents[1]
    ownership.verify_seed_workflow(ownership.protected_workflow(source, checkout))
    writer = writer_job(api, repository, source, *item)
    apply = ownership.step_named(writer, APPLY_STEP)
    # GitHub can timestamp the decision to skip a step. This seed's immutable
    # workflow has already proved that its writer has read-only permissions.
    started = apply["started_at"]
    if started is not None:
        if started != apply.get("completed_at"):
            return False
        producer_inventory.read_time(started)
    return (writer["status"] == "completed" and successful_steps(
                writer, ownership.SEED_STEP, ownership.MANIFEST_STEP, ownership.CURSOR_STEP,
                ownership.COPY_STEP, ownership.BACKUP_STEP)
            and (apply["status"], apply["conclusion"]) == ("completed", "skipped"))


def require_live_writer_step(api, repository, source, run_id, attempt, step_name):
    writer = writer_job(api, repository, source, run_id, attempt)
    if writer["status"] != "in_progress" or ownership.step_named(writer, step_name)["status"] != "in_progress":
        raise controller.EventError("Protected scheduled writer step is not active")
    if step_name in (ownership.COPY_STEP, APPLY_STEP):
        required = (ownership.MANIFEST_STEP, ownership.CURSOR_STEP)
        if step_name == APPLY_STEP:
            required += (STAGE_STEP, ownership.BACKUP_STEP)
        if not successful_steps(writer, *required):
            raise controller.EventError("Protected status writer did not retain the inputs for its active step")


def copy_manifest(api, repository, repository_id, run_id, attempt, source, checker, root, artifact_id):
    if os.environ.get("GITHUB_EVENT_NAME") != "schedule" or attempt != 1:
        raise controller.EventError("Status recovery copy requires a first protected scheduled attempt")
    checkout = Path(__file__).resolve().parents[1]
    writer, _ = ownership.scheduled_job(ownership.protected_workflow(source, checkout))
    ownership.verify_journal_steps(writer)
    require_live_writer_step(api, repository, source, run_id, attempt, ownership.COPY_STEP)
    item = (run_id, attempt, controller.number(artifact_id))
    manifest = read_journal(api, repository, repository_id, item, MANIFEST, checker)
    if manifest["source"] != source:
        raise controller.EventError("Protected source changed before copying the status manifest")
    write_document(root, {"version": 1, "kind": BACKUP, "manifest": manifest, "original": list(item)})


def stage_seed(api, repository, repository_id, run_id, attempt, source, checker, root):
    checkout = Path(__file__).resolve().parents[1]
    ownership.verify_seed_workflow(ownership.protected_workflow(source, checkout))
    if os.environ.get("GITHUB_EVENT_NAME") != "schedule" or attempt != 1:
        raise controller.EventError("Status seed requires a first protected scheduled attempt")
    workflow_id = producer_inventory.workflow_identity(api, repository)
    workflow = {"id": workflow_id, "name": artifacts.WORKFLOW_NAME, "path": artifacts.WORKFLOW}
    active = custody.protected_attempt(api, repository, repository_id, workflow, (run_id, attempt), checker)
    if active["status"] != "in_progress" or active["head_sha"] != source:
        raise controller.EventError("Status seed is not the current running protected schedule")
    require_live_writer_step(api, repository, source, run_id, attempt, ownership.SEED_STEP)
    if controller.branch_sha(api, repository, "main") != source:
        raise controller.EventError("Protected policy changed during status seed staging")
    manifest = make_document(MANIFEST, repository, repository_id, run_id, attempt, source, cursor=0,
                             consumed=[], plans=[], activation_run_id=run_id, selection_cursor=0, checkpoint=[])
    manifest["version"] = 4
    progress = desired_status.cursor_record({
        "repository": repository, "repository_id": repository_id, "policy_source": source, "next_pr": 0,
    }, run_id, attempt)
    write_cursor(root, progress)
    write_document(root, manifest)


def write_cursor(root, progress):
    with (root / desired_status.CURSOR_FILE).open("x", encoding="utf-8") as stream:
        stream.write(encode(progress) + "\n")


def stage_or_apply_scheduled(args, api, repository, repository_id, run_id, attempt, source, checker, root):
    if args.command == "apply-desired":
        ownership.require_ownership(source, Path(__file__).resolve().parents[1])
    activation, cursor, history, checkpoint = scheduled_writer(api, repository, repository_id, (run_id, attempt), source, checker)
    step = STAGE_STEP if args.command == "plan-desired" else APPLY_STEP
    require_live_writer_step(api, repository, source, run_id, attempt, step)
    if args.command == "plan-desired":
        document, progress = stage_desired_manifest(api, repository, repository_id, run_id, attempt, source,
                                                    activation, cursor, history, checkpoint=checkpoint, checker=checker)
        write_cursor(root, progress)
    else:
        item = (run_id, attempt, controller.number(args.manifest_artifact_id))
        manifest = read_journal(api, repository, repository_id, item, MANIFEST, checker)
        if (manifest["version"] not in CHECKPOINT_VERSIONS or manifest["source"] != source
                or manifest["activation_run_id"] != activation or manifest["selection_cursor"] != cursor
                or manifest["checkpoint"] != checkpoint):
            raise controller.EventError("Scheduled status manifest does not match retained writer custody")
        if (root / filename(RECEIPT)).exists():
            raise controller.EventError("This runner has already produced the status receipt")
        (root / "reuse-status-drain-started").touch(exist_ok=False)
        document = apply_desired_manifest(api, manifest, item, history[1], checker)
    write_document(root, document)


def select_positive(api, repository, repository_id, current, source, checker):
    """Run read-only proof selection from the authenticated scheduler position."""
    ownership.require_proof_producer(source, Path(__file__).resolve().parents[1])
    _, cursor, _, checkpoint = scheduled_writer(api, repository, repository_id, current, source, checker)
    observation = desired_status.observe(api, repository, repository_id, source, cursor=cursor,
                                        excluded_heads=held_heads(checkpoint))
    proofs = positive_proof.select_committed(api, repository, repository_id, observation, current, source, checker)
    return {"version": 1, "repository": repository, "repository_id": repository_id, "source": source,
            "run_id": current[0], "attempt": current[1], "proofs": proofs}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("seed-desired", help="Stage an empty read-only journal seed for a protected rehearsal")
    commands.add_parser("plan-desired", help="Stage desired-state revocations and separate PR progress")
    commands.add_parser("select-positive", help="Verify already committed read-only positive status proof")
    commands.add_parser("prepare-positive-proof", help="Analyze the next scheduled proof batch read-only")
    commands.add_parser("commit-positive-proof", help="Commit read-only analysis and suppression evidence for upload")
    apply_desired = commands.add_parser("apply-desired", help="Apply an authenticated scheduled status manifest")
    apply_desired.add_argument("--manifest-artifact-id", required=True, type=int)
    copy_desired = commands.add_parser("copy-desired", help="Retain a recovery copy of the authenticated manifest")
    copy_desired.add_argument("--manifest-artifact-id", required=True, type=int)
    discover = commands.add_parser("discover", help="Read a closed window of protected workflow runs")
    discover.add_argument("--from", dest="start", required=True, help="First UTC second, inclusive")
    discover.add_argument("--through", required=True, help="Last UTC second, inclusive")
    discover.add_argument("--cursor", help="Resume object returned by the previous read")
    discover.add_argument("--request-limit", type=int, default=producer_inventory.DEFAULT_RUN_REQUEST_LIMIT,
                          help="Maximum workflow-run list requests for this read")
    inspect = commands.add_parser("inspect-attempt", help="Authenticate visible artifacts of one producer attempt")
    inspect.add_argument("--run-id", type=int, required=True)
    inspect.add_argument("--attempt", type=int, required=True)
    args = parser.parse_args(argv)
    try:
        run_command(args)
    except (OSError, KeyError, TypeError, ValueError, subprocess.CalledProcessError) as error:
        print(f"Protected reuse status drain failed: {error}", file=sys.stderr)
        return 2
    return 0


def run_command(args):
    if args.command == "discover":
        print(encode(discover_runs(args)))
        return
    environment = protected_environment(read_only=args.command != "apply-desired")
    api, repository, repository_id, source, checker = environment
    if args.command == "inspect-attempt":
        print(encode(inspect_attempt(api, repository, repository_id, args.run_id, args.attempt, checker)))
        return
    root = Path(os.environ["RUNNER_TEMP"]).resolve(strict=True)
    run_id = controller.number(int(os.environ["GITHUB_RUN_ID"]))
    attempt = controller.number(int(os.environ["GITHUB_RUN_ATTEMPT"]))
    if args.command == "copy-desired":
        copy_manifest(api, repository, repository_id, run_id, attempt, source, checker, root, args.manifest_artifact_id)
    elif args.command == "seed-desired":
        stage_seed(api, repository, repository_id, run_id, attempt, source, checker, root)
    elif args.command in ("prepare-positive-proof", "commit-positive-proof"):
        run_proof_producer(args.command, environment, (run_id, attempt), root)
    elif args.command == "select-positive":
        print_selected_positive(environment, (run_id, attempt))
    else:
        stage_or_apply_scheduled(args, api, repository, repository_id, run_id, attempt, source, checker, root)


def discover_runs(args):
    cursor = None if args.cursor is None else json.loads(args.cursor, object_pairs_hook=policy.unique_object)
    if args.cursor is not None and not isinstance(cursor, dict):
        raise controller.EventError("Malformed reuse run cursor")
    return producer_inventory.discover(
        controller.GitHub(os.environ["GH_TOKEN"]), os.environ["GITHUB_REPOSITORY"],
        int(os.environ["GITHUB_REPOSITORY_ID"]), args.start, args.through,
        cursor=cursor, request_limit=args.request_limit,
    )


def run_proof_producer(command, environment, current, root):
    api, repository, repository_id, source, checker = environment
    if os.environ.get("GITHUB_EVENT_NAME") != "schedule" or current[1] != 1:
        raise controller.EventError("Positive proofs require a first protected scheduled attempt")
    checkout = Path(__file__).resolve().parents[1]
    ownership.require_proof_producer(source, checkout)
    if command == "prepare-positive-proof":
        _, cursor, _, checkpoint = scheduled_writer(api, repository, repository_id, current, source, checker)
        proof_producer.prepare(api, repository, repository_id, source, current, cursor, checkout, root,
                               excluded_heads=held_heads(checkpoint))
    else:
        proof_producer.commit(api, repository, repository_id, source, current, root)


def print_selected_positive(environment, current):
    api, repository, repository_id, source, checker = environment
    encoded = encode(select_positive(api, repository, repository_id, current, source, checker))
    if len(encoded.encode("utf-8")) > positive_proof.MAX_PROOF_SIZE:
        raise controller.EventError("Selected positive status proof exceeds its bound")
    print(encoded)


if __name__ == "__main__":
    sys.exit(main())
