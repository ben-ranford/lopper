"""Read protected workflow runs as leads for later artifact authentication."""

from datetime import datetime, timedelta, timezone
from urllib.parse import urlencode

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_artifacts as artifacts


PAGE_SIZE = 100
FILTER_CAP = 1000
DEFAULT_RUN_REQUEST_LIMIT = 64
MAX_RUN_REQUEST_LIMIT = 180
SECOND = timedelta(seconds=1)


def utc_stamp(value):
    return value.isoformat(timespec="seconds") + "Z"


def read_time(value):
    parsed = controller.producer_time(value)
    if utc_stamp(parsed) != value:
        raise controller.EventError("Expected a canonical UTC second")
    return parsed


def workflow_identity(api, repository):
    path = f"/repos/{repository}/actions/workflows/reuse-check.yml"
    workflow = api.request(path)
    workflow_id = controller.number(workflow["id"])
    if (workflow["path"] != artifacts.WORKFLOW or workflow["name"] != artifacts.WORKFLOW_NAME
            or workflow["url"] != f"https://api.github.com/repos/{repository}/actions/workflows/{workflow_id}"):
        raise controller.EventError("Protected reuse workflow identity changed")
    return workflow_id


def repository_identity(document):
    return (controller.number(document["id"]),
            controller.repository_name(document["full_name"]).casefold())


def observed_run(run, identity, start, through):
    repository = identity["repository"]
    run_id = controller.number(run["id"])
    attempt = controller.number(run["run_attempt"])
    run_number = controller.number(run["run_number"])
    created = read_time(run["created_at"])
    updated = read_time(run["updated_at"])
    started = run["run_started_at"]
    if (repository_identity(run["repository"]) != (identity["repository_id"], repository.casefold())
            or controller.number(run["workflow_id"]) != identity["workflow_id"]
            or run["path"] != artifacts.WORKFLOW or run["name"] != artifacts.WORKFLOW_NAME
            or run["url"] != f"https://api.github.com/repos/{repository}/actions/runs/{run_id}"):
        raise controller.EventError("Reuse run does not belong to the selected repository and workflow")
    if (not start <= created <= through or created > updated
            or (started is not None and not created <= read_time(started) <= updated)):
        raise controller.EventError("Reuse run timestamps are outside the selected window or attempt")
    for field in ("event", "status"):
        if not isinstance(run[field], str) or not run[field]:
            raise controller.EventError("Malformed reuse run event or status")
    if identity.get("event", run["event"]) != run["event"]:
        raise controller.EventError("Protected workflow run does not match its event filter")
    conclusion = run["conclusion"]
    if conclusion is not None and (not isinstance(conclusion, str) or not conclusion):
        raise controller.EventError("Malformed reuse run conclusion")
    head_repository_id, head_repository = repository_identity(run["head_repository"])
    return {
        "run_id": run_id, "run_number": run_number, "latest_attempt": attempt,
        "head_sha": policy.immutable_sha(run["head_sha"]), "head_repository_id": head_repository_id,
        "head_repository": head_repository, "event": run["event"], "status": run["status"],
        "conclusion": conclusion, "created_at": run["created_at"], "updated_at": run["updated_at"],
        "latest_attempt_started_at": started,
    }


def run_page(api, identity, start, through, page, expected_total=None):
    parameters = {
        "per_page": PAGE_SIZE, "page": page,
        "created": f"{utc_stamp(start)}..{utc_stamp(through)}",
    }
    if "event" in identity:
        parameters["event"] = identity["event"]
    query = urlencode(parameters)
    path = f"/repos/{identity['repository']}/" + "/".join(controller.REUSE_RUNS_ENDPOINT)
    response = api.request(f"{path}?{query}")
    total = response["total_count"]
    rows = response["workflow_runs"]
    if type(total) is not int or total < 0 or (expected_total is not None and total != expected_total):
        raise controller.EventError("Reuse run count is malformed or moved during pagination")
    expected_size = min(PAGE_SIZE, max(0, total - (page - 1) * PAGE_SIZE))
    if not isinstance(rows, list) or len(rows) != expected_size:
        raise controller.EventError("Reuse run pagination returned an incomplete page")
    return total, [observed_run(row, identity, start, through) for row in rows]


def unique_runs(rows):
    if len({row["run_id"] for row in rows}) != len(rows):
        raise controller.EventError("Reuse run inventory contains duplicate run IDs")
    if len({row["run_number"] for row in rows}) != len(rows):
        raise controller.EventError("Reuse run inventory contains duplicate workflow run numbers")
    return sorted(rows, key=lambda row: (row["created_at"], row["run_id"]))


def remaining_pages(api, identity, start, through, total, page_count, first):
    rows = list(first)
    for page in range(2, page_count + 1):
        _, batch = run_page(api, identity, start, through, page, total)
        rows.extend(batch)
    return unique_runs(rows)


