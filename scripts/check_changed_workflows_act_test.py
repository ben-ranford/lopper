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
