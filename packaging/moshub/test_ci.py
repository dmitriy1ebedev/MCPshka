"""Offline CI contract checks; never execute Go or a build on the host."""
import importlib.util
import json
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("run_ci", Path(__file__).with_name("run_ci.py"))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class CITests(unittest.TestCase):
    def test_image_matches_go_mod_and_snapshot_only(self):
        root = Path(__file__).resolve().parents[2]
        version = re.search(r"^go (\S+)$", (root / "go.mod").read_text(), re.M)[1]
        yaml = (root / ".gitlab-ci.yml").read_text()
        self.assertIn("MOSHUB_CI_IMAGE: golang:" + version + "-bookworm", yaml)
        self.assertIn("image: $MOSHUB_CI_IMAGE", yaml)
        self.assertIn("if ! id moshub", yaml)
        self.assertIn(r"/^mcpshka-snapshots\/[0-9a-f]{40}$/", yaml)
        self.assertIn("- when: never", yaml)
        self.assertIn("when: always", yaml)
        self.assertIn("tags: [appsechub]", yaml)
        self.assertIn("https://mirror.yandex.ru", yaml)
        self.assertIn("python3 sqlite3", yaml)
        self.assertIn("runuser -u moshub --", yaml)

    def test_offline_image_is_built_off_snapshot_branches(self):
        root = Path(__file__).resolve().parents[2]
        flow = (root / ".gitverse" / "workflows" / "moshub-ci-image.yml").read_text()
        self.assertNotIn("mcpshka-snapshots", flow.split("jobs:")[0].replace("Never on mcpshka-snapshots", ""))
        self.assertIn("secrets.MOSHUB_REGISTRY_TOKEN", flow)
        self.assertIn("--password-stdin", flow)
        build = (root / "packaging" / "moshub" / "ci-image" / "build.sh").read_text()
        self.assertIn('${PLATFORMS:-linux/amd64}', build)

    def test_source_identity(self):
        sha, tree = "a" * 40, "b" * 40
        msg = f"Source-Commit: {sha}\nSource-Tree: {tree}\n"
        self.assertEqual(m.identity("mcpshka-snapshots/" + sha, msg, tree), sha)
        for branch, message, expected in [("main", msg, tree), ("mcpshka-snapshots/" + sha, msg, sha), ("mcpshka-snapshots/" + sha, msg + msg, tree)]:
            with self.assertRaises(ValueError):
                m.identity(branch, message, expected)

    def test_success_failure_timeout_and_digest(self):
        for codes in ([0, 0], [1, 0], [0, 1], [124, 0]):
            with self.subTest(codes=codes), tempfile.TemporaryDirectory() as folder:
                out = Path(folder)
                (out / "mcpshka-linux-arm64").write_bytes(b"fixture binary")
                effects = [subprocess.TimeoutExpired("go", 780) if code == 124 else subprocess.CompletedProcess([], code) for code in codes]
                with patch.object(m.subprocess, "run", side_effect=effects) as run:
                    self.assertEqual(m.run_checks("a" * 40, "b" * 40, out), int(any(codes)))
                report = json.loads((out / "summary.json").read_text())
                self.assertEqual(report["exit_codes"], codes)
                self.assertEqual(report["schema"], "mcpshka.cloud-results/v1")
                self.assertEqual(run.call_args_list[0].args[0], ["go", "test", "-p", "2", "./..."])
                self.assertEqual((out / "mcpshka-linux-arm64.sha256").exists(), codes[1] == 0)
                self.assertEqual(report["source_sha"], "a" * 40)
                self.assertEqual(report["tree"], "b" * 40)

    def test_cloud_build_timeout_preserves_local_default(self):
        path = Path(__file__).resolve().parents[1] / "lab" / "build_matrix.py"
        spec = importlib.util.spec_from_file_location("build_matrix", path)
        matrix = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(matrix)
        with tempfile.TemporaryDirectory() as folder:
            out = Path(folder)
            (out / "mcpshka-linux-arm64").write_bytes(b"fixture")
            with patch.object(matrix, "elf_machine", return_value=183), patch.object(matrix.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)) as run:
                matrix.build_one(out, out, "arm64")
                self.assertEqual(run.call_args.kwargs["timeout"], 180)
                matrix.build_one(out, out, "arm64", 720)
                self.assertEqual(run.call_args.kwargs["timeout"], 720)
        for invalid in ("0", "781"):
            result = subprocess.run(["python3", "-B", str(path), "--timeout", invalid], capture_output=True)
            self.assertEqual(result.returncode, 2)
