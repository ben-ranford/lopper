"""Download and authenticate the four measurement archives from this workflow attempt."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tempfile
import zipfile

from verify_report_qualification import CHANNELS, FILES, require

REPOSITORY = "ben-ranford/lopper"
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


def download(artifact, destination, files):
    artifact_id = artifact["id"]
    digest = artifact["digest"]
    require(type(artifact_id) is int and artifact_id > 0, "invalid artifact ID")
    require(isinstance(digest, str) and re.fullmatch(r"sha256:[a-f0-9]{64}", digest), "invalid artifact digest")
    require(0 < artifact["size_in_bytes"] <= MAX_BYTES, "archive exceeds size limit")
    with tempfile.TemporaryFile() as archive:
        subprocess.run(["gh", "api", f"repos/{REPOSITORY}/actions/artifacts/{artifact_id}/zip"],
                       stdout=archive, check=True, timeout=120)
        require(archive.tell() == artifact["size_in_bytes"], "archive download size differs")
        archive.seek(0)
        require("sha256:" + hashlib.file_digest(archive, "sha256").hexdigest() == digest, "archive digest differs")
        archive.seek(0)
        extract(archive, destination, files)
    return {"artifact_id": artifact_id, "sha256": digest.removeprefix("sha256:")}


def collect(args):
    require(args.run_id > 0 and args.attempt > 0, "invalid workflow run or attempt")
    pages = json.loads(subprocess.check_output([
        "gh", "api", "--paginate", "--slurp", f"repos/{REPOSITORY}/actions/runs/{args.run_id}/artifacts?per_page=100",
    ], timeout=120))
    inventory = [artifact for page in pages for artifact in page["artifacts"]]
    args.destination.mkdir()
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
            receipts[folder] = download(artifact, args.destination / folder, files)
    return receipts


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run-id", type=int, required=True)
    parser.add_argument("--attempt", type=int, required=True)
    parser.add_argument("--base", required=True)
    parser.add_argument("--destination", type=Path, required=True)
    print(json.dumps(collect(parser.parse_args()), indent=2, sort_keys=True))
