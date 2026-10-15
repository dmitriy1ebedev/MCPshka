import importlib.util
from pathlib import Path
import os
import subprocess
import tempfile
import unittest

sp = importlib.util.spec_from_file_location("source_digest", Path(__file__).with_name("source_digest.py"))
module = importlib.util.module_from_spec(sp)
sp.loader.exec_module(module)

class SourceDigestTests(unittest.TestCase):
    def run_git(self, root, *args):
        subprocess.run(["git", *args], cwd=root, check=True, stdout=subprocess.DEVNULL,
                       stderr=subprocess.DEVNULL)
    def test_parent_history_and_docs_do_not_change_digest(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            self.run_git(root, "init", "-q")
            self.run_git(root, "config", "user.name", "Test")
            self.run_git(root, "config", "user.email", "test@example.invalid")
            (root / "go.mod").write_text("module example.com/dummy\n\ngo 1.23\n")
            (root / "internal").mkdir()
            (root / "internal" / "a.go").write_text("package internal\n")
            self.run_git(root, "add", ".")
            self.run_git(root, "commit", "-qm", "initial")
            first = module.source_digest(root)
            (root / "README.md").write_text("docs only")
            self.run_git(root, "add", ".")
            self.run_git(root, "commit", "-qm", "docs")
            second = module.source_digest(root)
            self.assertEqual(first["source_digest"], second["source_digest"])
            (root / ".github" / "workflows").mkdir(parents=True)
            (root / ".github" / "workflows" / "ci.yml").write_text("name: test")
            self.run_git(root, "add", ".")
            self.run_git(root, "commit", "-qm", "ci")
            ci = module.source_digest(root)
            self.assertNotEqual(second["source_digest"], ci["source_digest"])
            (root / "skills" / "cloud-agent-handoff").mkdir(parents=True)
            (root / "skills" / "cloud-agent-handoff" / "SKILL.md").write_text("name: pinned")
            self.run_git(root, "add", ".")
            self.run_git(root, "commit", "-qm", "skill")
            skill = module.source_digest(root)
            self.assertNotEqual(ci["source_digest"], skill["source_digest"])
            (root / "internal" / "a.go").write_text("package internal\n// changed\n")
            self.run_git(root, "add", ".")
            self.run_git(root, "commit", "-qm", "code")
            self.assertNotEqual(second["source_digest"], module.source_digest(root)["source_digest"])
    def test_uncommitted_changes_do_not_contaminate_digest(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            self.run_git(root, "init", "-q")
            self.run_git(root, "config", "user.name", "Test")
            self.run_git(root, "config", "user.email", "test@example.invalid")
            (root / "go.mod").write_text("module x\n\ngo 1.23\n")
            self.run_git(root, "add", ".")
            self.run_git(root, "commit", "-qm", "source")
            old = module.source_digest(root)["source_digest"]
            (root / "go.mod").write_text("changed")
            self.assertEqual(old, module.source_digest(root)["source_digest"])

if __name__ == "__main__":
    unittest.main()
