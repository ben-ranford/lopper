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
QUALIFICATION_FIELDS = {"repository", "source_base", "source_head", "run_id", "inputs", "channels"}
PROFILE_FIELDS = {
    "base_harness", "head_harness", "default_godebug", "toolchain_sha256", "runner_image", "runner_image_version",
}
PROOF_FIELDS = {"artifact_id", "sha256"}
TOOL_NAMES = {"go", "compile", "link", "asm", "cgo", "cc", "cxx"}
REPORT_PACKAGE = "github.com/ben-ranford/lopper/internal/report"
REPORT_SELECTION = "^(BenchmarkFormatLargeTable)$"
REPORT_INPUT_PATHS = ("go.mod", "go.sum", "internal/report/format_bench_test.go")
REPORT_GO_PROFILE = {
    "GOVERSION": "go1.27.4", "GOOS": "linux", "GOARCH": "amd64",
    "GOHOSTOS": "linux", "GOHOSTARCH": "amd64", "GOAMD64": "v1",
    # With GOENV=off, go env reports an empty configuration-file path.
    "CGO_ENABLED": "1", "GOENV": "", "GOWORK": "off", "GOEXPERIMENT": "",
    "GOFLAGS": "-buildvcs=false -mod=readonly", "GOTOOLCHAIN": "local",
}
REPORT_LINKER_FLAGS = {
    f"-X github.com/ben-ranford/lopper/internal/version.buildChannel={channel}"
    for channel in ("dev", "rolling")
}
HARNESS_FINGERPRINT = re.compile(r"git-hash-object:[0-9a-f]{40}")
CHANNELS = {"stable": "dev", "rolling": "rolling"}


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
    if not isinstance(document, dict):
        raise TransitionError("unexpected benchmark certificate fields")
    version = document.get("version")
    if type(version) is not int or version not in (1, 2):
        raise TransitionError("unsupported benchmark certificate version")
    fields = CERTIFICATE_FIELDS if version == 1 else CERTIFICATE_FIELDS | {"qualification"}
    if set(document) != fields:
        raise TransitionError("unexpected benchmark certificate fields")
    for name in ("base_snapshot_sha256", "head_snapshot_sha256"):
        if not isinstance(document[name], str) or not SNAPSHOT_DIGEST.fullmatch(document[name]):
            raise TransitionError(f"invalid benchmark certificate field {name}")
    return document


def verify_transition(repo, protected_base, candidate, *, require_qualification=False):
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
    if require_qualification:
        require_reviewed_qualification(repo, reviewed)
    return {
        "base_commit": protected_base,
        "head_commit": candidate,
        "certificate_oid": base.certificate_oid,
        "base_snapshot_sha256": base.sha256,
        "head_snapshot_sha256": head.sha256,
    }


def require_reviewed_qualification(repo, certificate):
    if certificate["version"] != 2:
        raise TransitionError("benchmark certificate is missing the independent report qualification")
    proof = certificate["qualification"]
    if not isinstance(proof, dict) or set(proof) != QUALIFICATION_FIELDS or proof["repository"] != "ben-ranford/lopper":
        raise TransitionError("invalid protected report qualification")
    if type(proof["run_id"]) is not int or proof["run_id"] < 1:
        raise TransitionError("invalid report qualification run identity")
    for endpoint in ("base", "head"):
        revision = proof["source_" + endpoint]
        if not isinstance(revision, str):
            raise TransitionError("missing qualification source revision")
        source = read_snapshot(repo, revision)
        if source.sha256 != certificate[endpoint + "_snapshot_sha256"]:
            raise TransitionError(f"reviewed report source {endpoint} differs from the admitted snapshot")
    if proof["source_base"] == proof["source_head"]:
        raise TransitionError("report qualification requires distinct source revisions")
    git_output(repo, "merge-base", "--is-ancestor", proof["source_base"], proof["source_head"])
    validate_qualification_inputs(proof)
    for path, oid in proof["inputs"].items():
        if any(committed_file(repo, proof[f"source_{side}"], path) != oid for side in ("base", "head")):
            raise TransitionError(f"reviewed report source workload differs: {path}")
    return proof


