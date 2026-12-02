"""Verify recovery through the actual controller entry points with local evidence."""

import json
import os
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch

sys.path.insert(0, sys.argv[1])

import reuse_event as controller
from reuse_event_test import (
    BASE, CI_RUNS, HEAD, OWNER, PREFIX, REPOSITORY, SIGNAL, SNAPSHOT,
    FakeAPI, ci_document, pull_document, result_document, suppression_document,
)


def prepared_invalidation(path):
    api = FakeAPI()
    unresolved = ci_document()
    unresolved.update(id=42, head_sha="c" * 40, pull_requests=[])
    api.responses[PREFIX + "/actions/runs/42"] = unresolved
    event_file = path / "event.json"
    event_file.write_text(json.dumps(dict(
        repository=dict(id=10), action="completed", workflow_run=dict(id=42)
    )))
    output = path / "github-output"
    environment = dict(
        GITHUB_EVENT_NAME="workflow_run", GITHUB_EVENT_PATH=str(event_file),
        GITHUB_REPOSITORY=REPOSITORY, GITHUB_REPOSITORY_ID="10", GITHUB_RUN_ID="77",
        RUNNER_TEMP=str(path), GITHUB_OUTPUT=str(output), REUSE_SOURCE_SHA=BASE,
    )
    snapshot_path = path / "reuse-snapshot.json"
    with patch.dict(os.environ, environment), patch.object(controller, "GitHub", return_value=api):
        result = controller.main(["prepare", "--snapshot", str(snapshot_path),
                                  "--signal-workflow", SIGNAL, "--refresh-actor", OWNER])
    assert [data["state"] for _, data in api.posts] == ["pending"], api.posts
    assert result == 0, "trusted invalidation must arrange bounded recovery"
    outputs = dict(line.split("=", 1) for line in output.read_text().splitlines())
    tickets = json.loads(outputs["recovery"])
    assert len(tickets) == 1, tickets
    assert not snapshot_path.exists(), "unresolved wakeup must not run ordinary analysis"
    return api, tickets[0], environment, snapshot_path


def bind(api, ticket, environment, snapshot_path):
    output = Path(environment["GITHUB_OUTPUT"])
    output.write_text("")
    with patch.dict(os.environ, dict(environment, REUSE_RECOVERY=json.dumps(ticket))), patch.object(
            controller, "GitHub", return_value=api):
        result = controller.main(["bind", "--snapshot", str(snapshot_path)])
    values = dict(line.split("=", 1) for line in output.read_text().splitlines())
    return result, values


with tempfile.TemporaryDirectory(prefix="lopper-reuse-recovery-") as directory:
    api, ticket, env, target = prepared_invalidation(Path(directory))
    outcome, outputs = bind(api, ticket, env, target)
    assert outcome == 0 and outputs["readiness"] == "ready", outputs
    assert json.loads(target.read_text()) == SNAPSHOT
    assert [data["state"] for _, data in api.posts] == ["pending"], api.posts
    with patch.dict(os.environ, env):
        controller.publish(api, SNAPSHOT, result_document(), "success", [OWNER],
                           suppression_document(), "success", recovery=ticket)
    assert [data["state"] for _, data in api.posts] == ["pending", "success"], api.posts

for changed in ("current head", "protected base", "required CI evidence", "failed CI", "pending proof"):
    with tempfile.TemporaryDirectory(prefix="lopper-reuse-negative-") as directory:
        api, ticket, env, target = prepared_invalidation(Path(directory))
        if changed == "current head":
            api.responses[PREFIX + "/pulls/12"]["head"]["sha"] = "d" * 40
        elif changed == "protected base":
            api.responses[PREFIX + "/git/ref/heads/main"]["object"]["sha"] = "d" * 40
        elif changed == "required CI evidence":
            api.responses[CI_RUNS] = dict(total_count=0, workflow_runs=[])
        elif changed == "failed CI":
            api.responses[PREFIX + "/actions/runs/41"]["conclusion"] = "failure"
        else:
            api.statuses[HEAD]["description"] = "Another protected invocation is pending"
        outcome, outputs = bind(api, ticket, env, target)
        assert outputs.get("readiness") != "ready", (changed, outcome, outputs)
        assert [data["state"] for _, data in api.posts] == ["pending"], (changed, api.posts)

for changed in ("policy approval", "publish ownership"):
    with tempfile.TemporaryDirectory(prefix="lopper-reuse-publication-") as directory:
        api, ticket, env, target = prepared_invalidation(Path(directory))
        outcome, outputs = bind(api, ticket, env, target)
        assert outcome == 0 and outputs["readiness"] == "ready", outputs
        with patch.dict(os.environ, env):
            if changed == "policy approval":
                api.page_responses[PREFIX + "/pulls/12/reviews"] = []
                try:
                    controller.publish(api, SNAPSHOT, result_document([".github/workflows/reuse-check.yml"]),
                                       "success", [OWNER], suppression_document(), "success", recovery=ticket)
                except controller.EventError:
                    pass
                else:
                    raise AssertionError("recovery can never replace policy approval")
                assert [data["state"] for _, data in api.posts] == ["pending", "failure"], api.posts
            else:
                api.statuses[HEAD]["description"] = "A newer exact verification took over"
                controller.publish(api, SNAPSHOT, result_document(), "success", [OWNER],
                                   suppression_document(), "success", recovery=ticket)
                assert [data["state"] for _, data in api.posts] == ["pending"], api.posts

api = FakeAPI()
for pull_number in range(100, 100 + controller.RECOVERY_LIMIT + 2):
    pull = pull_document()
    pull["number"] = pull_number
    pull["head"]["sha"] = f"{pull_number:040x}"
    api.page_responses[PREFIX + "/pulls"].append(pull)
requests = []
count = controller.invalidate_pulls(api, REPOSITORY, 10, "pending recovery", recovery=requests)
assert count == controller.RECOVERY_LIMIT + 3 and len(requests) == controller.RECOVERY_LIMIT
assert all(data["state"] == "pending" for _, data in api.posts), api.posts
