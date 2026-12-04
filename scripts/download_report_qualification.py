"""Download and authenticate the four measurement archives from this workflow attempt."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import zipfile

from verify_report_qualification import CHANNELS, FILES, require

MAX_BYTES = 16 * 1024 * 1024


def extract(archive, directory, expected):
    with zipfile.ZipFile(archive) as bundle:
        entries = bundle.infolist()
        require(len(entries) == len(expected) and set(bundle.namelist()) == expected, "unexpected archive inventory")
        require(sum(part.file_size for part in entries) <= MAX_BYTES, "unpacked archive exceeds size limit")
        directory.mkdir()
        for part in entries:
            # Only fixed member names selected by the protected verifier may become files.
            with bundle.open(part) as source, (directory / part.filename).open("xb") as output:
                data = source.read(MAX_BYTES + 1)
                require(len(data) == part.file_size, "archive member size differs")
                output.write(data)


def archive_identity(artifact):
    artifact_id = artifact["id"]
    digest = artifact["digest"]
    require(type(artifact_id) is int and artifact_id > 0, "invalid artifact ID")
    require(isinstance(digest, str) and re.fullmatch(r"sha256:[a-f0-9]{64}", digest), "invalid artifact digest")
    require(0 < artifact["size_in_bytes"] <= MAX_BYTES, "archive exceeds size limit")
    return {"artifact_id": artifact_id, "sha256": digest.removeprefix("sha256:")}


def verify_archive(path, directory, files, identity, size):
    require(path.stat().st_size == size, "archive download size differs")
    with path.open("rb") as archive:
        require(hashlib.file_digest(archive, "sha256").hexdigest() == identity["sha256"], "archive digest differs")
        archive.seek(0)
        extract(archive, directory, files)


def file_inventory(root):
    path = root / "measurement-inventory.json"
    require(not path.is_symlink() and path.is_file(), "missing inventory from the hosted API")
    return path.read_bytes()


def collect(args):
    require(args.run_id > 0 and args.attempt > 0, "invalid workflow run or attempt")
    root = Path(os.environ["RUNNER_TEMP"])
    destination = root / "receipts"
    pages = json.loads(file_inventory(root))
    inventory = [artifact for page in pages for artifact in page["artifacts"]]
    if args.extract:
        destination.mkdir()
    receipts = {}
    for channel in CHANNELS:
        for kind, files in (("startup", {"report-startup.json"}), ("allocations", FILES | {"runner.json"})):
            folder = f"report-{kind}-{channel}"
            name = f"{folder}-attempt-{args.attempt}"
            selected = [item for item in inventory if item["name"] == name]
            require(len(selected) == 1 and selected[0]["expired"] is False, f"missing unique live archive {name}")
            artifact = selected[0]
            run = artifact["workflow_run"]
            require(run["id"] == args.run_id and run["head_sha"] == args.base and run["head_branch"] == "main",
                    "unexpected source run for measurement artifact")
            identity = archive_identity(artifact)
            receipts[folder] = identity
            if args.extract:
                path = root / "measurement-archives" / f"{identity['artifact_id']}.zip"
                verify_archive(path, destination / folder, files, identity, artifact["size_in_bytes"])
    require(len({record["artifact_id"] for record in receipts.values()}) == len(receipts), "duplicate artifact ID")
    return receipts


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run-id", type=int, required=True)
    parser.add_argument("--attempt", type=int, required=True)
    parser.add_argument("--base", required=True)
    parser.add_argument("--extract", action="store_true")
    print(json.dumps(collect(parser.parse_args()), indent=2, sort_keys=True))
