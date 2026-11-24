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
    def test_last_ran_ignores_runs_cancelled_before_start(self):
        runs = [{"status": "cancelled", "started": "2026-11-24T12:00:40Z", "stopped": "2026-11-24T12:00:40Z"},
                {"status": "waiting", "started": "1970-01-01T00:00:00Z", "stopped": "1970-01-01T00:00:00Z"},
                {"status": "success", "started": "2026-11-16T16:03:41Z", "stopped": "2026-11-16T16:08:06Z"},
                {"status": "failure", "started": "2026-11-15T10:00:00Z", "stopped": "2026-11-15T10:03:00Z"}]
        self.assertEqual(m.last_ran(runs), "2026-11-16T16:03:41Z")
        self.assertIsNone(m.last_ran(runs[:2]))
        self.assertTrue(m.never_started(runs[0]) and m.never_started(runs[1]))
        self.assertFalse(m.never_started(runs[2]))

    def test_control_sample_is_bounded_and_survives_errors(self):
        class Res:
            def __init__(self, body):
                self.body = body
            def read(self, n):
                return self.body
            def __enter__(self):
                return self
            def __exit__(self, *a):
                return False
        def get(url):
            if "/lane/" in url:
                raise OSError("down")
            return Res(b'{"total_count":1,"workflow_runs":[{"status":"success","started":"2026-11-14T11:14:03Z","stopped":"2026-11-14T11:18:30Z"}]}')
        sample = m.control_sample(get, [])
        self.assertEqual(sample["repos"]["diag"]["last_ran"], "2026-11-14T11:14:03Z")
        self.assertEqual(sample["repos"]["lane"], {"last_ran": None, "error": "unavailable"})
        self.assertIsNone(sample["this_repo_last_ran"])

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
        other = {"id": 999, "ref": "refs/heads/main", "commit_sha": "c" * 40,
                 "event": "push", "status": "success"}
        payload["workflow_runs"] = payload["workflow_runs"] + [other]  # ascending ids
        evidence = m.interpret(payload, BRANCH, SHA)
        self.assertFalse(evidence["complete_page"])
        self.assertEqual(evidence["state"], "HOLD")
        missing = {"total_count": 200, "workflow_runs": [other]}
        self.assertFalse(m.interpret(missing, BRANCH, SHA)["complete_page"])

    def test_newest_first_partial_listing_with_found_run_passes(self):
        # More than MAX_RUNS runs: the snapshot run found in a newest-first
        # listing is enough (same rule as internal/cievidence).
        newer = [{"id": 5000 - i, "ref": "refs/heads/main", "commit_sha": "c" * 40,
                  "event": "push", "status": "success"} for i in range(3)]
        own = result(state="success", ident=10)["workflow_runs"]
        value = m.interpret({"total_count": 400, "workflow_runs": newer + own}, BRANCH, SHA)
        self.assertTrue(value["complete_page"])
        self.assertEqual(value["state"], "observed_pass")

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


class FakeRes:
    def __init__(self, body, status=200):
        self.body, self.status = body, status

    def __enter__(self):
        import io
        self.io = io.BytesIO(self.body)
        return self

    def __exit__(self, *args):
        return False

    def read(self, n=-1):
        return self.io.read(n)


SECRET = "gvsecret" + "x" * 32
JOBS = {"total_count": 2, "jobs": [
    {"id": 7, "name": "snapshot-contracts", "status": "success", "steps": []},
    {"id": 8, "name": "release-suite", "status": "failure",
     "steps": [{"name": "Go vet and full tests", "status": "failure"}]}]}
LOG = "\n".join(["2026-10-26T13:31:43.49Z ok  \tmcpshka/internal/a\t0.1s"] * 5000 + [
    "2026-10-26T13:31:43.49Z --- FAIL: TestX (0.00s)",
    "--- FAIL: TestModuleSnapshotRejectsCacheSymlinksAndHostileGoSum (0.03s)",
    "x_test.go:9: leaked ghp_" + "a1B2" * 12 + " here",
    "2026-10-26T13:31:43.49Z x_test.go:18: got " + SECRET,
    "Error: Authorization: Bearer abc.def",
    "Error: token=Basic zzz.yyy",
    "fetch https://user:pw@example.invalid/repo exit code 128",
    "##[error]Process completed with exit code 1."]).encode()


