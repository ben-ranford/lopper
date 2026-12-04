#!/usr/bin/env python3
"""Bind two Git snapshots to the certificate committed to the protected base.

The caller authenticates the protected base and candidate revisions. A matching
receipt identifies source inputs for later benchmark checks.
"""

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path


CERTIFICATE_PATH = b".github/benchmark-transition.json"
SNAPSHOT_DOMAIN = b"lopper-benchmark-snapshot-v1\0"
MAX_LISTING_BYTES = 8 * 1024 * 1024
MAX_CERTIFICATE_BYTES = 16 * 1024
COMMIT_ID = re.compile(r"[0-9a-f]{40}")
SNAPSHOT_DIGEST = re.compile(r"[0-9a-f]{64}")
CERTIFICATE_FIELDS = {"version", "base_snapshot_sha256", "head_snapshot_sha256"}


class TransitionError(ValueError):
    """The supplied revisions or certificate cannot establish source identity."""


@dataclass(frozen=True)
class Snapshot:
    sha256: str
    certificate_oid: str | None


def git_output(repo, *arguments, limit=1024):
    environment = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
    environment.update(
        GIT_CONFIG_NOSYSTEM="1",
        GIT_CONFIG_GLOBAL=os.devnull,
        GIT_GRAFT_FILE=os.devnull,
        GIT_NO_REPLACE_OBJECTS="1",
        GIT_TERMINAL_PROMPT="0",
    )
    with subprocess.Popen(
        ["git", *arguments], cwd=repo, env=environment,
        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
    ) as process:
        result = process.stdout.read(limit + 1)
        if len(result) > limit:
            process.kill()
            raise TransitionError(f"Git {arguments[0]} output exceeds the benchmark evidence limit")
        if process.wait() != 0:
            raise TransitionError(f"Git {arguments[0]} failed while reading benchmark evidence")
        return result


def require_commit(repo, revision):
    if not COMMIT_ID.fullmatch(revision):
        raise TransitionError("benchmark revisions must be full lowercase commit SHAs")
    resolved = git_output(repo, "rev-parse", "--verify", "--end-of-options", f"{revision}^{{commit}}")
    if resolved != revision.encode("ascii") + b"\n":
        raise TransitionError("benchmark revision does not identify the expected commit")


def read_snapshot(repo, revision):
    require_commit(repo, revision)
    listing = git_output(repo, "ls-tree", "-r", "-t", "-z", "--full-tree", revision, limit=MAX_LISTING_BYTES)
    records = listing.split(b"\0")
    if records.pop() != b"":
        raise TransitionError("incomplete Git tree listing")
    digest = hashlib.sha256(SNAPSHOT_DOMAIN)
    certificate_oid = None
    entries = [record.split(b"\t", 1) for record in records]
    for header, path in sorted(entries, key=lambda entry: entry[1]):
        mode, kind, oid = header.split(b" ")
        if path == CERTIFICATE_PATH:
            if mode != b"100644" or kind != b"blob":
                raise TransitionError("benchmark certificate must be a regular non-executable blob")
            certificate_oid = oid.decode("ascii")
            continue
        # The directory's children bind its content. Hashing a tree OID here
        # would indirectly include the certificate in the .github tree.
        item = mode + b" " + kind + b" -" if kind == b"tree" else header
        digest.update(item + b"\t" + path + b"\0")
    return Snapshot(digest.hexdigest(), certificate_oid)


def unique_fields(pairs):
    document = {}
    for key, value in pairs:
        if key in document:
            raise TransitionError("duplicate field in benchmark certificate")
        document[key] = value
    return document


def read_certificate(repo, oid):
    payload = git_output(repo, "cat-file", "blob", oid, limit=MAX_CERTIFICATE_BYTES)
    try:
        document = json.loads(payload.decode("utf-8"), object_pairs_hook=unique_fields)
    except (UnicodeDecodeError, json.JSONDecodeError, RecursionError) as error:
        raise TransitionError("invalid benchmark certificate JSON") from error
    if not isinstance(document, dict) or set(document) != CERTIFICATE_FIELDS:
        raise TransitionError("unexpected benchmark certificate fields")
    if type(document["version"]) is not int or document["version"] != 1:
        raise TransitionError("unsupported benchmark certificate version")
    for name in ("base_snapshot_sha256", "head_snapshot_sha256"):
        if not isinstance(document[name], str) or not SNAPSHOT_DIGEST.fullmatch(document[name]):
            raise TransitionError(f"invalid benchmark certificate field {name}")
    return document


def verify_transition(repo, protected_base, candidate):
    if protected_base == candidate:
        raise TransitionError("benchmark transition requires distinct revisions")
    base = read_snapshot(repo, protected_base)
    head = read_snapshot(repo, candidate)
    if base.certificate_oid is None:
        raise TransitionError("benchmark certificate is missing from the protected base")
    if head.certificate_oid != base.certificate_oid:
        raise TransitionError("candidate must retain the protected benchmark certificate")
    try:
        git_output(repo, "merge-base", "--is-ancestor", protected_base, candidate)
    except TransitionError as error:
        raise TransitionError("protected benchmark base must be an ancestor of the candidate") from error
    reviewed = read_certificate(repo, base.certificate_oid)
    if reviewed["base_snapshot_sha256"] != base.sha256:
        raise TransitionError("protected base snapshot differs from the benchmark certificate")
    if reviewed["head_snapshot_sha256"] != head.sha256:
        raise TransitionError("candidate snapshot differs from the benchmark certificate")
    return {
        "base_commit": protected_base,
        "head_commit": candidate,
        "certificate_oid": base.certificate_oid,
        "base_snapshot_sha256": base.sha256,
        "head_snapshot_sha256": head.sha256,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    snapshot = commands.add_parser("snapshot", help="print the source snapshot identity for review")
    snapshot.add_argument("--repo", type=Path, default=Path("."))
    snapshot.add_argument("revision")
    verify = commands.add_parser("verify", help="check both source snapshots against the base certificate")
    verify.add_argument("--repo", type=Path, default=Path("."))
    verify.add_argument("protected_base")
    verify.add_argument("candidate")
    args = parser.parse_args(argv)
    try:
        if args.command == "snapshot":
            print(read_snapshot(args.repo, args.revision).sha256)
        else:
            print(json.dumps(verify_transition(args.repo, args.protected_base, args.candidate), sort_keys=True))
    except (TransitionError, OSError) as error:
        print(f"Benchmark transition: {error}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
