"""Establish a retained journal for the protected desired-state writer."""

from collections.abc import Callable
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_artifacts as artifacts
import reuse_status_inventory as inventory
import reuse_status_reconcile as desired


MAX_ATTEMPTS = 32


@dataclass(frozen=True)
class JournalReaders:
    """Protected evidence operations supplied by the status drain."""

    read_journal: Callable
    names: Callable
    never_applied: Callable
    writer_committed: Callable
    seed_committed: Callable
    read_backup: Callable
    backup_committed: Callable


def protected_attempt(api, repository, repository_id, workflow, item, checker):
    run_id, attempt = item
    path = f"/repos/{repository}/actions/runs/{run_id}/attempts/{attempt}"
    run = api.request(path)
    artifacts.validate_run(run, workflow, run_id, attempt, repository_id)
    if (run["event"] != "schedule" or run["head_branch"] != "main"
            or controller.number(run["head_repository"]["id"]) != repository_id
            or not checker(policy.immutable_sha(run["head_sha"]))):
        raise controller.EventError("Status writer attempt is not an authenticated protected schedule")
    return run


def discovery(api, repository, repository_id, start, through, workflow_id):
    snapshot = inventory.discover(api, repository, repository_id, start, through, scheduled_only=True)
    if (not snapshot["complete"] or snapshot["workflow_id"] != workflow_id
            or snapshot["scanned_from"] != start or snapshot["scanned_through"] != through):
        raise controller.EventError("Protected writer schedule inventory is incomplete")
    return {row["run_id"]: row for row in snapshot["runs"]}


def prior_attempts(rows, origin, current, start):
    listed_origin = rows.get(origin["id"])
    if start == origin["created_at"] and (listed_origin is None
            or (listed_origin["run_number"], listed_origin["created_at"]) != (
                origin["run_number"], origin["created_at"])):
        raise controller.EventError("Writer inventory does not contain its activation")
    if any(row["run_number"] < origin["run_number"] for row in rows.values()):
        raise controller.EventError("Writer inventory contains an earlier schedule than the activation")
    if current is not None:
        run_id, attempt = current
        if run_id not in rows or rows[run_id]["latest_attempt"] != attempt:
            raise controller.EventError("Writer inventory does not contain its current attempt")
        if any(row["run_number"] > rows[run_id]["run_number"] for row in rows.values()):
            raise controller.EventError("Current writer has been superseded by a newer schedule")
    return ((row["run_id"], number) for row in sorted(rows.values(), key=lambda item: item["run_number"], reverse=True)
            for number in range(row["latest_attempt"], 0, -1) if (row["run_id"], number) != current)


def retained_manifest(api, repository, repository_id, item, source, manifest_id, backup_id, checker,
                      read_journal, read_backup, backup_committed):
    if manifest_id is not None:
        locator = (*item, manifest_id)
        return locator, read_journal(api, repository, repository_id, locator, "manifest", checker)
    if backup_id is not None:
        if not backup_committed(api, repository, item, source):
            raise controller.EventError("Protected recovery copy lacks its committed writer step")
        return read_backup(api, repository, repository_id, (*item, backup_id), checker)
    return None, None


def validate_listed_attempt(producer, row, attempt):
    if (controller.number(producer["run_number"]) != row["run_number"] or producer["head_sha"] != row["head_sha"]
            or attempt == row["latest_attempt"]
            and (producer["status"], producer["conclusion"]) != (row["status"], row["conclusion"])):
        raise controller.EventError("Scheduled status writer moved from its listed identity")


def validate_activation_manifest(manifest, item, activation, receipt_id):
    if manifest["version"] not in (2, 3, 4) or manifest["activation_run_id"] != activation:
        raise controller.EventError("Status journal belongs to a different scheduler activation")
    if item == (activation, 1) and (receipt_id is not None or manifest["selection_cursor"] != 0
                                  or manifest["plans"] or manifest.get("checkpoint") != []):
        raise controller.EventError("Protected read-only seed journal must be empty")


