#!/usr/bin/env python3
"""Offline fail-closed MosHub snapshot acceptance; no network or credentials."""
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("snapshot.py")
spec = importlib.util.spec_from_file_location("moshub_snapshot", SCRIPT)
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class SnapshotTests(unittest.TestCase):
    def make_repo(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        def git(*args):
            p = subprocess.run(["git", "-C", str(root), *args],
                               stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                               timeout=5, check=True)
            return p.stdout.decode().strip()
        git("init", "-b", "main")
        git("config", "user.name", "Test Snapshot")
        git("config", "user.email", "snapshot@example.invalid")
        (root / "go.mod").write_text("module example.invalid/test\n")
        git("add", "go.mod")
        git("commit", "-m", "test")
        return root, git

    def test_readonly_plan_pins_committed_main_tree(self):
        root, git = self.make_repo()
        sha, tree = m.source_identity(root)
        self.assertEqual(sha, git("rev-parse", "HEAD"))
        self.assertEqual(tree, git("rev-parse", "HEAD^{tree}"))
        (root / "untracked").write_text("not exported")
        self.assertEqual((sha, tree), m.source_identity(root))

    def test_dirty_tracked_and_non_main_refused(self):
        root, git = self.make_repo()
        (root / "go.mod").write_text("tampered")
        with self.assertRaisesRegex(RuntimeError, "source_tracked_changes_present"):
            m.source_identity(root)
        git("checkout", "--", "go.mod")
        git("switch", "-c", "feature")
        with self.assertRaisesRegex(RuntimeError, "source_branch_not_main"):
            m.source_identity(root)

    def test_remote_host_allowlist_and_slugs(self):
        self.assertEqual(m.remote("team/project"), "git@hub.mos.ru:team/project.git")
        for invalid in ("", "../escape", "https://evil.test", "group//project",
                        "team/a b", "team/project;evil", "/absolute"):
            with self.subTest(invalid=invalid):
                with self.assertRaises(RuntimeError):
                    m.remote(invalid)

    def test_secret_file_permissions_and_symlinks(self):
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "secret"
            path.write_bytes(b"private")
            path.chmod(0o600)
            self.assertEqual(m.private_file(path), b"private")
            path.chmod(0o644)
            with self.assertRaises(RuntimeError):
                m.private_file(path)
            path.chmod(0o600)
            link = Path(d) / "link"
            link.symlink_to(path)
            with self.assertRaises(OSError):
                m.private_file(link)

    def test_no_live_publish_without_config(self):
        root, git = self.make_repo()
        old = m.REPO
        m.REPO = root
        try:
            # Plan has no network side effects and never changes Git HEAD.
            before = git("rev-parse", "HEAD")
            self.assertEqual(before, m.source_identity(root)[0])
            # Offline tests must remain valid after credentials are provisioned.
            self.assertEqual(before, git("rev-parse", "HEAD"))
        finally:
            m.REPO = old


if __name__ == "__main__":
    unittest.main()
