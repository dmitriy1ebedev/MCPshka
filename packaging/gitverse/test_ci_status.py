#!/usr/bin/env python3
"""Offline GitVerse provider observation and negative acceptance."""
import importlib.util
import pathlib
import unittest

spec = importlib.util.spec_from_file_location("gvci", pathlib.Path(__file__).with_name("ci_status.py"))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)
BRANCH = "mcpshka-snapshots/" + "a" * 40
SHA = "b" * 40


def result(state="completed", conclusion=None, head=SHA, branch=BRANCH,
           ident=42, event="push", include_conclusion=False):
    run = {"id": ident, "ref": "refs/heads/" + branch, "commit_sha": head,
           "event": event, "status": state}
    if include_conclusion:
        run["conclusion"] = conclusion
    return {"total_count": 1, "workflow_runs": [run]}


class TestCIStatus(unittest.TestCase):
    def test_documented_gitverse_completed_is_not_success(self):
        value = m.interpret(result(), BRANCH, SHA)
        self.assertEqual(value["state"], "HOLD")
        self.assertEqual(value["runs"][0]["status"], "completed")
        self.assertIsNone(value["runs"][0]["conclusion"])
        self.assertFalse(value["deploy_authorized"])
        self.assertEqual(value["trust"], "UNTRUSTED")
        self.assertTrue(value["complete_page"])

    def test_explicit_success_still_not_deploy_permission(self):
        value = m.interpret(result(conclusion="success", include_conclusion=True), BRANCH, SHA)
        self.assertEqual(value["state"], "observed_pass")
        self.assertFalse(value["deploy_authorized"])

    def test_queued_waiting_is_pending_not_unknown(self):
        for state in ("waiting", "pending", "queued", "running", "in_progress"):
            value = m.interpret(result(state=state), BRANCH, SHA)
            self.assertEqual(value["state"], "HOLD")
            self.assertEqual(value["runs"][0]["status"], state)
        with self.assertRaisesRegex(ValueError, "^unknown_run_state_paused$"):
            m.interpret(result(state="Paused!"), BRANCH, SHA)

    def test_live_gitverse_terminal_status_is_conclusion(self):
        value = m.interpret(result(state="success"), BRANCH, SHA)
        self.assertEqual(value["state"], "observed_pass")
        self.assertEqual(value["runs"][0]["conclusion"], "success")
        self.assertFalse(value["deploy_authorized"])
        failure = m.interpret(result(state="failure"), BRANCH, SHA)
        self.assertEqual(failure["state"], "HOLD")
        with self.assertRaisesRegex(ValueError, "unknown_run_state"):
            m.interpret(result(state="success", conclusion="failure",
                               include_conclusion=True), BRANCH, SHA)

    def test_wrong_branch_head_or_event_holds(self):
        for payload in (result(branch="main"), result(head="c" * 40),
                        result(event="pull_request")):
            self.assertEqual(m.interpret(payload, BRANCH, SHA)["state"], "HOLD")

    def test_latest_dispatch_replaces_old_push(self):
        for newest, expected in (("success", "observed_pass"), ("waiting", "HOLD"), ("failure", "HOLD")):
            old = result(state="failure", ident=1)["workflow_runs"]
            new = result(state=newest, ident=2, event="workflow_dispatch")["workflow_runs"]
            value = m.interpret({"total_count": 2, "workflow_runs": old + new}, BRANCH, SHA)
            self.assertEqual(value["state"], expected)
            self.assertEqual([x["id"] for x in value["runs"]], [2])

    def test_running_failed_and_unknown_fail_closed(self):
        for payload in (result("queued"), result("in_progress"),
                        result("completed", "failure", include_conclusion=True)):
            self.assertEqual(m.interpret(payload, BRANCH, SHA)["state"], "HOLD")
        with self.assertRaisesRegex(ValueError, "unknown_run_state"):
            m.interpret(result("completed", "unexpected", include_conclusion=True), BRANCH, SHA)

    def test_incomplete_or_unfiltered_page_holds(self):
        payload = result(conclusion="success", include_conclusion=True)
        payload["total_count"] = 31
        evidence = m.interpret(payload, BRANCH, SHA)
        self.assertFalse(evidence["complete_page"])
        self.assertEqual(evidence["state"], "HOLD")

    def test_merged_pages_are_complete(self):
        # BUG-20261023-77: >30 push runs used to hold every snapshot forever.
        own = result(state="success")["workflow_runs"]
        others = [{"id": 100 + i, "ref": "refs/heads/main", "commit_sha": "c" * 40,
                   "event": "push", "status": "success"} for i in range(44)]
        value = m.interpret({"total_count": 45, "workflow_runs": others + own}, BRANCH, SHA)
        self.assertTrue(value["complete_page"])
        self.assertEqual(value["state"], "observed_pass")

    def test_malformed_or_oversized_fail(self):
        many = result()
        many["workflow_runs"] *= 31
        many["total_count"] = 31
        missing_count = result()
        del missing_count["total_count"]
        duplicate = result()
        duplicate["workflow_runs"] *= 2
        duplicate["total_count"] = 2
        for payload in ({}, {"workflow_runs": [None], "total_count": 1},
                        many, missing_count, duplicate,
                        result(ident=-1), result(head="invalid")):
            with self.assertRaises(ValueError):
                m.interpret(payload, BRANCH, SHA)


if __name__ == "__main__":
    unittest.main()