def terminal_receipt(api, repository, repository_id, item, source, locator, receipt_id, cursor_id, checker, readers):
    receipt = readers.read_journal(api, repository, repository_id, (*item, receipt_id), "receipt", checker)
    if tuple(receipt["manifest"]) != locator:
        raise controller.EventError("Retained status receipt references a different manifest")
    if cursor_id is None or not readers.writer_committed(api, repository, item, source):
        raise controller.EventError("Retained status receipt lacks its terminal writer or cursor")
    next_pr = desired.read_pr_cursor(api, repository, repository_id, (*item, cursor_id),
                                     checker, writer_committed=True)
    return receipt, next_pr


def read_prior(api, repository, repository_id, workflow, item, row, checker, activation, readers):
    run_id, attempt = item
    producer = protected_attempt(api, repository, repository_id, workflow, item, checker)
    validate_listed_attempt(producer, row, attempt)
    expected = {kind: readers.names(kind, run_id, attempt) for kind in ("manifest", "backup", "receipt")}
    expected["cursor"] = desired.cursor_artifact_name(run_id, attempt)
    names = set(expected.values())
    located = artifacts.attempt_artifacts(api, repository, run_id, names, skip_expired=True)
    manifest_id, backup_id, receipt_id, cursor_id = (
        located.get(expected[kind]) for kind in ("manifest", "backup", "receipt", "cursor")
    )
    source = producer["head_sha"]
    locator, manifest = retained_manifest(api, repository, repository_id, item, source, manifest_id,
                                          backup_id, checker, readers.read_journal, readers.read_backup,
                                          readers.backup_committed)
    if receipt_id is None and (producer["status"] != "completed"
                               or producer["conclusion"] not in ("success", *controller.CI_BLOCKED)):
        raise controller.EventError("Another protected scheduler attempt lacks a terminal writer outcome")
    if manifest is None:
        if receipt_id is not None or not readers.never_applied(api, repository, (*item, 0)):
            raise controller.EventError("Previously activated scheduler lacks its protected status manifest and recovery copy")
        result = (None, None, None, False, None)
    else:
        validate_activation_manifest(manifest, item, activation, receipt_id)
        if receipt_id is None:
            result = (locator, manifest, None, readers.never_applied(api, repository, locator), None)
        else:
            receipt, next_pr = terminal_receipt(
                api, repository, repository_id, item, source, locator, receipt_id, cursor_id, checker, readers)
            result = (locator, manifest, receipt, False, next_pr)
    if (artifacts.attempt_artifacts(api, repository, run_id, names, skip_expired=True) != located
            or protected_attempt(api, repository, repository_id, workflow, item, checker) != producer):
        raise controller.EventError("Protected writer evidence moved during journal reconstruction")
    return result


def checkpoint_suffix(items, rows, observed, read_attempt):
    suffix = []
    for item in items:
        if item not in observed:
            if len(observed) == MAX_ATTEMPTS:
                raise controller.EventError("Protected writer journal requires compaction before another batch")
            observed[item] = read_attempt(item, rows[item[0]])
        outcome = observed[item]
        suffix.append(outcome)
        manifest = outcome[1]
        if manifest is not None and manifest["version"] in (3, 4):
            return suffix, True
    return suffix, False


def find_suffix(api, repository, repository_id, origin, active, current, through, workflow_id, read_attempt):
    """Find the newest retained checkpoint and a complete uncompacted suffix."""
    activation = inventory.read_time(origin["created_at"])
    end = inventory.read_time(through)
    if activation > end:
        raise controller.EventError("Writer activation is outside the closed schedule window")
    lookback = timedelta(days=1)
    if active is not None:
        lookback = max(lookback, end - inventory.read_time(active["created_at"]))
    observed, prior_rows = {}, {}
    while True:
        start = inventory.utc_stamp(end - min(lookback, end - activation))
        rows = discovery(api, repository, repository_id, start, through, workflow_id)
        if any(rows.get(run_id) != row for run_id, row in prior_rows.items()):
            raise controller.EventError("Protected writer schedule changed while locating its checkpoint")
        items = prior_attempts(rows, origin, current, start)
        suffix, checkpoint_found = checkpoint_suffix(items, rows, observed, read_attempt)
        if checkpoint_found or start == origin["created_at"]:
            return start, rows, list(reversed(suffix))
        prior_rows = rows
        lookback *= 2


