"""Classify the exact projected merge tree, never the PR's claimed file list.

Hosted CI loads this program from the immutable base object before running any
candidate code. A missing policy, malformed history or ambiguous path expands
to full verification. The ordinary whole-tree make ci target remains unchanged.
"""
import argparse
import re
import subprocess
import sys

SHA = re.compile(r"[0-9a-f]{40}\Z")
REGULAR = {b"100644", b"100755"}
ABSENT = b"000000"
DOCS = {
    "README.md", "CONTRIBUTING.md", "SECURITY.md", "CODE_OF_CONDUCT.md",
    "ROADMAP.md", "CHANGELOG.md", ".github/PULL_REQUEST_TEMPLATE.md",
}
# Workflow changes affecting verification, release or protected proof require
# full verification. New workflow names also require full verification.
WORKFLOW_ONLY = {
    ".github/workflows/codeql.yml", ".github/workflows/dependency-review.yml",
    ".github/workflows/scorecard.yml",
}
ACTION_ROOTS = ("scripts/github-action/", "internal/githubaction/")


GIT = ["git", "--no-replace-objects", "-c", "core.fsmonitor=false",
       "-c", "core.hooksPath=/dev/null"]


def checkout_object():
    return subprocess.check_output(
        [*GIT, "rev-parse", "--verify", "HEAD"], stderr=subprocess.DEVNULL,
    ).decode().strip()


def object_parents(oid):
    if not SHA.fullmatch(oid):
        raise ValueError("Expected an immutable object ID")
    return subprocess.check_output(
        [*GIT, "show", "-s", "--format=%P", oid, "--"], stderr=subprocess.DEVNULL,
    ).decode().split()


def object_inventory(base_oid, merge_oid):
    if not SHA.fullmatch(base_oid) or not SHA.fullmatch(merge_oid):
        raise ValueError("Expected immutable object IDs")
    return subprocess.check_output(
        [*GIT, "diff-tree", "--no-commit-id", "-r", "--raw", "-z",
         "--no-renames", "--no-ext-diff", "--no-textconv", base_oid, merge_oid, "--"],
        stderr=subprocess.DEVNULL,
    )


def path_scope(path, mode):
    if mode == b"100644" and (path in DOCS or re.fullmatch(r"docs/[A-Za-z0-9_-]+\.md", path)):
        return "docs"
    if path in WORKFLOW_ONLY:
        return "workflow"
    if path.startswith("internal/githubaction/") and path.endswith(".go"):
        if not (path.endswith("_test.go") or path.startswith("internal/githubaction/testdata/")):
            return "full"
    if path == "action.yml" or path.startswith(ACTION_ROOTS):
        return "action"
    if path.startswith(("internal/gitexec/", "internal/testutil/")):
        return "full"
    if path.startswith(("cmd/", "internal/")) and path.endswith(".go"):
        return "code"
    return "full"


def regular_change(old, new, status):
    return (
        (status == b"A" and old == ABSENT and new in REGULAR)
        or (status == b"D" and old in REGULAR and new == ABSENT)
        or (status == b"M" and old == new and new in REGULAR)
    )


def record_scope(header, path_bytes):
    parts = header.split()
    if len(parts) != 5 or not parts[0].startswith(b":"):
        return "full"
    old, new, status = parts[0][1:], parts[1], parts[4]
    if not regular_change(old, new, status):
        return "full"
    try:
        path = path_bytes.decode("utf-8", errors="strict")
    except UnicodeDecodeError:
        return "full"
    if not path or any(ord(char) < 32 or ord(char) == 127 for char in path):
        return "full"
    if path.startswith(".github/workflows/") and status != b"M":
        return "full"
    return path_scope(path, new if new != ABSENT else old)


def raw_scope(raw):
    records = raw.split(b"\0")
    if records.pop() != b"" or not records or len(records) % 2:
        return "full"
    non_docs = {
        record_scope(header, path)
        for header, path in zip(records[::2], records[1::2])
    } - {"docs"}
    if not non_docs:
        return "docs"
    if "full" in non_docs or "code" in non_docs and len(non_docs) > 1:
        return "full"
    return "action" if "action" in non_docs else non_docs.pop()


def exact_scope(base, head, merge, local=False):
    if not all(SHA.fullmatch(sha) for sha in (base, head, merge)):
        return "full"
    try:
        # Git's checked-out synthetic merge has the exact event parents.
        # A checkout on the branch head or a stale base cannot narrow checks.
        merge_oid = checkout_object()
        if merge_oid != merge:
            return "full"
        parents = object_parents(merge_oid)
        if parents != ([base] if local and head == merge else [base, head]):
            return "full"
        # The caller's IDs are only compared, never passed to Git. Use the
        # canonical immutable objects independently observed in the checkout.
        return raw_scope(object_inventory(parents[0], merge_oid))
    except (OSError, subprocess.CalledProcessError, UnicodeError, ValueError):
        return "full"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    parser.add_argument("--merge", required=True)
    parser.add_argument("--local", action="store_true")
    args = parser.parse_args()
    print(exact_scope(args.base, args.head, args.merge, args.local))


if __name__ == "__main__":
    sys.exit(main())
