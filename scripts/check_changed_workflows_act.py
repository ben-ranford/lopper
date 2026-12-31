"""Plan changed workflows with Act; execute only the Linux CI test lane.

There is no token, user config, Docker socket mount, host volume, or service
credential in the Act environment. Hosted Linux still has the native CI gates;
an Act plan cannot qualify protected, privileged, Windows or macOS execution.
"""
import argparse
import json
import os
import pathlib
import re
import shutil
import subprocess
import tempfile

WORKFLOW = re.compile(r"\.github/workflows/[A-Za-z0-9_.-]+\.ya?ml\Z")
SHA = re.compile(r"[0-9a-f]{40}\Z")
CI_WORKFLOW = ".github/workflows/ci.yml"
CI_TESTS = ".github/workflows/ci-tests.yml"
# Only these known ordinary workflows have direct, isolated Linux dry-run
# semantics. Publishing, protected controllers, and dynamic/reusable workflows
# are planned only; their real hosted proof remains authoritative.
DRY_RUN_WORKFLOWS = {
    ".github/workflows/codeql.yml", ".github/workflows/dependency-review.yml",
    ".github/workflows/scorecard.yml",
}
RUNNER_IMAGE = ("ubuntu-latest=catthehacker/ubuntu@sha256:"
                "91d0b023de715ceed915c2a5db13508ad89d5549c5543cc73e1028a4e50f26a8")


def changed_workflows(base, head):
    if not SHA.fullmatch(base) or not SHA.fullmatch(head):
        raise ValueError("Expected full immutable base/head object IDs")
    raw = subprocess.check_output(
        ["git", "--no-replace-objects", "diff-tree", "--no-commit-id", "-r",
         "--name-only", "-z", "--no-renames", base, head, "--", ".github/workflows/"])
    paths = []
    for entry in raw.split(b"\0"):
        if not entry:
            continue
        path = entry.decode("utf-8", errors="strict")
        if WORKFLOW.fullmatch(path):
            paths.append(path)
        elif path.endswith((".yaml", ".yml")):
            raise ValueError("Unexpected workflow filename; use a simple workflow path")
    return sorted(set(paths))


def events_from_plan(plan):
    events = set()
    for line in plan.splitlines():
        if re.match(r"^\d+\s", line):
            tail = line.split()[-1]
            if re.fullmatch(r"[a-z_]+(?:,[a-z_]+)*", tail):
                events.update(tail.split(","))
    return events


def linux_direct_runner(snapshot, path, env):
    # A reusable, native-only, matrix, or expression-selected runner is still
    # planned, but is not assumed executable via an Ubuntu container.
    program = """require 'yaml'
document = YAML.safe_load(File.read(ARGV.fetch(0)), aliases: true)
jobs = document.fetch('jobs')
puts jobs.values.any? { |job| job['runs-on'] == 'ubuntu-latest' }
"""
    output = subprocess.check_output(
        ["ruby", "-e", program, str(snapshot / path)], env=env, text=True)
    return output.strip() == "true"


def chosen_event(events):
    return next((event for event in ("pull_request", "workflow_dispatch", "push")
                 if event in events), None)


def local_docker():
    docker = shutil.which("docker")
    if not docker:
        return None
    result = subprocess.run([docker, "info", "--format", "{{.OSType}}"],
                            capture_output=True, text=True, check=False, timeout=20)
    if result.returncode or result.stdout.strip() != "linux":
        return None
    endpoint = os.environ.get("DOCKER_HOST")
    if not endpoint:
        result = subprocess.run([docker, "context", "inspect", "--format",
                                 "{{.Endpoints.docker.Host}}"],
                                capture_output=True, text=True, check=False, timeout=20)
        endpoint = result.stdout.strip() if result.returncode == 0 else ""
    return endpoint if endpoint.startswith("unix://") else None


def isolated_environment(root, docker):
    env = {
        "PATH": os.environ["PATH"],
        "HOME": str(root), "XDG_CONFIG_HOME": str(root),
        "XDG_CACHE_HOME": str(root / "cache"),
        "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
        "GIT_TERMINAL_PROMPT": "0", "NO_COLOR": "1",
    }
    if docker:
        env["DOCKER_HOST"] = docker
    return env


