import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import auto_deploy as deploy


class Checks(unittest.TestCase):
    def setUp(self):
        success = dict(status="completed", conclusion="success", head_sha="abc")
        self.workflow = dict(success, path=".github/workflows/ci.yml",
                             event="push", head_branch="main")
        self.check = dict(success, app={"slug": "github-actions"}, name="ci")
        self.status = dict(total_count=0, state="pending")
        self.checks = dict(total_count=1, check_runs=[self.check])

    def passed(self):
        workflows = dict(total_count=1, workflow_runs=[self.workflow])
        with patch.object(deploy, "api", side_effect=[workflows, self.status, self.checks]):
            return deploy.ci_passed("abc")

    def test_ci_required_for_exact_main_push(self):
        self.assertTrue(self.passed())
        for field, value in (("event", "pull_request"), ("head_sha", "other"),
                             ("status", "queued"), ("conclusion", "failure")):
            with patch.dict(self.workflow, {field: value}):
                self.assertFalse(self.passed())

    def test_all_checks_required(self):
        with patch.dict(self.status, total_count=1):
            self.assertFalse(self.passed())
        with patch.dict(self.checks, total_count=2):
            self.assertFalse(self.passed())
        for change in (dict(status="in_progress"), dict(conclusion="failure"),
                       dict(name="other")):
            with patch.dict(self.check, change):
                self.assertFalse(self.passed())

    def test_health_requires_both_endpoints(self):
        for bad in ("local", "public"):
            def fake_run(*args, **kwargs):
                if args[0] == "docker":
                    return "172.23.0.2"
                endpoint = "public" if args[-1].startswith("https") else "local"
                return '{"status":"ok"}\n' + ("503" if endpoint == bad else "200")

            with patch.object(deploy, "run", fake_run), patch("time.sleep"):
                with self.assertRaises(RuntimeError):
                    deploy.rebuild()


class Release(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(tmp.name)
        Path("origin").mkdir()
        self.origin("init", "-b", "main", ".")
        self.origin("config", "user.email", "test@example.org")
        self.origin("config", "user.name", "Test")
        self.before = self.commit("docker-compose.yaml")
        deploy.run("git", "clone", "origin", "src")
        Path("docker-compose.yaml").write_text("initial")
        self.build = self.mock("rebuild")
        self.ci = self.mock("ci_passed")

    def mock(self, name):
        p = patch.object(deploy, name)
        self.addCleanup(p.stop)
        return p.start()

    def origin(self, *args):
        return deploy.run("git", "-C", "origin", *args)

    def commit(self, name, content="initial"):
        Path("origin", name).write_text(content)
        self.origin("add", name)
        self.origin("-c", "commit.gpgsign=false", "commit", "-m", "release")
        return self.origin("rev-parse", "HEAD")

    def test_no_change_and_compose_stop_before_ci(self):
        deploy.deploy()
        self.commit("docker-compose.yaml", "changed")
        with self.assertRaisesRegex(SystemExit, "Compose"):
            deploy.deploy()
        self.ci.assert_not_called()
        self.build.assert_not_called()

    def test_pending_then_new_push_during_ci(self):
        checked = self.commit("first")
        self.ci.return_value = False
        deploy.deploy()
        self.build.assert_not_called()
        self.assertEqual(deploy.git("rev-parse", "HEAD"), self.before)
        self.ci.side_effect = lambda sha: bool(self.commit("second"))
        deploy.deploy()
        self.ci.assert_called_with(checked)
        self.assertEqual(deploy.git("rev-parse", "HEAD"), checked)
        self.build.assert_called_once()

    def test_failed_release_rolls_back_and_pauses(self):
        self.commit("first")
        self.build.side_effect = [subprocess.CalledProcessError(1, "compose"), None]
        with self.assertRaisesRegex(SystemExit, "rollback complete"):
            deploy.deploy()
        self.assertEqual(deploy.git("rev-parse", "HEAD"), self.before)
        self.assertEqual(self.build.call_count, 2)
        with self.assertRaisesRegex(SystemExit, "clean and on main"):
            deploy.deploy()

    def test_failed_rollback_retains_previous_commit(self):
        self.commit("first")
        self.build.side_effect = RuntimeError("unhealthy")
        with self.assertRaises(RuntimeError):
            deploy.deploy()
        self.assertEqual(deploy.PENDING.read_text().strip(), self.before)
        with self.assertRaisesRegex(SystemExit, "interrupted"):
            deploy.deploy()