def validate_qualification_inputs(proof):
    inputs, channels = proof["inputs"], proof["channels"]
    if not isinstance(inputs, dict) or set(inputs) != set(REPORT_INPUT_PATHS):
        raise TransitionError("invalid report qualification workload")
    if any(not isinstance(oid, str) or not COMMIT_ID.fullmatch(oid) for oid in inputs.values()):
        raise TransitionError("invalid report qualification workload blob")
    if not isinstance(channels, dict) or set(channels) != set(CHANNELS):
        raise TransitionError("report qualification requires stable and rolling evidence")
    ids, digests = set(), set()
    for channel in channels.values():
        for artifact in validate_channel(channel):
            ids.add(artifact["artifact_id"])
            digests.add(artifact["sha256"])
    if len(ids) != 4 or len(digests) != 4:
        raise TransitionError("report qualification artifacts must be distinct")


def validate_channel(channel):
    if not isinstance(channel, dict) or set(channel) != PROFILE_FIELDS | {"startup", "allocations"}:
        raise TransitionError("invalid report qualification channel")
    for name in ("base_harness", "head_harness"):
        if not isinstance(channel[name], str) or not HARNESS_FINGERPRINT.fullmatch(channel[name]):
            raise TransitionError("invalid report qualification harness")
    if not isinstance(channel["default_godebug"], str) or not re.fullmatch(r"[A-Za-z0-9_,=.-]*", channel["default_godebug"]):
        raise TransitionError("invalid report qualification GODEBUG defaults")
    image_version = channel["runner_image_version"]
    if channel["runner_image"] != "ubuntu26" or not isinstance(image_version, str) or not re.fullmatch(r"[0-9.]+", image_version):
        raise TransitionError("invalid report qualification runner image")
    tools = channel["toolchain_sha256"]
    if not isinstance(tools, dict) or set(tools) != TOOL_NAMES or any(not valid_digest(value) for value in tools.values()):
        raise TransitionError("invalid report qualification toolchain digests")
    artifacts = (channel["startup"], channel["allocations"])
    for artifact in artifacts:
        validate_qualification_artifact(artifact)
    return artifacts


def validate_qualification_artifact(artifact):
    if not isinstance(artifact, dict) or set(artifact) != PROOF_FIELDS:
        raise TransitionError("invalid report qualification artifact")
    if type(artifact["artifact_id"]) is not int or artifact["artifact_id"] < 1:
        raise TransitionError("invalid report qualification artifact identity")
    if not valid_digest(artifact["sha256"]):
        raise TransitionError("invalid report qualification artifact digest")


def valid_digest(value):
    return isinstance(value, str) and SNAPSHOT_DIGEST.fullmatch(value) and value != "0" * 64


def report_tools(go, tool_directory):
    if not go or not Path(go).is_absolute() or not isinstance(tool_directory, str) or not Path(tool_directory).is_absolute():
        raise TransitionError("report benchmark toolchain paths must be absolute")
    root = Path(tool_directory)
    tools = {name: root / name for name in ("compile", "link", "asm", "cgo")}
    tools.update({"go": Path(go), "cc": Path("/usr/bin/gcc"), "cxx": Path("/usr/bin/g++")})
    result = {}
    for name, executable in tools.items():
        with executable.open("rb") as source:
            result[name] = hashlib.file_digest(source, "sha256").hexdigest()
    return result


def qualify_report_inputs(repo, args, receipt, directories):
    certificate = read_certificate(repo, receipt["certificate_oid"])
    qualification = require_reviewed_qualification(repo, certificate)
    channel = next(name for name, value in CHANNELS.items() if args.linker_flags.endswith("=" + value))
    selected = qualification["channels"][channel]
    if directories[0] != directories[1]:
        raise TransitionError("report benchmark Go tool directories differ")
    receipt["toolchain_sha256"] = report_tools(args.go_bin, directories[0])
    receipt["runner_image"] = args.runner_image
    receipt["runner_image_version"] = args.runner_image_version
    if receipt["report_inputs"] != qualification["inputs"] or any(
        selected[key] != receipt[key] for key in PROFILE_FIELDS
    ):
        raise TransitionError("live report workload or profile differs from the independent qualification")
    receipt["qualification_run"] = qualification["run_id"]
    receipt["qualification_channel"] = channel
    receipt["qualification_artifacts"] = {key: selected[key] for key in ("startup", "allocations")}


