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


def result(state="completed", conclusion="success", head=SHA, branch=BRANCH, ident=42):
    return {"workflow_runs": [{"id": ident, "head_branch": branch, "head_sha": head,
                               "status": state, "conclusion": conclusion}]}


class TestCIStatus(unittest.TestCase):
    def test_exact_success_not_deploy_permission(self):
        value = m.interpret(result(), BRANCH, SHA)
        self.assertEqual(value["state"], "observed_pass")
        self.assertFalse(value["deploy_authorized"])
        self.assertEqual(value["trust"], "UNTRUSTED")
        self.assertTrue(value["complete_page"])

    def test_wrong_branch_or_head_holds(self):
        for payload in (result(branch="main"), result(head="c" * 40)):
            self.assertEqual(m.interpret(payload, BRANCH, SHA)["state"], "HOLD")

    def test_running_failed_and_unknown_fail_closed(self):
        for payload in (result("queued", None), result("in_progress", None),
                        result("completed", "failure")):
            self.assertEqual(m.interpret(payload, BRANCH, SHA)["state"], "HOLD")
        with self.assertRaisesRegex(ValueError, "unknown_run_state"):
            m.interpret(result("completed", "unexpected"), BRANCH, SHA)

    def test_partial_page_holds_when_no_exact_matches(self):
        payload = {"workflow_runs": [result(branch="main")["workflow_runs"][0] for _ in range(30)]}
        evidence = m.interpret(payload, BRANCH, SHA)
        self.assertFalse(evidence["complete_page"])
        self.assertEqual(evidence["state"], "HOLD")

    def test_malformed_or_oversized_fail(self):
        for payload in ({}, {"workflow_runs": [None]}, {"workflow_runs": [result()["workflow_runs"][0]] * 31},
                        result(ident=-1), result(head="invalid")):
            with self.assertRaises(ValueError):
                m.interpret(payload, BRANCH, SHA)


if __name__ == "__main__":
    unittest.main()
