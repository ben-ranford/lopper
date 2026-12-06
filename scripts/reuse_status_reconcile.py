"""Observe current protected reuse work without authorizing a status write."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_artifacts as artifacts
import reuse_status_inventory as producer_inventory
from queue_me_reuse import ReadOnlyGitHub


BATCH_SIZE = 8
MAX_OPEN_PULLS = 1000
PAGE_SIZE = 100
STATUS_STATES = frozenset((None, "EXPECTED", "PENDING", "SUCCESS", "FAILURE", "ERROR"))
CERTIFICATE = re.compile(r"Reuse v3 pair=([A-Za-z0-9_-]{43}) evidence=([A-Za-z0-9_-]{43})")
CURSOR_FILE = "reuse-status-pr-cursor.json"
CURSOR_FIELDS = frozenset(("version", "repository", "repository_id", "source", "run_id", "attempt", "next_pr"))
MAX_CURSOR_ATTEMPT_READS = 16


def open_pulls(api, repository, repository_id):
    records = {}
    for page in range(1, MAX_OPEN_PULLS // PAGE_SIZE + 2):
        batch = api.request(f"/repos/{repository}/pulls?per_page={PAGE_SIZE}&page={page}")
        if not isinstance(batch, list) or len(batch) > PAGE_SIZE or len(records) + len(batch) > MAX_OPEN_PULLS:
            raise controller.EventError("Open pull request inventory exceeded its safety bound")
        for pull in batch:
            record = pull_record(pull, repository, repository_id)
            if record["number"] in records:
                raise controller.EventError("Open pull request inventory repeated a pull")
            records[record["number"]] = record
        if len(batch) < PAGE_SIZE:
            return records
    raise controller.EventError("Open pull request inventory did not finish")


def pull_record(pull, repository, repository_id):
    target = pull["base"]["repo"]
    if (pull["state"] != "open" or type(pull["draft"]) is not bool
            or controller.number(target["id"]) != repository_id
            or controller.repository_name(target["full_name"]).casefold() != repository.casefold()):
        raise controller.EventError("Open pull request inventory has an invalid identity")
    return {"number": controller.number(pull["number"]), "state": pull["state"], "draft": pull["draft"],
            "base": revision(pull["base"]), "head": revision(pull["head"])}


def revision(side):
    ref = side["ref"]
    if not isinstance(ref, str) or not ref:
        raise controller.EventError("Open pull request is missing its branch")
    repo = side["repo"]
    return {"sha": policy.immutable_sha(side["sha"]), "ref": ref,
            "repo": None if repo is None else {"id": controller.number(repo["id"])}}


def rotated_pulls(pulls, cursor, limit):
    if type(limit) is not int or not 1 <= limit <= BATCH_SIZE:
        raise controller.EventError("Invalid open pull request rotation")
    pr_cursor(cursor)
    return sorted(pulls, key=lambda number: (number <= cursor, number))[:limit]


def pr_cursor(number):
    if type(number) is not int or number < 0:
        raise controller.EventError("Invalid protected pull request cursor")
    return number


def cursor_artifact_name(run_id, attempt):
    return f"reuse-status-pr-cursor-{controller.number(run_id)}-{controller.number(attempt)}"


def cursor_record(observation, run_id, attempt):
    return {
        "version": 1, "repository": observation["repository"], "repository_id": observation["repository_id"],
        "source": observation["policy_source"], "run_id": controller.number(run_id),
        "attempt": controller.number(attempt), "next_pr": pr_cursor(observation["next_pr"]),
    }


def read_pr_cursor(api, repository, repository_id, locator, source_is_protected, *, writer_committed=False):
    run_id, attempt, artifact_id = map(controller.number, locator)
    run, archive = artifacts.read_run_artifact(api, repository, repository_id, run_id, attempt, artifact_id,
                                               cursor_artifact_name(run_id, attempt))
    if (run["event"] != "schedule" or controller.number(run["head_repository"]["id"]) != repository_id
            or (not writer_committed and (run["status"], run["conclusion"]) != ("completed", "success"))):
        raise controller.EventError("Pull request cursor requires a committed protected writer")
    document = artifacts.load_document(archive, CURSOR_FILE, 1024)
    expected = {"version": 1, "repository": repository, "repository_id": repository_id,
                "run_id": run_id, "attempt": attempt, "source": run["head_sha"]}
    if (not isinstance(document, dict) or set(document) != CURSOR_FIELDS
            or any(type(document[key]) is not type(value) or document[key] != value for key, value in expected.items())
            or not source_is_protected(policy.immutable_sha(document["source"]))):
        raise controller.EventError("Pull request cursor does not match its protected producer")
    return pr_cursor(document["next_pr"])


def scheduled_attempt(api, repository, repository_id, workflow, row, attempt):
    run_id = row["run_id"]
    run = api.request(f"/repos/{repository}/actions/runs/{run_id}/attempts/{attempt}")
    artifacts.validate_run(run, workflow, run_id, attempt, repository_id)
    if (run["event"] != "schedule" or controller.number(run["run_number"]) != row["run_number"]
            or controller.number(run["head_repository"]["id"]) != repository_id
            or run["head_sha"] != row["head_sha"]):
        raise controller.EventError("Scheduled cursor attempt does not match its listed producer")
    if (attempt == row["latest_attempt"]
            and (run["created_at"], run["status"], run["conclusion"]) != (
                row["created_at"], row["status"], row["conclusion"])):
        raise controller.EventError("Scheduled cursor attempt moved after listing")
    return run


def schedule_succeeded(run):
    status, conclusion = run["status"], run["conclusion"]
    if status == "completed" and conclusion == "success":
        return True
    if (status == "completed" and conclusion in controller.CI_BLOCKED
            or status in controller.CI_NONTERMINAL and conclusion is None):
        return False
    raise controller.EventError("Scheduled cursor attempt has an unknown result")


def latest_successful_schedule(api, repository, repository_id, workflow, rows, current):
    if any(row["run_id"] == current[0] and row["latest_attempt"] > current[1] for row in rows):
        raise controller.EventError("Current scheduler attempt was superseded")
    remaining = MAX_CURSOR_ATTEMPT_READS
    for row in sorted(rows, key=lambda value: value["run_number"], reverse=True):
        latest = row["latest_attempt"]
        if row["run_id"] == current[0]:
            latest = min(latest, current[1] - 1)
        for attempt in range(latest, 0, -1):
            if not remaining:
                raise controller.EventError("Scheduled cursor attempt search exceeded its safety bound")
            remaining -= 1
            run = scheduled_attempt(api, repository, repository_id, workflow, row, attempt)
            if schedule_succeeded(run):
                return row, attempt
    raise controller.EventError("No successful protected scheduler in the retained cursor window")


def choose_pr_cursor(api, repository, repository_id, current, start, through, source_is_protected, *,
                     request_limit=producer_inventory.DEFAULT_RUN_REQUEST_LIMIT):
    """Select committed PR rotation progress. This says nothing about status write custody."""
    if not isinstance(current, (tuple, list)) or len(current) != 2:
        raise controller.EventError("Invalid current scheduler attempt")
    current = tuple(map(controller.number, current))
    discovery = producer_inventory.discover(
        api, repository, repository_id, start, through, request_limit=request_limit, scheduled_only=True,
    )
    if not discovery["complete"] or discovery["scanned_from"] != start or discovery["scanned_through"] != through:
        raise controller.EventError("Scheduled cursor inventory is incomplete")
    workflow = {"id": discovery["workflow_id"], "path": artifacts.WORKFLOW, "name": artifacts.WORKFLOW_NAME}
    row, attempt = latest_successful_schedule(api, repository, repository_id, workflow, discovery["runs"], current)
    run_id = row["run_id"]
    name = cursor_artifact_name(run_id, attempt)
    selected = artifacts.attempt_artifacts(api, repository, run_id, {name})
    if name not in selected:
        raise controller.EventError("Latest successful scheduler lacks its retained pull request cursor")
    locator = (run_id, attempt, selected[name])
    cursor = read_pr_cursor(api, repository, repository_id, locator, source_is_protected)
    if artifacts.attempt_artifacts(api, repository, run_id, {name}) != selected:
        raise controller.EventError("Scheduled cursor artifact inventory moved during authentication")
    scheduled_attempt(api, repository, repository_id, workflow, row, attempt)
    confirmed = producer_inventory.discover(
        api, repository, repository_id, start, through, request_limit=request_limit, scheduled_only=True,
    )
    if not confirmed["complete"] or (confirmed["workflow_id"], confirmed["runs"]) != (
            discovery["workflow_id"], discovery["runs"]):
        raise controller.EventError("Scheduled cursor inventory moved during authentication")
    return {"next_pr": cursor, "locator": list(locator), "run_number": row["run_number"]}


def status_inventory(api, repository, pulls):
    page_count = max(1, (len(pulls) + PAGE_SIZE - 1) // PAGE_SIZE)
    statuses = controller.current_statuses(api, repository, max_pages=page_count)
    if not isinstance(statuses, dict) or set(statuses) != set(pulls):
        raise controller.EventError("Open pull and status inventories disagree")
    by_head = {}
    for number, (head, state, description) in statuses.items():
        if (head != pulls[number]["head"]["sha"] or state not in STATUS_STATES
                or (description is not None and not isinstance(description, str))):
            raise controller.EventError("Current status does not belong to the listed pull head")
        if by_head.setdefault(head, (state, description)) != (state, description):
            raise controller.EventError("Open pulls disagree about their shared head's current status")
    return statuses


def pair(repository, repository_id, pull, source):
    return controller.validate_snapshot({
        "version": 2, "repository": repository, "repository_id": repository_id,
        "head_repository_id": controller.head_repository_id(pull),
        "pull_number": pull["number"], "head": pull["head"]["sha"], "base": pull["base"]["sha"],
        "base_ref": pull["base"]["ref"], "policy_source": source,
    })


def fingerprint(value):
    digest = hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).digest()
    return base64.urlsafe_b64encode(digest).decode("ascii").removesuffix("=")


def evidence_marker(snapshot, ci, reviews):
    return f"Reuse v3 pair={fingerprint(snapshot)} evidence={fingerprint([ci, reviews])}"


def ineligible_pulls(pulls, repository_id, default, source):
    rows = list(pulls.values())
    ineligible = {}
    for pull in rows:
        target = controller.live_target(rows, repository_id, pull, default, source)
        if controller.shared_head(rows, pull):
            ineligible[pull["number"]] = "shared-head"
        elif not target or target != pull["base"]["sha"] or controller.head_repository_id(pull) is None:
            ineligible[pull["number"]] = "inactive-target"
    return ineligible


def stale_successes(repository, repository_id, pulls, statuses, ineligible, source):
    stale = {}
    for number, pull in pulls.items():
        head, state, description = statuses[number]
        if state != "SUCCESS":
            continue
        if number in ineligible:
            stale[head] = ineligible[number]
            continue
        snapshot = pair(repository, repository_id, pull, source)
        legacy = controller.certified_record(statuses, pull)
        certificate = CERTIFICATE.fullmatch(description or "")
        if not (legacy == (snapshot["base"], source) or
                (certificate is not None and certificate[1] == fingerprint(snapshot))):
            stale[head] = "stale-pair"
    return stale


def review_epoch(api, snapshot, reviewers):
    trusted = policy.trusted_reviewers(reviewers)
    pull = f"/repos/{snapshot['repository']}/pulls/{snapshot['pull_number']}"
    reviews, seen = {}, set()
    for row in api.pages(pull + "/reviews"):
        identifier, login = policy.review_identity(row)
        if identifier in seen:
            raise controller.EventError("Live review inventory repeated a review")
        seen.add(identifier)
        if policy.authorized_submission(row, login, trusted, "https://api.github.com" + pull) is not None:
            body = row.get("body")
            if body is not None and not isinstance(body, str):
                raise controller.EventError("Live review body is malformed")
            reviews[identifier] = [login, row["state"], policy.immutable_sha(row["commit_id"]),
                                   row["submitted_at"], body]
    return fingerprint([[identifier, *reviews[identifier]] for identifier in sorted(reviews)])


def ci_epoch(run):
    return [controller.number(run["id"]), controller.number(run["run_attempt"])]


def observe_pull(api, expected, reviewers):
    repository, identifier = expected["repository"], expected["repository_id"]
    current = controller.pull_snapshot(api, repository, identifier, expected["pull_number"])
    if current != expected:
        raise controller.EventError("Selected pull request revision or ownership moved")
    try:
        ci = ci_epoch(controller.current_ci(api, current, allow_registration=True))
    except controller.CIDeferred:
        return {"outcome": "waiting-ci"}
    except controller._CIBlocked:
        return {"outcome": "failed-ci"}
    reviews = review_epoch(api, current, reviewers)
    repeated_ci = ci_epoch(controller.current_ci(api, current, tuple(ci), completed_proof=True))
    if ci != repeated_ci or reviews != review_epoch(api, current, reviewers):
        raise controller.EventError("Selected CI or review evidence moved while reading the pull")
    controller.same_live_pair(api, current)
    return {"outcome": "request-proof", "snapshot": current, "ci": ci, "reviews": reviews,
            "evidence_marker": evidence_marker(current, ci, reviews)}


def inspect_selected(api, repository, repository_id, pulls, statuses, selected, ineligible, stale, source, reviewers):
    inspected = []
    for number in selected:
        pull = pulls[number]
        head, state, description = statuses[number]
        if number in ineligible:
            outcome = {"outcome": "ineligible"}
        else:
            try:
                outcome = observe_pull(api, pair(repository, repository_id, pull, source), reviewers)
            except (controller.SharedHead, controller.InactivePull):
                outcome = {"outcome": "ineligible"}
            except (OSError, ValueError, KeyError, TypeError):
                outcome = {"outcome": "retry-evidence"}
        if state == "SUCCESS" and description != outcome.get("evidence_marker"):
            stale.setdefault(head, outcome["outcome"])
        inspected.append({"number": number, "head": head, **outcome})
    return inspected


def observe(api, repository, repository_id, source, *, cursor=0, limit=BATCH_SIZE, excluded_heads=frozenset()):
    """Return advice for proof jobs and a serialized writer to revalidate."""
    document = controller.live_repository(api, repository, repository_id)
    default, reviewer = document["default_branch"], document["owner"]["login"]
    policy.trusted_reviewers([reviewer])
    if controller.branch_sha(api, repository, default) != source:
        raise controller.EventError("Protected policy changed before open pull discovery")
    pulls = open_pulls(api, repository, repository_id)
    eligible = {number: pull for number, pull in pulls.items() if pull["head"]["sha"] not in excluded_heads}
    selected = rotated_pulls(eligible, cursor, limit)
    statuses = status_inventory(api, repository, pulls)
    ineligible = ineligible_pulls(pulls, repository_id, default, source)
    stale = stale_successes(repository, repository_id, pulls, statuses, ineligible, source)
    inspected = inspect_selected(api, repository, repository_id, pulls, statuses, selected,
                                 ineligible, stale, source, [reviewer])
    if (controller.branch_sha(api, repository, default) != source
            or pulls != open_pulls(api, repository, repository_id)):
        raise controller.EventError("Protected policy or open pull inventory moved during reconciliation")
    descriptions = {head: description for head, state, description in statuses.values() if state == "SUCCESS"}
    return {
        "version": 1, "repository": repository, "repository_id": repository_id, "policy_source": source,
        "next_pr": selected[-1] if selected else cursor, "open_pulls": len(pulls), "selected": inspected,
        "stale_successes": [{"head": head, "reason": reason, "description": descriptions[head]}
                            for head, reason in sorted(stale.items())],
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    position = parser.add_mutually_exclusive_group()
    position.add_argument("--pr-cursor", type=int, help="Start after this number in a local read-only observation")
    position.add_argument("--cursor-artifact", type=int, nargs=3, metavar=("RUN", "ATTEMPT", "ARTIFACT"))
    position.add_argument("--cursor-window", nargs=2, metavar=("FROM", "THROUGH"),
                          help="Choose the canonical cursor in this closed retained UTC window")
    parser.add_argument("--limit", type=int, default=BATCH_SIZE)
    parser.add_argument("--stage-cursor", action="store_true")
    args = parser.parse_args(argv)
    try:
        repository = controller.repository_name(os.environ["GITHUB_REPOSITORY"])
        repository_id = controller.number(int(os.environ["GITHUB_REPOSITORY_ID"]))
        source = policy.immutable_sha(os.environ["REUSE_SOURCE_SHA"])
        api = ReadOnlyGitHub(os.environ["GH_TOKEN"])
        cursor = 0 if args.pr_cursor is None else pr_cursor(args.pr_cursor)
        chosen = None
        if args.cursor_artifact is not None or args.cursor_window is not None:
            checker = artifacts.source_checker(Path(__file__).resolve().parents[1], source)
            if args.cursor_artifact is not None:
                cursor = read_pr_cursor(api, repository, repository_id, args.cursor_artifact, checker)
            else:
                current = int(os.environ["GITHUB_RUN_ID"]), int(os.environ["GITHUB_RUN_ATTEMPT"])
                chosen = choose_pr_cursor(api, repository, repository_id, current, *args.cursor_window, checker)
                cursor = chosen["next_pr"]
        document = observe(api, repository, repository_id, source, cursor=cursor, limit=args.limit)
        if chosen is not None:
            document["previous_cursor"] = chosen
        if args.stage_cursor:
            document["cursor_record"] = cursor_record(document, int(os.environ["GITHUB_RUN_ID"]),
                                                       int(os.environ["GITHUB_RUN_ATTEMPT"]))
        print(json.dumps(document, sort_keys=True, separators=(",", ":")))
    except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
        print(f"Protected reuse reconciliation failed: {error}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
