"""Establish a retained journal for the protected desired-state writer."""

from datetime import datetime, timedelta, timezone

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_artifacts as artifacts
import reuse_status_inventory as inventory
import reuse_status_reconcile as desired


MAX_ATTEMPTS = 32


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
    run_id, attempt = current
    listed_origin = rows.get(origin["id"])
    if (run_id not in rows or rows[run_id]["latest_attempt"] != attempt
            or start == origin["created_at"] and (listed_origin is None
                or (listed_origin["run_number"], listed_origin["created_at"]) != (
                    origin["run_number"], origin["created_at"]))):
        raise controller.EventError("Writer inventory does not contain its activation and current attempt")
    if any(row["run_number"] < origin["run_number"] for row in rows.values()):
        raise controller.EventError("Writer inventory contains an earlier schedule than the activation")
    if any(row["run_number"] > rows[run_id]["run_number"] for row in rows.values()):
        raise controller.EventError("Current writer has been superseded by a newer schedule")
    return ((row["run_id"], number) for row in sorted(rows.values(), key=lambda item: item["run_number"], reverse=True)
            for number in range(row["latest_attempt"], 0, -1) if (row["run_id"], number) != current)


def read_prior(api, repository, repository_id, workflow, item, row, checker, activation,
               read_journal, names, never_applied):
    run_id, attempt = item
    producer = protected_attempt(api, repository, repository_id, workflow, item, checker)
    if (controller.number(producer["run_number"]) != row["run_number"] or producer["head_sha"] != row["head_sha"]
            or attempt == row["latest_attempt"]
            and (producer["status"], producer["conclusion"]) != (row["status"], row["conclusion"])):
        raise controller.EventError("Scheduled status writer moved from its listed identity")
    if producer["status"] != "completed" or producer["conclusion"] not in ("success", *controller.CI_BLOCKED):
        raise controller.EventError("Another protected scheduler attempt lacks a terminal writer outcome")
    expected = {kind: names(kind, run_id, attempt) for kind in ("manifest", "receipt")}
    located = artifacts.attempt_artifacts(api, repository, run_id, set(expected.values()))
    manifest_id, receipt_id = (located.get(expected[kind]) for kind in ("manifest", "receipt"))
    if manifest_id is None:
        if receipt_id is not None or not never_applied(api, repository, (*item, 0)):
            raise controller.EventError("Previously activated scheduler lacks its protected status manifest")
        result = (producer, None, None, None, False)
    else:
        locator = (*item, manifest_id)
        manifest = read_journal(api, repository, repository_id, locator, "manifest", checker)
        if manifest["version"] not in (2, 3, 4) or manifest["activation_run_id"] != activation:
            raise controller.EventError("Status journal belongs to a different scheduler activation")
        receipt = None
        unstarted = False
        if receipt_id is not None:
            receipt = read_journal(api, repository, repository_id, (*item, receipt_id), "receipt", checker)
            if tuple(receipt["manifest"]) != locator:
                raise controller.EventError("Retained status receipt references a different manifest")
        else:
            unstarted = never_applied(api, repository, locator)
        result = (producer, locator, manifest, receipt, unstarted)
    if (artifacts.attempt_artifacts(api, repository, run_id, set(expected.values())) != located
            or protected_attempt(api, repository, repository_id, workflow, item, checker) != producer):
        raise controller.EventError("Protected writer evidence moved during journal reconstruction")
    return result


def find_suffix(api, repository, repository_id, origin, active, current, through, workflow_id, read_attempt):
    """Find the newest retained checkpoint and a complete uncompacted suffix."""
    activation = inventory.read_time(origin["created_at"])
    end = inventory.read_time(through)
    if activation > end:
        raise controller.EventError("Writer activation is outside the closed schedule window")
    lookback = max(timedelta(days=1), end - inventory.read_time(active["created_at"]))
    observed, prior_rows = {}, {}
    while True:
        start = inventory.utc_stamp(end - min(lookback, end - activation))
        rows = discovery(api, repository, repository_id, start, through, workflow_id)
        if any(rows.get(run_id) != row for run_id, row in prior_rows.items()):
            raise controller.EventError("Protected writer schedule changed while locating its checkpoint")
        suffix = []
        for item in prior_attempts(rows, origin, current, start):
            if item not in observed:
                if len(observed) == MAX_ATTEMPTS:
                    raise controller.EventError("Protected writer journal requires compaction before another batch")
                observed[item] = read_attempt(item, rows[item[0]])
            outcome = observed[item]
            suffix.append(outcome)
            _, _, manifest, _, _ = outcome
            if manifest is not None and manifest["version"] in (3, 4):
                return rows[item[0]]["created_at"], start, rows, list(reversed(suffix))
        if start == origin["created_at"]:
            return start, start, rows, list(reversed(suffix))
        prior_rows = rows
        lookback *= 2


def retained(api, repository, repository_id, current, activation, source, checker, *,
             read_journal, names, never_applied, through=None):
    """Resolve the retained checkpoint and every later scheduled attempt before writing."""
    activation = controller.number(activation)
    current = tuple(map(controller.number, current))
    workflow_id = inventory.workflow_identity(api, repository)
    workflow = {"id": workflow_id, "name": artifacts.WORKFLOW_NAME, "path": artifacts.WORKFLOW}
    origin = protected_attempt(api, repository, repository_id, workflow, (activation, 1), checker)
    active = protected_attempt(api, repository, repository_id, workflow, current, checker)
    if active["status"] != "in_progress" or active["head_sha"] != source:
        raise controller.EventError("Current status writer is not the active protected scheduler")
    if current[1] != 1:
        raise controller.EventError("A rerun cannot advance the protected status journal")
    if through is None:
        now = datetime.now(timezone.utc).replace(tzinfo=None, microsecond=0)
        through = inventory.utc_stamp(now - inventory.SECOND)
    def read_attempt(item, row):
        return read_prior(api, repository, repository_id, workflow, item, row, checker, activation,
                          read_journal, names, never_applied)

    start, scanned_from, rows, attempts = find_suffix(
        api, repository, repository_id, origin, active, current, through, workflow_id, read_attempt)
    latest = rows[current[0]]
    if (latest["run_number"], latest["head_sha"], latest["status"]) != (
            active["run_number"], active["head_sha"], active["status"]):
        raise controller.EventError("Current writer attempt moved from the schedule listing")
    if not attempts and current != (activation, 1):
        raise controller.EventError("Only the pinned first scheduler attempt may initialize an empty journal")
    manifests, receipts, unstarted = {}, {}, set()
    successful = False
    for producer, locator, manifest, receipt, skipped in attempts:
        successful |= producer["conclusion"] == "success"
        if locator is None:
            continue
        manifests[locator] = manifest
        if receipt is not None:
            receipts[locator] = receipt
        elif skipped:
            unstarted.add(locator)
    if attempts and not manifests:
        raise controller.EventError("Previously activated scheduler has no retained status journal")
    if successful:
        cursor = desired.choose_pr_cursor(api, repository, repository_id, current, start, through, checker)["next_pr"]
    elif manifests:
        cursor = list(manifests.values())[-1]["selection_cursor"]
    else:
        cursor = 0
    if (discovery(api, repository, repository_id, scanned_from, through, workflow_id) != rows
            or protected_attempt(api, repository, repository_id, workflow, current, checker) != active):
        raise controller.EventError("Protected writer schedule inventory moved during journal reconstruction")
    return cursor, manifests, receipts, unstarted
