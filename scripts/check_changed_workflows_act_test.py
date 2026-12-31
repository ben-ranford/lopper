import os
import pathlib
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from scripts import check_changed_workflows_act as act


class ActSelectionTest(unittest.TestCase):
    def test_detects_only_changed_workflows(self):
        def git(*args):
            return subprocess.check_output(["git", *args], stderr=subprocess.DEVNULL).decode().strip()

        with tempfile.TemporaryDirectory() as directory:
            old = pathlib.Path.cwd()
            os.chdir(directory)
            try:
                git("init", "-q")
                git("config", "user.email", "test@example.invalid")
                git("config", "user.name", "Test")
                root = pathlib.Path(".github/workflows")
                root.mkdir(parents=True)
                (root / "changed.yml").write_text("old\n")
                (root / "unchanged.yml").write_text("same\n")
                git("add", ".")
                git("commit", "-qm", "base")
                base = git("rev-parse", "HEAD")
                pathlib.Path("README.md").write_text("docs\n")
                git("add", ".")
                git("commit", "-qm", "docs")
                self.assertEqual(act.changed_workflows(base, git("rev-parse", "HEAD")), [])
                (root / "changed.yml").write_text("edited\n")
                git("add", ".")
                git("commit", "-qm", "workflow")
                self.assertEqual(act.changed_workflows(base, git("rev-parse", "HEAD")),
                                 [".github/workflows/changed.yml"])
            finally:
                os.chdir(old)

    def test_no_workflow_never_invokes_act(self):
        with patch.object(act, "changed_workflows", return_value=[]), patch(
                "shutil.which", side_effect=AssertionError("Act lookup unnecessary")):
            act.exercise("a" * 40, "b" * 40, True)

    def test_hosted_requires_docker_but_local_reports_deferred(self):
        with patch.object(act, "changed_workflows", return_value=[act.CI_WORKFLOW]):
            with patch("shutil.which", return_value=None):
                act.exercise("a" * 40, "b" * 40, False)
                with self.assertRaises(RuntimeError):
                    act.exercise("a" * 40, "b" * 40, True)
            with patch("shutil.which", return_value="/usr/bin/act"), patch.object(
                    act, "local_docker", return_value=None):
                with self.assertRaises(RuntimeError):
                    act.exercise("a" * 40, "b" * 40, True)

    def test_plan_preserves_only_reviewed_dry_run_routes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            snapshot = root / "snapshot"
            command = ["act"]
            env = {}
            workflows = snapshot / ".github/workflows"
            workflows.mkdir(parents=True)
            ordinary = ".github/workflows/scorecard.yml"
            protected = ".github/workflows/protected-controller.yml"
            for path in (ordinary, protected):
                (snapshot / path).write_text("workflow")
            with patch("subprocess.check_output", return_value="0 test Check pull_request"), patch(
                    "subprocess.run") as run, patch.object(act, "linux_direct_runner", return_value=True):
                act.plan_workflow(command, root, snapshot, ordinary, env, "docker")
                act.plan_workflow(command, root, snapshot, protected, env, "docker")
                run.assert_called_once_with(
                    ["act", "--dryrun", "--workflows", ordinary, "pull_request"],
                    cwd=root, env=env, check=True, timeout=300)

    def test_snapshot_preserves_tracked_act_config_and_isolates_invocation(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            source = root / "source"
            source.mkdir()
            config = b"-P ubuntu-latest=catthehacker/ubuntu:act-latest\n--pull=false\n"
            (source / ".actrc").write_bytes(config)
            old = pathlib.Path.cwd()
            os.chdir(source)
            try:
                subprocess.run(["git", "init", "-q"], check=True)
                subprocess.run(["git", "add", ".actrc"], check=True)
                subprocess.run(["git", "-c", "user.name=Test", "-c",
                                "user.email=test@example.invalid", "commit", "-qm", "fixture"], check=True)
                revision = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
                invocation = root / "isolated"
                invocation.mkdir()
                env = act.isolated_environment(invocation, None)
                snapshot = act.checkout(invocation, revision, env)
                self.assertEqual((snapshot / ".actrc").read_bytes(), config)
                self.assertFalse((invocation / ".actrc").exists())
                self.assertEqual(subprocess.check_output(
                    ["git", "-C", str(snapshot), "status", "--porcelain"], env=env), b"")
                cmd = act.act_command("act", invocation, snapshot, invocation / "event.json")
                self.assertEqual(cmd[cmd.index("--directory") + 1], str(snapshot))
            finally:
                os.chdir(old)

    def test_workflow_plans_and_execution_launch_outside_snapshot(self):
        with patch.object(act, "changed_workflows", return_value=[act.CI_WORKFLOW]), patch(
                "shutil.which", return_value="/usr/bin/act"), patch.object(
                act, "local_docker", return_value="unix:///tmp/docker.sock"), patch.object(
                act, "checkout", side_effect=lambda root, revision, env: root / "snapshot"), patch.object(
                act, "plan_workflow") as plan, patch("subprocess.run") as run:
            act.exercise("a" * 40, "b" * 40, True)
            command, root, snapshot, path, env, docker = plan.call_args.args
            self.assertEqual(path, act.CI_WORKFLOW)
            self.assertEqual(snapshot, root / "snapshot")
            run.assert_called_once_with(
                [*command, "--workflows", act.CI_WORKFLOW, "--job", "verify-tests", "pull_request"],
                cwd=root, env=env, check=True, timeout=1800)

    def test_simulation_command_explicitly_excludes_tokens_host_mounts(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {
                "PATH": "/usr/bin:/bin", "GH_TOKEN": "private", "GITHUB_TOKEN": "private",
                "AWS_ACCESS_KEY_ID": "private"}):
            root = pathlib.Path(directory)
            env = act.isolated_environment(root, "unix:///tmp/docker.sock")
            self.assertNotIn("GH_TOKEN", env)
            self.assertNotIn("GITHUB_TOKEN", env)
            self.assertNotIn("AWS_ACCESS_KEY_ID", env)
            command = act.act_command("/usr/bin/act", root, root / "snapshot", root / "event.json")
            self.assertIn("--privileged=false", command)
            self.assertIn("--bind=false", command)
            self.assertIn("GITHUB_TOKEN=synthetic-no-credential", command)
            self.assertEqual(command[command.index("--container-daemon-socket") + 1], "-")
            self.assertEqual(command[command.index("--container-options-policy") + 1], "restrict")
            self.assertNotIn("private", command)
            self.assertEqual(act.events_from_plan(
                "Stage Job ID Job name Events\n0 tests Test workflow pull_request,workflow_dispatch\n"),
                {"pull_request", "workflow_dispatch"})


if __name__ == "__main__":
    unittest.main()