class TestFailureDiagnosis(unittest.TestCase):
    def get(self, routes):
        def get(url):
            body = routes[url]
            if isinstance(body, Exception):
                raise body
            return FakeRes(body)
        return get

    def routes(self, log=LOG):
        return {m.URL + "/42/jobs": __import__("json").dumps(JOBS).encode(),
                m.JOBS_URL + "/8/logs": log}

    def test_failed_job_excerpt_is_bounded_and_redacted(self):
        value = m.diagnose(self.get(self.routes()), 42, SECRET)
        failed = [j for j in value["jobs"] if j["status"] == "failure"]
        self.assertEqual(len(failed), 1)
        self.assertEqual(failed[0]["failed_steps"], ["Go vet and full tests"])
        text = "\n".join(failed[0]["excerpt"])
        self.assertIn("--- FAIL: TestX", text)
        self.assertIn("x_test.go:18", text)
        self.assertIn("exit code 1", text)
        self.assertIn("TestModuleSnapshotRejectsCacheSymlinksAndHostileGoSum", text)
        for leak in (SECRET, "abc.def", "zzz.yyy", "user:pw", "\tmcpshka/internal/a", "a1B2a1B2"):
            self.assertNotIn(leak, text)
        self.assertNotIn("excerpt", value["jobs"][0])
        self.assertLessEqual(len(failed[0]["excerpt"]), m.MAX_LINES)
        self.assertTrue(all(len(x) <= m.MAX_LINE for x in failed[0]["excerpt"]))

    def test_runner_setup_failure_is_env_failure(self):
        jobs = {"jobs": [{"id": 8, "name": "build", "status": "failure",
                          "steps": [{"name": "Set up job", "status": "failure"}]}]}
        log = b"2026-11-02T10:00:00Z E: Failed to fetch http://mirror.yandex.ru/debian/dists: Could not resolve host\n"
        routes = {m.URL + "/42/jobs": __import__("json").dumps(jobs).encode(), m.JOBS_URL + "/8/logs": log}
        value = m.diagnose(self.get(routes), 42, SECRET)
        self.assertEqual(value["failure_class"], "ENV_FAILURE")
        self.assertIn("rerun once", value["next_action"])

    def test_test_failure_is_never_env_failure(self):
        value = m.diagnose(self.get(self.routes()), 42, SECRET)
        self.assertEqual(value["failure_class"], "TEST_FAILURE")
        self.assertIn("do not rerun", value["next_action"])

    def test_worst_case_report_fits_forgeci_budget(self):
        noisy = "\n".join("--- FAIL: T%d %s" % (i, "y" * 400) for i in range(5000)).encode()
        jobs = {"total_count": 20, "jobs": [{"id": i, "name": "j" * 200, "status": "failure",
                "steps": [{"name": "s" * 200, "status": "failure"}] * 10} for i in range(30)]}
        routes = {m.URL + "/42/jobs": __import__("json").dumps(jobs).encode()}
        routes.update({m.JOBS_URL + "/%d/logs" % i: noisy for i in range(30)})
        value = m.interpret(result(state="failure"), BRANCH, SHA)
        value["failure"] = m.diagnose(self.get(routes), 42, SECRET)
        self.assertLess(len(__import__("json").dumps(value, sort_keys=True)), 16384)

    def test_unicode_excerpt_fits_byte_budget_and_long_log_is_marked(self):
        line = "--- FAIL: Тест " + "ж" * 150
        log = ("x" * (m.LOG_SCAN + 10) + "\n" + "\n".join("--- FAIL: T%d " % i + line for i in range(50))).encode()
        jobs = {"total_count": 2, "jobs": [{"id": i, "name": "задача", "status": "failure",
                "steps": [{"name": "шаг", "status": "failure"}]} for i in (1, 2)]}
        routes = {m.URL + "/42/jobs": __import__("json").dumps(jobs).encode(),
                  m.JOBS_URL + "/1/logs": log, m.JOBS_URL + "/2/logs": ("\n".join("--- FAIL: T%d " % i + line for i in range(50))).encode()}
        value = m.diagnose(self.get(routes), 42, SECRET)
        self.assertLessEqual(len(__import__("json").dumps(value, sort_keys=True)), m.DIAG_BUDGET)
        self.assertTrue(value["jobs"][0].get("log_truncated"))
        self.assertTrue(any(j.get("excerpt_trimmed") for j in value["jobs"]))

    def test_job_and_step_names_never_carry_the_token(self):
        jobs = {"total_count": 1, "jobs": [{"id": 8, "name": "job " + SECRET, "status": "failure",
                "steps": [{"name": "step " + SECRET, "status": "failure"}]}]}
        routes = {m.URL + "/42/jobs": __import__("json").dumps(jobs).encode(), m.JOBS_URL + "/8/logs": b"FAIL"}
        value = m.diagnose(self.get(routes), 42, SECRET)
        self.assertNotIn(SECRET, __import__("json").dumps(value))
        self.assertEqual(value["jobs"][0]["failed_steps"], ["step <redacted>"])

    def test_diagnosis_errors_never_change_state_or_leak(self):
        import urllib.error
        for routes in ({m.URL + "/42/jobs": urllib.error.HTTPError("u", 403, SECRET, {}, None)},
                       {m.URL + "/42/jobs": ValueError("boom " + SECRET)},
                       {m.URL + "/42/jobs": b"not json"},
                       dict(self.routes(), **{m.JOBS_URL + "/8/logs": OSError(SECRET)})):
            value = m.diagnose(self.get(routes), 42, SECRET)
            self.assertNotIn(SECRET, __import__("json").dumps(value))
        self.assertEqual(m.diagnose(self.get({m.URL + "/42/jobs": urllib.error.HTTPError(
            "u", 403, "x", {}, None)}), 42, SECRET)["code"], "http_403")
        value = m.interpret(result(state="failure"), BRANCH, SHA)
        self.assertEqual(value["state"], "HOLD")


if __name__ == "__main__":
    unittest.main()
