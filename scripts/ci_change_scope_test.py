import pathlib
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from scripts import ci_change_scope as scope


def raw(path, status=b"M", old=b"100644", new=b"100644"):
    return b":" + b" ".join((old, new, b"a" * 40, b"b" * 40, status)) + b"\0" + path.encode() + b"\0"


class ScopeTest(unittest.TestCase):
    def test_scope_matrix(self):
        docs = raw("README.md") + raw("docs/guide.md")
        workflow = raw(".github/workflows/scorecard.yml")
        code = raw("internal/app/run.go")
        action = raw("action.yml")
        cases = {
            "docs": docs,
            "workflow": docs + workflow,
            "code": docs + code,
            "action": docs + action + workflow,
            "full": docs + code + workflow,
        }
        for expected, inventory in cases.items():
            with self.subTest(scope=expected):
                self.assertEqual(scope.raw_scope(inventory), expected)

    def test_fail_closed(self):
        for inventory in (
            b"", b"malformed", raw("docs/report-schema.json"), raw("go.mod"),
            raw("scripts/ci_change_scope.py"), raw(".github/workflows/ci.yml"),
            raw(".github/workflows/new.yml"), raw(".github/actions/sync-pr-comment/action.yml"),
            raw(".github/workflows/pr-metadata.yml"), raw("README.md", new=b"120000"),
            raw("README.md", new=b"100755"), raw("README.md", status=b"T"),
            raw("README.md", status=b"R100"), raw("README.md\nother.go"),
        ):
            with self.subTest(inventory=inventory):
                self.assertEqual(scope.raw_scope(inventory), "full")

    def test_additions_deletions_and_cross_scope_renames(self):
        removed_workflow = raw(".github/workflows/scorecard.yml", status=b"D", new=b"000000")
        self.assertEqual(scope.raw_scope(removed_workflow), "full")
        renamed_source = raw("internal/app/code.go", status=b"D", new=b"000000")
        new_doc = raw("README.md", status=b"A", old=b"000000")
        self.assertEqual(scope.raw_scope(renamed_source + new_doc), "code")

    def test_unverified_objects_never_reach_git(self):
        base, head, merge = "a" * 40, "b" * 40, "c" * 40
        with patch.object(scope, "checkout_object") as checkout:
            self.assertEqual(scope.exact_scope("invalid", head, merge), "full")
            checkout.assert_not_called()
        with patch.object(scope, "checkout_object", return_value=merge), patch.object(
                scope, "object_parents", return_value=["d" * 40, head]), patch.object(
                scope, "object_inventory") as inventory:
            self.assertEqual(scope.exact_scope(base, head, merge), "full")
            inventory.assert_not_called()
        with patch.object(scope, "checkout_object", return_value=merge), patch.object(
                scope, "object_parents", return_value=[base, head]), patch.object(
                scope, "object_inventory", return_value=raw("README.md")) as inventory:
            self.assertEqual(scope.exact_scope(base, head, merge), "docs")
            inventory.assert_called_once_with(base, merge)
        with patch("subprocess.check_output") as command:
            with self.assertRaises(ValueError):
                scope.object_inventory("invalid", merge)
            with self.assertRaises(ValueError):
                scope.object_parents("invalid")
            command.assert_not_called()

    def test_exact_commit_pair(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)

            def git(*args):
                return subprocess.check_output(["git", "-C", tmp, *args], stderr=subprocess.DEVNULL).decode().strip()

            git("init", "-q", "-b", "main")
            git("config", "user.email", "test@example.invalid")
            git("config", "user.name", "Scope test")
            (root / "README.md").write_text("base\n")
            git("add", "README.md")
            git("commit", "-qm", "base")
            base = git("rev-parse", "HEAD")
            git("checkout", "-qb", "candidate")
            (root / "README.md").write_text("updated\n")
            git("commit", "-qam", "docs")
            head = git("rev-parse", "HEAD")
            git("checkout", "-q", "main")
            git("merge", "-q", "--no-ff", "candidate")
            merge = git("rev-parse", "HEAD")
            command = ["python3", str(pathlib.Path(scope.__file__).resolve()),
                       "--base", base, "--head", head, "--merge", merge]
            self.assertEqual(subprocess.check_output(command, cwd=tmp).strip(), b"docs")
            git("checkout", "-q", "candidate")
            self.assertEqual(subprocess.check_output(command, cwd=tmp).strip(), b"full")
            self.assertEqual(subprocess.check_output(
                command[:-1] + [head, "--local"], cwd=tmp).strip(), b"docs")
            self.assertEqual(subprocess.check_output(
                command[:-1] + [head], cwd=tmp).strip(), b"full")


if __name__ == "__main__":
    unittest.main()
