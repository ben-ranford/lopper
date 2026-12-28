"""Assemble positive reuse evidence on the read-only scheduled runner."""

import json
import subprocess

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_proof as proof
import reuse_status_reconcile as desired


CANDIDATE_FILE = "reuse-status-proof-candidates.json"
SUPPRESSION_FILE = "reuse-status-proof-suppression.json"


def identity(repository, repository_id, source, current):
    return {"version": 1, "repository": repository, "repository_id": repository_id, "source": source,
            "run_id": current[0], "attempt": current[1]}


def payload(document):
    return (json.dumps(document, sort_keys=True, separators=(",", ":")) + "\n").encode("utf-8")


def add_entry(document, field, value):
    document[field].append(value)
    if len(payload(document)) > proof.MAX_PROOF_SIZE:
        document[field].pop()


def write_scratch(root, name, document):
    data = payload(document)
    if len(data) > proof.MAX_PROOF_SIZE:
        raise controller.EventError("Scheduled positive proof file exceeds its bound")
    with (root / name).open("xb") as stream:
        stream.write(data)


def read_scratch(root, name):
    path = root / name
    if path.is_symlink() or not path.is_file():
        raise controller.EventError("Scheduled positive proof requires a regular scratch file")
    with path.open("rb") as stream:
        data = stream.read(proof.MAX_PROOF_SIZE + 1)
    if len(data) > proof.MAX_PROOF_SIZE:
        raise controller.EventError("Scheduled positive proof file exceeds its bound")
    return json.loads(data, object_pairs_hook=policy.unique_object)


def prepare(api, repository, repository_id, source, current, cursor, checkout, runner, *, excluded_heads=frozenset()):
    """Precompute proof for the batch after the current writer's planned cursor."""
    first = desired.observe(api, repository, repository_id, source, cursor=cursor, excluded_heads=excluded_heads)
    next_batch = desired.observe(api, repository, repository_id, source, cursor=first["next_pr"],
                                 excluded_heads=excluded_heads)
    document = {**identity(repository, repository_id, source, current), "candidates": []}
    for item in next_batch["selected"]:
        if item["outcome"] != "request-proof":
            continue
        snapshot = item["snapshot"]
        try:
            analysis = controller.validate_result(controller.analyze(api, snapshot, checkout), snapshot)
            if analysis["detector_exit"] == 0:
                entry = {key: item[key] for key in ("snapshot", "ci", "reviews")}
                add_entry(document, "candidates", {**entry, "analysis": analysis})
        except (*proof.EVIDENCE_ERRORS, subprocess.CalledProcessError):
            # A failed detector or a moving pair affects only this proof.
            continue
    if controller.branch_sha(api, repository, "main") != source:
        raise controller.EventError("Protected policy changed while preparing positive proof")
    write_scratch(runner, CANDIDATE_FILE, document)


def commit(api, repository, repository_id, source, current, runner):
    expected = identity(repository, repository_id, source, current)
    prepared = read_scratch(runner, CANDIDATE_FILE)
    if (not isinstance(prepared, dict) or set(prepared) != {*expected, "candidates"}
            or any(type(prepared[key]) is not type(value) or prepared[key] != value for key, value in expected.items())
            or not isinstance(prepared["candidates"], list) or len(prepared["candidates"]) > desired.BATCH_SIZE):
        raise controller.EventError("Scheduled positive candidates do not belong to this protected attempt")
    suppression = read_scratch(runner, SUPPRESSION_FILE)
    if not isinstance(suppression, dict) or len(suppression) > desired.BATCH_SIZE:
        raise controller.EventError("Scheduled suppression proof does not match the bounded batch")
    reviews = [controller.live_repository(api, repository, repository_id)["owner"]["login"]]
    document = {**expected, "proofs": []}
    seen = set()
    for candidate in prepared["candidates"]:
        try:
            snapshot = controller.validate_snapshot(candidate["snapshot"])
            pull = snapshot["pull_number"]
            if (pull in seen or (snapshot["repository"], snapshot["repository_id"], snapshot["policy_source"]) != (
                    repository, repository_id, source)):
                continue
            epoch = {key: candidate[key] for key in ("snapshot", "ci", "reviews")}
            live = {**epoch, "outcome": "request-proof",
                    "evidence_marker": desired.evidence_marker(snapshot, epoch["ci"], epoch["reviews"])}
            selected = {**epoch, "analysis": candidate["analysis"], "suppression": suppression[str(pull)]}
            proof.verify_positive(api, live, selected, reviews)
            seen.add(pull)
            add_entry(document, "proofs", selected)
        except proof.EVIDENCE_ERRORS:
            continue
    if controller.branch_sha(api, repository, "main") != source:
        raise controller.EventError("Protected policy changed while committing positive proof")
    write_scratch(runner, proof.PROOF_FILE, document)