def active_writer(api, repository, repository_id, workflow, current, source, checker):
    active = protected_attempt(api, repository, repository_id, workflow, current, checker)
    if active["status"] != "in_progress" or active["head_sha"] != source:
        raise controller.EventError("Current status writer is not the active protected scheduler")
    if current[1] != 1:
        raise controller.EventError("A rerun cannot advance the protected status journal")
    return active


def require_latest_schedule(api, repository, repository_id, workflow_id, rows, start, through):
    # The closed inventory excludes the current second. A later attempt must
    # hold admission even if it was too recent to appear in that inventory.
    path = f"/repos/{repository}/" + "/".join(controller.REUSE_RUNS_ENDPOINT)
    response = api.request(f"{path}?event=schedule&per_page=1&page=1")
    total, runs = response["total_count"], response["workflow_runs"]
    if type(total) is not int or total < 1 or not isinstance(runs, list) or len(runs) != 1:
        raise controller.EventError("Latest protected schedule is unavailable")
    identity = {"repository": repository, "repository_id": repository_id,
                "workflow_id": workflow_id, "event": "schedule"}
    latest = inventory.observed_run(runs[0], identity, inventory.read_time(start), inventory.read_time(through))
    if latest != max(rows.values(), key=lambda row: row["run_number"]):
        raise controller.EventError("Latest protected schedule does not match the reconstructed journal")


def retained(api, repository, repository_id, current, activation, source, checker, readers, *, through=None):
    """Resolve the retained checkpoint and later attempts, excluding only the current writer."""
    activation = controller.number(activation)
    workflow_id = inventory.workflow_identity(api, repository)
    workflow = {"id": workflow_id, "name": artifacts.WORKFLOW_NAME, "path": artifacts.WORKFLOW}
    seed = (activation, 1)
    origin = protected_attempt(api, repository, repository_id, workflow, seed, checker)
    if origin["status"] != "completed" or not readers.seed_committed(api, repository, seed, origin["head_sha"]):
        raise controller.EventError("Pinned activation lacks a completed read-only writer seed")
    active = None
    if current is not None:
        current = tuple(map(controller.number, current))
        active = active_writer(api, repository, repository_id, workflow, current, source, checker)
    if through is None:
        now = datetime.now(timezone.utc).replace(tzinfo=None, microsecond=0)
        through = inventory.utc_stamp(now - inventory.SECOND)

    def read_attempt(item, row):
        return read_prior(api, repository, repository_id, workflow, item, row, checker, activation, readers)

    scanned_from, rows, attempts = find_suffix(
        api, repository, repository_id, origin, active, current, through, workflow_id, read_attempt)
    result = replay_attempts(attempts)
    if discovery(api, repository, repository_id, scanned_from, through, workflow_id) != rows:
        raise controller.EventError("Protected writer schedule inventory moved during journal reconstruction")
    if current is None:
        require_latest_schedule(api, repository, repository_id, workflow_id, rows, scanned_from, through)
    else:
        latest = rows[current[0]]
        if (latest["run_number"], latest["head_sha"], latest["status"]) != (
                active["run_number"], active["head_sha"], active["status"]):
            raise controller.EventError("Current writer attempt moved from the schedule listing")
        if protected_attempt(api, repository, repository_id, workflow, current, checker) != active:
            raise controller.EventError("Current writer attempt moved during journal reconstruction")
    return result


def replay_attempts(attempts):
    if not attempts:
        raise controller.EventError("Protected scheduler has no prior journal custody")
    manifests, receipts, unstarted = {}, {}, set()
    cursor = 0
    for locator, manifest, receipt, skipped, next_pr in attempts:
        if locator is None:
            continue
        if not manifests:
            cursor = manifest["selection_cursor"]
        elif manifest["selection_cursor"] != cursor:
            raise controller.EventError("Retained writer cursor disagrees with committed progress")
        manifests[locator] = manifest
        if receipt is not None:
            receipts[locator] = receipt
            cursor = next_pr
        elif skipped:
            unstarted.add(locator)
    if not manifests:
        raise controller.EventError("Previously activated scheduler has no retained status journal")
    return cursor, manifests, receipts, unstarted