def committed_file(repo, revision, path):
    entry = git_output(repo, "ls-tree", "-z", "--full-tree", revision, "--", path)
    match = re.fullmatch(rb"100644 blob ([0-9a-f]{40})\t" + re.escape(path.encode("ascii")) + rb"\0", entry)
    if match is None:
        raise TransitionError(f"missing regular committed report input {path}")
    return match[1].decode("ascii")


def verify_report_inputs(repo, args):
    if (args.package, args.selection, args.count, args.duration) != (REPORT_PACKAGE, REPORT_SELECTION, "3", "200ms"):
        raise TransitionError("unsupported report benchmark invocation")
    if args.linker_flags not in REPORT_LINKER_FLAGS:
        raise TransitionError("unsupported report benchmark linker flags")
    if not all(HARNESS_FINGERPRINT.fullmatch(item) for item in (args.base_harness, args.head_harness)):
        raise TransitionError("invalid report benchmark harness fingerprint")
    receipt = verify_transition(repo, args.protected_base, args.candidate)
    inputs = {}
    for path in REPORT_INPUT_PATHS:
        oid = committed_file(repo, args.protected_base, path)
        if committed_file(repo, args.candidate, path) != oid:
            raise TransitionError(f"reviewed report input changed: {path}")
        inputs[path] = oid
    if args.base_godebug != args.head_godebug or not re.fullmatch(r"[A-Za-z0-9_,=.-]*", args.base_godebug):
        raise TransitionError("report test binary GODEBUG defaults differ or are invalid")
    directories = []
    for profile in (args.base_go_profile, args.head_go_profile):
        values = json.loads(profile, object_pairs_hook=unique_fields)
        if not isinstance(values, dict):
            raise TransitionError("invalid report benchmark Go profile")
        directories.append(values.pop("GOTOOLDIR", None))
        if values != REPORT_GO_PROFILE:
            raise TransitionError("unsupported report benchmark Go profile")
    result = {
        **receipt,
        "report_inputs": inputs,
        "benchmark_package": args.package,
        "benchmark_selection": args.selection,
        "benchmark_count": args.count,
        "benchmark_duration": args.duration,
        "base_harness": args.base_harness,
        "head_harness": args.head_harness,
        "linker_flags": args.linker_flags,
        "default_godebug": args.base_godebug,
        "go_profile": REPORT_GO_PROFILE,
    }
    if args.admit:
        qualify_report_inputs(repo, args, result, directories)
    return result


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
    verify.add_argument("--require-qualification", action="store_true")
    report = commands.add_parser("report-inputs", help="bind the report workload and Go configuration for review")
    report.add_argument("--repo", type=Path, default=Path("."))
    report.add_argument("protected_base")
    report.add_argument("candidate")
    report.add_argument("--package", required=True)
    report.add_argument("--selection", required=True)
    report.add_argument("--count", required=True)
    report.add_argument("--duration", required=True)
    report.add_argument("--base-harness", required=True)
    report.add_argument("--head-harness", required=True)
    report.add_argument("--linker-flags", required=True)
    report.add_argument("--base-godebug", required=True)
    report.add_argument("--head-godebug", required=True)
    report.add_argument("--base-go-profile", required=True)
    report.add_argument("--head-go-profile", required=True)
    report.add_argument("--go-bin")
    report.add_argument("--runner-image")
    report.add_argument("--runner-image-version")
    report.add_argument("--admit", action="store_true")
    args = parser.parse_args(argv)
    try:
        if args.command == "snapshot":
            print(read_snapshot(args.repo, args.revision).sha256)
        elif args.command == "report-inputs":
            print(json.dumps(verify_report_inputs(args.repo, args), sort_keys=True))
        else:
            print(json.dumps(verify_transition(
                args.repo, args.protected_base, args.candidate, require_qualification=args.require_qualification,
            ), sort_keys=True))
    except (TransitionError, OSError, json.JSONDecodeError, RecursionError) as error:
        print(f"Benchmark transition: {error}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
