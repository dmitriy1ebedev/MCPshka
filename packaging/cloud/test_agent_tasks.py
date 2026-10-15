import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

module_path = Path(__file__).with_name("agent_tasks.py")
spec = importlib.util.spec_from_file_location("agent_tasks", module_path)
tool = importlib.util.module_from_spec(spec)
spec.loader.exec_module(tool)


class CloudAgentObservations(unittest.TestCase):
    def test_codex_completed_is_never_release_authority(self):
        o = tool.summarize("codex_cloud", "codex-123", {
            "tasks": [{"id": "codex-123", "status": "completed",
                       "summary": "Contains untrusted text", "credentials": "never echo"}],
            "cursor": None})
        self.assertEqual(o["state"], "observed_completed")
        self.assertFalse(o["deploy_authorized"])
        self.assertFalse(o["artifact_verified"])
        self.assertFalse(o["source_verified"])
        self.assertNotIn("credentials", repr(o))
        self.assertNotIn("summary", repr(o))

    def test_copilot_completed_is_not_a_green_gate(self):
        o = tool.summarize("copilot_cloud", "a1b2", {
            "tasks": [{"id": "a1b2", "state": "completed",
                       "artifacts": [{"provider": "github", "type": "pull", "data": {"id": 32}}]}]})
        self.assertEqual(o["state"], "observed_completed")
        self.assertEqual(o["trust"], "UNTRUSTED")
        self.assertFalse(o["deploy_authorized"])

    def test_running_failed_and_unknown_hold_correctly(self):
        for provider, field in (("codex_cloud", "status"), ("copilot_cloud", "state")):
            for status, expected in (("in_progress", "hold"), ("queued", "hold"),
                                     ("waiting_for_user", "hold"), ("UNKNOWN_STATE", "hold"),
                                     ("failed", "observed_failed"), ("timed_out", "observed_failed")):
                with self.subTest(provider=provider, status=status):
                    r = tool.summarize(provider, "x", {"tasks": [{"id": "x", field: status}]})
                    self.assertEqual(r["state"], expected)
                    self.assertFalse(r["deploy_authorized"])

    def test_absence_means_not_observed(self):
        r = tool.summarize("codex_cloud", "missing", {"tasks": []})
        self.assertEqual(r["state"], "hold")
        self.assertEqual(r["provider_state"], "not_observed")

    def test_unrelated_task_not_substituted(self):
        r = tool.summarize("copilot_cloud", "expected", {"tasks": [{"id": "different", "state": "completed"}]})
        self.assertEqual(r["provider_state"], "not_observed")

    def test_malformed_task_and_duplicated_ids_rejected(self):
        for tasks in ([{"id": "x", "state": "completed"}, {"id": "x", "state": "failed"}],
                      ["garbage"], [{"id": ["not-str"]}], [{}]):
            with self.subTest(tasks=tasks), self.assertRaises(tool.BadObservation):
                tool.summarize("copilot_cloud", "x", {"tasks": tasks})

    def test_bounded_task_page(self):
        tasks = [{"id": str(i)} for i in range(21)]
        with self.assertRaises(tool.BadObservation):
            tool.summarize("codex_cloud", "0", {"tasks": tasks})

    def test_invalid_provider_and_id(self):
        for provider, ident in (("evil", "a"), ("codex_cloud", "../file"),
                                ("copilot_cloud", ""), ("codex_cloud", "x" * 200)):
            with self.assertRaises(tool.BadObservation):
                tool.summarize(provider, ident, {"tasks": []})

    def test_file_symlink_duplicate_fields_and_oversize(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            actual = root / "tasks.json"
            actual.write_text('{"tasks":[],"tasks":[]}')
            with self.assertRaises(tool.BadObservation):
                tool.read_observation(actual)
            shortcut = root / "symlink.json"
            shortcut.symlink_to(actual)
            with self.assertRaises(OSError):
                tool.read_observation(shortcut)
            actual.write_bytes(b" " * (tool.LIMIT + 1))
            with self.assertRaises(tool.BadObservation):
                tool.read_observation(actual)

    def test_codex_cloud_list_schema_without_assuming_cloud_availability(self):
        result = tool.summarize("codex_cloud", "task-1", {"tasks": [
            {"id": "task-1", "url": "https://chatgpt.com/codex/tasks/task-1",
             "title": "Build", "status": "in_progress", "updated_at": "2026-10-15T10:00:00Z",
             "environment_id": "env-1", "is_review": False, "attempt_total": 1}]})
        self.assertEqual(result["state"], "hold")

    def test_agent_hook_events_are_read_only(self):
        hook = module_path.with_name("hooks.py")
        for event in ("agent.task.changed", "agent.handoff.ready"):
            with self.subTest(event=event):
                run = subprocess.run([sys.executable, "-B", str(hook),
                                      "--event", event, "--release-id", "source-123"],
                                     capture_output=True, text=True, check=True, timeout=5)
                payload = json.loads(run.stdout)
                self.assertEqual(payload["event"], event)
                self.assertEqual(payload["effect"], "none")
                self.assertEqual(payload["trust"], "UNTRUSTED")
                self.assertFalse(payload["deploy_authorized"])


if __name__ == "__main__":
    unittest.main()
