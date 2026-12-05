"""Bind the scheduled status writer to the immutable protected workflow."""

import json
import os
import subprocess

import reuse_event as controller
import reuse_policy_review as policy
import reuse_status_artifacts as artifacts
import reuse_status_proof as proof


WRITER_JOB = "Drain protected reuse statuses"
WRITER_GROUP = "protected-reuse-status-writer"
SEED_STEP = "Stage read-only status seed"
STAGE_STEP = "Stage protected status manifest"
MANIFEST_STEP = "Retain protected status manifest"
CURSOR_STEP = "Retain protected pull request cursor"
COPY_STEP = "Prepare protected status recovery copy"
BACKUP_STEP = "Retain protected status recovery copy"
APPLY_STEP = "Apply authenticated status manifest"
RECEIPT_STEP = "Retain protected status receipt"
MANIFEST_UPLOAD_ID = "status-manifest"
MANIFEST_ID_ENV = "REUSE_MANIFEST_ARTIFACT_ID"
ACTIVATION_ENV = "REUSE_WRITER_ACTIVATION_RUN_ID"
SEED_ONLY = "${{ env.REUSE_WRITER_ACTIVATION_RUN_ID == '' }}"
ACTIVATED_ONLY = "${{ env.REUSE_WRITER_ACTIVATION_RUN_ID != '' }}"
MAX_WORKFLOW_BYTES = 128 * 1024
UPLOAD_ACTION = "actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a"


def parse_workflow(text):
    if len(text.encode("utf-8")) > MAX_WORKFLOW_BYTES:
        raise controller.EventError("Protected status workflow exceeds its size bound")
    # The repository already uses Ruby's safe YAML loader for Actions config.
    parser = subprocess.run(["ruby", "-ryaml", "-rjson", "-e",
                             "puts JSON.generate(YAML.safe_load(STDIN.read, aliases: false))"],
                            input=text, capture_output=True, text=True, check=True,
                            env=controller.git_environment())
    return json.loads(parser.stdout, object_pairs_hook=policy.unique_object)


def named_job(jobs, name):
    matches = [job for job in jobs if job.get("name") == name]
    if len(matches) != 1:
        raise controller.EventError(f"Expected one protected workflow job named {name}")
    return matches[0]


def effective_permissions(job, workflow_permissions):
    permissions = job.get("permissions", workflow_permissions)
    if not isinstance(permissions, dict) or any(value not in ("none", "read", "write")
                                                 for value in permissions.values()):
        raise controller.EventError("Protected status ownership requires explicit job permissions")
    return permissions


def step_named(job, name):
    matches = [step for step in job.get("steps", []) if step.get("name") == name]
    if len(matches) != 1:
        raise controller.EventError(f"Expected one protected workflow step named {name}")
    return matches[0]


def verify_upload(step, name, file, *, guard=None, retention=None):
    options = step.get("with", {})
    if (step.get("uses") != UPLOAD_ACTION or step.get("continue-on-error") or step.get("if") != guard
            or options.get("name") != name + "-${{ github.run_id }}-${{ github.run_attempt }}"
            or options.get("path") != "${{ runner.temp }}/" + file
            or options.get("if-no-files-found") != "error" or options.get("overwrite", False) is not False
            or (retention is not None and options.get("retention-days") != retention)):
        raise controller.EventError("Protected status upload must retain the fixed immutable artifact")


def activation_number(value):
    if not isinstance(value, str) or not value.isascii() or not value.isdecimal():
        raise controller.EventError("Protected status writer activation is not configured")
    return controller.number(int(value))


def workflow_activation(document, writer):
    activation = document.get("env", {}).get(ACTIVATION_ENV)
    if ACTIVATION_ENV in writer.get("env", {}) or any(
            ACTIVATION_ENV in step.get("env", {}) for step in writer.get("steps", [])):
        raise controller.EventError("Protected status writer must inherit its pinned activation")
    return activation


def scheduled_job(document):
    permissions = document.get("permissions")
    if not isinstance(permissions, dict) or "write" in permissions.values():
        raise controller.EventError("Protected status workflow must deny default write permissions")
    writer = named_job(list(document["jobs"].values()), WRITER_JOB)
    concurrency = writer.get("concurrency")
    if (writer.get("if") != "${{ github.event_name == 'schedule' }}" or writer.get("uses")
            or not isinstance(concurrency, dict) or set(concurrency) != {"group", "cancel-in-progress"}
            or concurrency["group"] != WRITER_GROUP or concurrency["cancel-in-progress"] is not False):
        raise controller.EventError("Protected status writer lacks its fixed scheduled serialization group")
    return writer, permissions


