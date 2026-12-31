"""Authenticate retained artifacts produced by the protected reuse status workflow."""

from datetime import datetime, timezone
import hashlib
import io
import json
import subprocess
import zipfile
import zlib

import reuse_event as controller
import reuse_policy_review as policy


WORKFLOW = ".github/workflows/reuse-check.yml"
WORKFLOW_NAME = "Protected reuse controller"
MAX_ARCHIVE_SIZE = 65536


def load_document(archive, filename, size_limit, *, archive_limit=MAX_ARCHIVE_SIZE):
    if len(archive) > archive_limit:
        raise controller.EventError("Protected status archive exceeded its safety bound")
    try:
        with zipfile.ZipFile(io.BytesIO(archive)) as zipped:
            entries = zipped.infolist()
            if len(entries) != 1:
                raise controller.EventError("Protected status archive must contain exactly one file")
            entry = entries[0]
            mode = (entry.external_attr >> 16) & 0o170000
            if (entry.filename != filename or mode not in (0, 0o100000) or entry.is_dir()
                    or not 0 < entry.file_size <= size_limit or entry.flag_bits & ~0x80E
                    or entry.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)):
                raise controller.EventError("Protected status archive file metadata is unsafe")
            with zipped.open(entry) as stream:
                contents = stream.read(size_limit + 1)
    except (zipfile.BadZipFile, RuntimeError, EOFError, zlib.error) as error:
        raise controller.EventError("Protected status archive could not be decoded safely") from error
    if len(contents) > size_limit:
        raise controller.EventError("Protected status document exceeded its safety bound")
    return json.loads(contents, object_pairs_hook=policy.unique_object)


def validate_run(run, workflow, run_id, attempt, repository_id, *, workflow_path=WORKFLOW, workflow_name=WORKFLOW_NAME):
    if (workflow["path"] != workflow_path or workflow["name"] != workflow_name
            or run["workflow_id"] != controller.number(workflow["id"]) or run["path"] != workflow_path
            or run["name"] != workflow_name
            or run["id"] != run_id or run["run_attempt"] != attempt or run["repository"]["id"] != repository_id):
        raise controller.EventError("Protected status producer does not match the protected run attempt")
    policy.immutable_sha(run["head_sha"])
    controller.number(run["head_repository"]["id"])


def validate_artifact(artifact, run, repository_id, expected_name, archive_limit):
    if (artifact["name"] != expected_name or artifact["expired"] is not False
            or type(artifact["size_in_bytes"]) is not int or not 0 < artifact["size_in_bytes"] <= archive_limit):
        raise controller.EventError("Protected status artifact identity, expiry or size changed")
    origin = artifact["workflow_run"]
    if (origin["id"] != run["id"] or origin["head_sha"] != run["head_sha"]
            or origin["repository_id"] != repository_id
            or origin["head_repository_id"] != run["head_repository"]["id"]):
        raise controller.EventError("Protected status artifact belongs to a different producer")
    created = controller.producer_time(artifact["created_at"])
    latest = (datetime.now(timezone.utc).replace(tzinfo=None) if run.get("status") == "in_progress"
              else controller.producer_time(run["updated_at"]))
    if not controller.producer_time(run["run_started_at"]) <= created <= latest:
        raise controller.EventError("Protected status artifact is outside the selected producer attempt")


def index_artifact_page(batch, expected_names, seen, selected, *, skip_expired):
    for row in batch:
        identifier = controller.number(row["id"])
        if identifier in seen:
            raise controller.EventError("Duplicate ID in status artifact inventory")
        seen.add(identifier)
        name = row["name"]
        if name not in expected_names:
            continue
        if name in selected or type(row["expired"]) is not bool:
            raise controller.EventError("Selected run attempt has an ambiguous status artifact")
        expired = row["expired"]
        if expired and not skip_expired:
            raise controller.EventError("Selected run attempt has no unexpired status artifact")
        selected[name] = None if expired else identifier


def attempt_artifacts(api, repository, run_id, expected_names, *, skip_expired=False):
    """List the selected artifact names and retain their immutable IDs."""
    prefix = f"/repos/{controller.repository_name(repository)}/actions/runs/{controller.number(run_id)}"
    seen, selected = set(), {}
    total = None
    for page in range(1, 101):
        result = api.request(f"{prefix}/artifacts?per_page=100&page={page}")
        count = result["total_count"]
        batch = result["artifacts"]
        if type(count) is not int or not 0 <= count <= 10000 or (total is not None and count != total):
            raise controller.EventError("Status artifact inventory size is invalid or changed")
        total = count
        if not isinstance(batch, list) or len(batch) != min(100, total - len(seen)):
            raise controller.EventError("Incomplete status artifact page")
        index_artifact_page(batch, expected_names, seen, selected, skip_expired=skip_expired)
        if len(seen) == total:
            return {name: identifier for name, identifier in selected.items() if identifier is not None}
    raise controller.EventError("Status artifact inventory exceeded its page bound")


def read_artifact(api, repository, repository_id, run, artifact_id, expected_name,
                  *, archive_limit=MAX_ARCHIVE_SIZE):
    prefix = f"/repos/{controller.repository_name(repository)}/actions"
    artifact_id = controller.number(artifact_id)
    artifact = api.request(f"{prefix}/artifacts/{artifact_id}")
    if artifact["id"] != artifact_id:
        raise controller.EventError("Protected status artifact lookup returned a different ID")
    validate_artifact(artifact, run, repository_id, expected_name, archive_limit)
    if archive_limit == MAX_ARCHIVE_SIZE:
        archive = api.artifact_archive(repository, artifact_id)
    else:
        archive = api.artifact_archive(repository, artifact_id, size_limit=archive_limit)
    if artifact["digest"] != "sha256:" + hashlib.sha256(archive).hexdigest():
        raise controller.EventError("Protected status artifact digest does not match")
    return archive


def read_run_artifact(api, repository, repository_id, run_id, attempt, artifact_id, expected_name,
                      *, archive_limit=MAX_ARCHIVE_SIZE):
    prefix = f"/repos/{controller.repository_name(repository)}/actions"
    run_id, attempt = map(controller.number, (run_id, attempt))
    workflow = api.request(f"{prefix}/workflows/reuse-check.yml")
    run = api.request(f"{prefix}/runs/{run_id}/attempts/{attempt}")
    validate_run(run, workflow, run_id, attempt, controller.number(repository_id))
    return run, read_artifact(api, repository, repository_id, run, artifact_id, expected_name,
                              archive_limit=archive_limit)


def source_checker(root, protected_tip):
    policy.immutable_sha(protected_tip)
    if controller.git(root, "rev-parse", "HEAD") != protected_tip:
        raise controller.EventError("Status intent reader requires a checkout of the current protected source")

    def is_protected(source):
        policy.immutable_sha(source)
        try:
            controller.git(root, "merge-base", "--is-ancestor", source, protected_tip)
        except subprocess.CalledProcessError as error:
            if error.returncode != 1:
                raise
            return False
        return True

    return is_protected
