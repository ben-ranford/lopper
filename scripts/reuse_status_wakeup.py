"""Collect and read protected CI wakeup evidence without owning a commit status."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
from urllib.error import HTTPError

from queue_me_reuse import ReadOnlyGitHub
import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_artifacts as artifacts


WORKFLOW_PATH = ".github/workflows/reuse-ci-wakeup-evidence.yml"
WORKFLOW_NAME = "Protected reuse CI wakeup evidence"
FILE_NAME = "reuse-ci-wakeup-evidence.json"
MAX_DOCUMENT = 4096
MAX_ATTEMPTS = 16
MAX_EVENT = 1024 * 1024
ACTIONS = frozenset(("requested", "in_progress", "completed"))


def artifact_name(run, attempt):
    return f"reuse-ci-wakeup-evidence-{run}-{attempt}"


def producer_attempt(api, repository, repository_id, run_id, attempt):
    prefix = f"/repos/{repository}/actions"
    workflow = api.request(f"{prefix}/workflows/reuse-ci-wakeup-evidence.yml")
    if workflow["path"] != WORKFLOW_PATH or workflow["name"] != WORKFLOW_NAME:
        raise controller.EventError("CI wakeup collector workflow identity changed")
    controller.number(workflow["id"])
    try:
        run = api.request(f"{prefix}/runs/{run_id}/attempts/{attempt}")
    except controller.EventError as error:
        cause = error.__cause__
        if isinstance(cause, HTTPError) and cause.code == 404:
            return None
        raise
    artifacts.validate_run(run, workflow, run_id, attempt, repository_id,
                           workflow_path=WORKFLOW_PATH, workflow_name=WORKFLOW_NAME)
    if run["event"] != "workflow_run" or run["head_branch"] != "main" or run["head_repository"]["id"] != repository_id:
        raise controller.EventError("CI wakeup evidence requires the protected default-branch workflow")
    return run


def event_identity(event, repository_id):
    if event["repository"]["id"] != repository_id or event["action"] not in ACTIONS:
        raise controller.EventError("CI wakeup has a different repository or invalid action")
    ci = event["workflow_run"]
    return controller.number(ci["id"]), controller.number(ci["run_attempt"])


def resolve_outcome(api, repository, repository_id, ci_id, ci_attempt):
    run = api.request(f"/repos/{repository}/actions/runs/{ci_id}/attempts/{ci_attempt}")
    controller.validate_ci_identity(run, controller.ci_workflow(api, repository), repository_id)
    if (run["id"], run["run_attempt"]) != (ci_id, ci_attempt):
        raise controller.EventError("CI wakeup does not identify the exact canonical attempt")
    try:
        controller.resolve_ci_pull(api, run, repository, repository_id)
    except (OSError, ValueError, KeyError, TypeError):
        return "unresolved"
    return "resolved"


def collect(api, repository, repository_id, producer, source, event):
    ci_id, ci_attempt = event_identity(event, repository_id)
    run = producer_attempt(api, repository, repository_id, *producer)
    if run is None or run["head_sha"] != source or run["status"] != "in_progress":
        raise controller.EventError("CI wakeup collector is not executing its protected source")
    outcome = resolve_outcome(api, repository, repository_id, ci_id, ci_attempt)
    return {
        "version": 1, "repository": repository, "repository_id": repository_id, "source": source,
        "run_id": producer[0], "attempt": producer[1], "action": event["action"],
        "ci_id": ci_id, "ci_attempt": ci_attempt, "outcome": outcome,
    }


def validate_document(document, run, repository, repository_id):
    expected = {
        "version": 1, "repository": repository, "repository_id": repository_id,
        "source": run["head_sha"], "run_id": run["id"], "attempt": run["run_attempt"],
    }
    fields = {*expected, "action", "ci_id", "ci_attempt", "outcome"}
    if (not isinstance(document, dict) or set(document) != fields
            or any(type(document[key]) is not type(value) or document[key] != value for key, value in expected.items())
            or document["action"] not in ACTIONS or document["outcome"] not in ("unresolved", "resolved")):
        raise controller.EventError("CI wakeup document does not match its immutable producer attempt")
    return controller.number(document["ci_id"]), controller.number(document["ci_attempt"])


def retained_evidence(api, repository, repository_id, producer, source_is_protected):
    run = producer_attempt(api, repository, repository_id, *producer)
    if run is None:
        return None
    if not source_is_protected(run["head_sha"]):
        raise controller.EventError("CI wakeup producer source is outside protected ancestry")
    if (run["status"], run["conclusion"]) != ("completed", "success"):
        return None
    name = artifact_name(*producer)
    reference = artifacts.attempt_artifacts(api, repository, producer[0], {name}, skip_expired=True).get(name)
    if reference is None:
        return None
    archive = artifacts.read_artifact(api, repository, repository_id, run, reference, name)
    verified = producer_attempt(api, repository, repository_id, *producer)
    if verified is None:
        return None
    if verified != run:
        raise controller.EventError("CI wakeup producer changed during artifact verification")
    document = artifacts.load_document(archive, FILE_NAME, MAX_DOCUMENT)
    key = validate_document(document, run, repository, repository_id)
    return key, document, [*producer, reference]


def read_evidence(api, repository, repository_id, attempts, source_is_protected):
    if not 1 <= len(attempts) <= MAX_ATTEMPTS:
        raise controller.EventError("CI wakeup inspection exceeded its attempt bound")
    unresolved = {}
    unavailable = []
    for producer in sorted(set(attempts)):
        item = retained_evidence(api, repository, repository_id, producer, source_is_protected)
        if item is None:
            unavailable.append(list(producer))
            continue
        key, document, locator = item
        if document["outcome"] == "unresolved":
            unresolved.setdefault(key, []).append(
                {"artifact": locator, "source": document["source"], "action": document["action"]},
            )
    return {
        "unresolved": [{"ci_id": key[0], "ci_attempt": key[1], "evidence": locators}
                       for key, locators in sorted(unresolved.items())],
        "unavailable": unavailable,
    }


def attempt_pair(text):
    run, attempt = text.split(":")
    return controller.number(int(run)), controller.number(int(attempt))


def read_event(filename):
    with Path(filename).open("rb") as stream:
        raw = stream.read(MAX_EVENT + 1)
    if len(raw) > MAX_EVENT:
        raise controller.EventError("CI wakeup event exceeds its safety bound")
    return json.loads(raw, object_pairs_hook=policy.unique_object)


def collector_source(root, repository, source):
    source = policy.immutable_sha(source)
    if controller.git(root, "rev-parse", "HEAD") != source:
        raise controller.EventError("CI wakeup collector requires the immutable workflow checkout")
    origin = controller.git(root, "remote", "get-url", "--all", "origin")
    if origin not in (f"https://github.com/{repository}", f"https://github.com/{repository}.git"):
        raise controller.EventError("CI wakeup collector checkout has a different origin")
    controller.git(root, "merge-base", "--is-ancestor", source, "refs/remotes/origin/main")
    return source


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("collect")
    reader = commands.add_parser("read")
    reader.add_argument("--attempt", type=attempt_pair, action="append", required=True)
    args = parser.parse_args(argv)
    try:
        repository = controller.repository_name(os.environ["GITHUB_REPOSITORY"])
        repository_id = controller.number(int(os.environ["GITHUB_REPOSITORY_ID"]))
        api = ReadOnlyGitHub(os.environ["GH_TOKEN"])
        controller.live_repository(api, repository, repository_id)
        root = Path(__file__).resolve().parents[1]
        if args.command == "collect":
            if os.environ["GITHUB_EVENT_NAME"] != "workflow_run":
                raise controller.EventError("CI wakeup collection requires a workflow-run event")
            source = collector_source(root, repository, os.environ["REUSE_SOURCE_SHA"])
            producer = attempt_pair(f"{os.environ['GITHUB_RUN_ID']}:{os.environ['GITHUB_RUN_ATTEMPT']}")
            document = collect(api, repository, repository_id, producer, source, read_event(os.environ["GITHUB_EVENT_PATH"]))
            contents = json.dumps(document, sort_keys=True).encode("utf-8") + b"\n"
            if len(contents) > MAX_DOCUMENT:
                raise controller.EventError("CI wakeup evidence exceeds its artifact bound")
            target = Path(os.environ["RUNNER_TEMP"]).resolve(strict=True) / FILE_NAME
            with target.open("xb") as stream:
                stream.write(contents)
        else:
            source = controller.branch_sha(api, repository, "main")
            checker = artifacts.source_checker(root, source)
            report = read_evidence(api, repository, repository_id, args.attempt, checker)
            print(json.dumps(report, sort_keys=True))
            if report["unavailable"]:
                return 2
    except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
        print(f"Unable to verify CI wakeup evidence: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