def checkout(root, revision, env):
    source = pathlib.Path.cwd()
    snapshot = root / "snapshot"
    snapshot.mkdir()
    for args in (
        ("init", "-q"),
        ("-c", "protocol.file.allow=always", "fetch", "-q", "--no-tags", str(source), revision),
        ("-c", "core.hooksPath=/dev/null", "checkout", "-q", "--detach", revision),
        ("remote", "add", "origin", "https://github.com/ben-ranford/lopper.git"),
    ):
        subprocess.run(["git", "-C", str(snapshot), *args], env=env, check=True)
    # Preserve the exact tracked tree, including .actrc: the nested test
    # suite reads it. Act's invocation directory is isolated separately.
    return snapshot


def act_command(act, root, snapshot, fixture):
    # Act v0.2.99 reads project configuration from its invocation cwd,
    # not --directory. All callers launch in the clean root; the snapshot
    # is only the workdir and must remain intact for the tests it contains.
    empty = root / "empty"
    empty.touch()
    return [
        act, "--directory", str(snapshot), "--eventpath", str(fixture),
        "--container-daemon-socket", "-", "--container-options-policy", "restrict",
        "--privileged=false", "--bind=false", "--reuse=false",
        "--secret-file", str(empty), "--env-file", str(empty),
        "--var-file", str(empty), "--input-file", str(empty),
        "--secret", "GITHUB_TOKEN=synthetic-no-credential",
        "--platform", RUNNER_IMAGE, "--pull=true", "--strict",
    ]


def plan_workflow(command, root, snapshot, path, env, docker):
    target = snapshot / path
    if not target.exists():
        print(f"Act not applicable to deleted workflow: {path}")
        return
    if not target.is_file() or target.is_symlink():
        raise RuntimeError("Act workflow must be a regular file")
    print(f"Act plan for {path}", flush=True)
    plan = subprocess.check_output(
        [*command, "--list", "--workflows", path],
        cwd=root, env=env, text=True, timeout=90)
    print(plan, end="")
    events = events_from_plan(plan)
    if not events:
        raise RuntimeError(f"No Act plan for {path}")
    event = chosen_event(events)
    if docker and event and path in DRY_RUN_WORKFLOWS and linux_direct_runner(snapshot, path, env):
        # Dry-run only: other workflows may publish, mutate GitHub state
        # or require protected workflow event semantics.
        subprocess.run([*command, "--dryrun", "--workflows", path, event],
                       cwd=root, env=env, check=True, timeout=300)
    elif path != CI_WORKFLOW:
        print(f"Act plan only: {path} requires caller, protected, dynamic or native event semantics.")


def exercise(base, head, strict):
    paths = changed_workflows(base, head)
    if not paths:
        print("Act not applicable: no changed workflow files.")
        return
    act = shutil.which("act")
    if not act:
        if strict:
            raise RuntimeError("Act is required for changed-workflow CI")
        print("Act unavailable locally; changed-workflow simulation deferred to hosted CI.")
        return
    docker = local_docker()
    if not docker and strict:
        raise RuntimeError("A local Linux Docker engine is required for changed-workflow CI")

    with tempfile.TemporaryDirectory(prefix="lopper-act-") as directory:
        root = pathlib.Path(directory)
        env = isolated_environment(root, docker)
        snapshot = checkout(root, head, env)
        fixture = root / "event.json"
        fixture.write_text(json.dumps({
            "act": True, "action": "edited",
            "repository": {"full_name": "ben-ranford/lopper", "default_branch": "main"},
            "pull_request": {
                "number": 1, "title": "chore(ci): local workflow fixture", "body": "",
                "user": {"login": "local-fixture"},
                "head": {"sha": head, "ref": "ci-scope"},
                "base": {"sha": base, "ref": "main"},
            },
        }))
        command = act_command(act, root, snapshot, fixture)
        for path in paths:
            plan_workflow(command, root, snapshot, path, env, docker)

        if not docker:
            print("Act plans completed; Docker unavailable locally, so execution is deferred to hosted CI.")
        elif CI_WORKFLOW in paths or CI_TESTS in paths:
            print("Act executing the edited Linux verification test lane (synthetic PR).", flush=True)
            subprocess.run([*command, "--workflows", CI_WORKFLOW, "--job", "verify-tests", "pull_request"],
                           cwd=root, env=env, check=True, timeout=1800)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    parser.add_argument("--require", action="store_true")
    args = parser.parse_args()
    exercise(args.base, args.head, args.require)


if __name__ == "__main__":
    main()