def verify_seed_workflow(document):
    writer, permissions = scheduled_job(document)
    if workflow_activation(document, writer) != "" or "write" in effective_permissions(writer, permissions).values():
        raise controller.EventError("Protected status seed requires an unactivated read-only writer")
    verify_journal_steps(writer)


def verify_workflow(document):
    writer, permissions = scheduled_job(document)
    owners = [job for job in document["jobs"].values()
              if effective_permissions(job, permissions).get("statuses") == "write"]
    if len(owners) != 1 or owners[0] is not writer:
        raise controller.EventError("Protected status workflow must have exactly one status-writing job")
    verify_journal_steps(writer)
    verify_proof_producer(document)
    activation = workflow_activation(document, writer)
    activation_number(activation)
    return activation


def verify_journal_steps(writer):
    names = (SEED_STEP, STAGE_STEP, MANIFEST_STEP, CURSOR_STEP, COPY_STEP, BACKUP_STEP, APPLY_STEP, RECEIPT_STEP)
    steps = [step_named(writer, name) for name in names]
    seed, stage, manifest, cursor, copy, backup, apply, receipt = steps
    order = list(map(writer["steps"].index, steps))
    if order != sorted(order):
        raise controller.EventError("Protected writer must retain the manifest, cursor, and recovery copy before applying it")
    command = "python3 -E -S -B scripts/reuse_status_drain.py "
    artifact_argument = f'--manifest-artifact-id "${{{MANIFEST_ID_ENV}}}"'
    for step, args, guard in ((seed, "seed-desired", SEED_ONLY), (stage, "plan-desired", ACTIVATED_ONLY),
                              (copy, "copy-desired " + artifact_argument, None),
                              (apply, "apply-desired " + artifact_argument, ACTIVATED_ONLY)):
        if step.get("run") != command + args or step.get("continue-on-error") or step.get("if") != guard:
            raise controller.EventError("Protected status writer step does not use its scheduled drain entry")
    manifest_output = "${{ steps." + MANIFEST_UPLOAD_ID + ".outputs.artifact-id }}"
    if manifest.get("id") != MANIFEST_UPLOAD_ID or any(
            step.get("env", {}).get(MANIFEST_ID_ENV) != manifest_output for step in (copy, apply)):
        raise controller.EventError("Protected writer must copy and apply the exact retained manifest")
    verify_upload(manifest, "reuse-status-drain-manifest", "reuse-status-drain-manifest.json")
    verify_upload(cursor, "reuse-status-pr-cursor", "reuse-status-pr-cursor.json", retention=31)
    verify_upload(backup, "reuse-status-drain-backup", "reuse-status-drain-backup.json", retention=30)
    verify_upload(receipt, "reuse-status-drain-receipt", "reuse-status-drain-receipt.json",
                  guard=ACTIVATED_ONLY, retention=30)


def verify_proof_producer(document):
    permissions = document.get("permissions")
    jobs = list(document["jobs"].values())
    producer = named_job(jobs, proof.PROOF_JOB)
    if (producer.get("if") != "${{ github.event_name == 'schedule' && github.run_attempt == 1 }}"
            or producer.get("uses") or producer.get("continue-on-error")
            or "write" in effective_permissions(producer, permissions).values()):
        raise controller.EventError("Protected positive status proofs must use a read-only producer")
    prepare = step_named(producer, "Analyze the next scheduled proof batch")
    commit = step_named(producer, "Bind analyzed and suppression evidence")
    upload = step_named(producer, proof.PROOF_STEP)
    order = list(map(producer["steps"].index, (prepare, commit, upload)))
    if (order != sorted(order) or "scripts/reuse_status_drain.py prepare-positive-proof" not in prepare.get("run", "")
            or "scripts/reuse_status_drain.py commit-positive-proof" not in commit.get("run", "")
            or any(step.get("if") != ACTIVATED_ONLY or step.get("continue-on-error") for step in (prepare, commit))):
        raise controller.EventError("Protected proof producer must prepare and verify evidence before upload")
    verify_upload(upload, "reuse-status-positive-proof", proof.PROOF_FILE, guard=ACTIVATED_ONLY)


def protected_workflow(source, root):
    revision = policy.immutable_sha(source)
    workflow = controller.git(root, "show", revision + ":" + artifacts.WORKFLOW)
    return parse_workflow(workflow)


def require_ownership(source, root):
    activation = verify_workflow(protected_workflow(source, root))
    if os.environ.get(ACTIVATION_ENV) != activation:
        raise controller.EventError("Protected status writer activation does not match its immutable workflow")


def require_proof_producer(source, root):
    verify_proof_producer(protected_workflow(source, root))