def stable_window(api, identity, start, through, total, page_count, first):
    observed = remaining_pages(api, identity, start, through, total, page_count, first)
    _, confirmation = run_page(api, identity, start, through, 1, total)
    confirmed = remaining_pages(api, identity, start, through, total, page_count, confirmation)
    if confirmed != observed:
        raise controller.EventError("Reuse run metadata moved between inventory reads")
    return observed


def next_second(cursor, identity, start, through):
    if cursor is None:
        return start
    if (not isinstance(cursor, dict) or set(cursor) != {*identity, "next_from"}
            or any(type(cursor[field]) is not type(value) or cursor[field] != value
                   for field, value in identity.items())):
        raise controller.EventError("Reuse run cursor belongs to a different window or workflow")
    first = read_time(cursor["next_from"])
    if not start <= first <= through:
        raise controller.EventError("Reuse run cursor is outside its closed window")
    return first


def discover(api, repository, repository_id, start_stamp, through_stamp, *,
             cursor=None, request_limit=DEFAULT_RUN_REQUEST_LIMIT, scheduled_only=False):
    """Return a confirmed prefix and its next unprocessed second, never write authority.

    The GitHub list endpoint reports only the latest attempt. Attempt numbers from
    one through latest_attempt are leads for individual attempt and artifact reads.
    """
    start = read_time(start_stamp)
    through = read_time(through_stamp)
    if not start <= through < datetime.now(timezone.utc).replace(tzinfo=None, microsecond=0):
        raise controller.EventError("Reuse run window must be ordered and closed")
    if type(request_limit) is not int or not 2 <= request_limit <= MAX_RUN_REQUEST_LIMIT:
        raise controller.EventError("Invalid reuse run request limit")
    repository = controller.repository_name(repository)
    repository_id = controller.number(repository_id)
    repository = controller.live_repository(api, repository, repository_id)["full_name"]
    identity = {
        "version": 1, "repository": repository, "repository_id": repository_id,
        "workflow_id": workflow_identity(api, repository), "from": start_stamp, "through": through_stamp,
    }
    if scheduled_only:
        identity["event"] = "schedule"
    first = next_second(cursor, identity, start, through)
    unread, requests, rows = scan_windows(api, identity, first, through, request_limit)
    if workflow_identity(api, repository) != identity["workflow_id"]:
        raise controller.EventError("Protected reuse workflow changed during inventory")
    # A resume pointer does not establish any coverage prior to this read.
    last = None
    if unread is None:
        last = through
    elif unread > first:
        last = unread - SECOND
    return {
        **identity, "complete": unread is None, "run_requests": requests, "runs": rows,
        "scanned_from": None if last is None else utc_stamp(first),
        "scanned_through": None if last is None else utc_stamp(last),
        "resume": None if unread is None else {**identity, "next_from": utc_stamp(unread)},
    }


def scan_windows(api, identity, first, through, limit):
    pending, probes, rows = [(first, through)], [], []
    requests, next_from = 0, None
    while pending:
        start, end = pending.pop()
        if requests == limit:
            next_from = start
            break
        total, batch = run_page(api, identity, start, end, 1)
        requests += 1
        if total >= FILTER_CAP:
            if start == end:
                raise controller.EventError("Reuse run filter is capped at one-second resolution")
            probes.append((utc_stamp(start), utc_stamp(end), total, unique_runs(batch)))
            middle = start + ((end - start) // SECOND // 2) * SECOND
            pending.extend(((middle + SECOND, end), (start, middle)))
            continue
        page_count = max(1, (total + PAGE_SIZE - 1) // PAGE_SIZE)
        remaining = 2 * page_count - 1
        if requests + remaining > limit:
            next_from = start
            break
        rows.extend(stable_window(api, identity, start, end, total, page_count, batch))
        requests += remaining
    rows = unique_runs(rows)
    confirm_capped_probes(rows, probes, None if next_from is None else utc_stamp(next_from))
    return next_from, requests, rows


def confirm_probe_count(rows, start, end, total):
    count = sum(start <= row["created_at"] <= end for row in rows)
    if count < total or (total > FILTER_CAP and count != total):
        raise controller.EventError("Reuse run count moved across partitioned windows")


def confirm_capped_probes(rows, probes, next_from):
    """Compare original capped samples with the rows recovered from their children."""
    by_id = {row["run_id"]: row for row in rows}
    for start, end, total, batch in probes:
        if next_from is None or end < next_from:
            confirm_probe_count(rows, start, end, total)
        for row in batch:
            if ((next_from is None or row["created_at"] < next_from)
                    and by_id.get(row["run_id"]) != row):
                raise controller.EventError("Reuse run metadata moved across partitioned windows")
