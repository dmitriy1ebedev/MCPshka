#!/usr/bin/env python3
"""Bounded read-only GitVerse CI evidence. Never authorizes a deployment."""
import argparse
import json
import os
import re
import stat
import sys
import urllib.error
import urllib.parse
import urllib.request

TOKEN = "/var/lib/mcpshka/gitverse/api_token"
# Control sample (S5.DIAGCI): other repositories of the same GitVerse account.
# When this repository's runs never start, their newest real run tells a
# repository-level block from a stalled account or platform.
CONTROL = ("dmitriy_1ebedev/diag", "dmitriy_1ebedev/lane")
API = "https://api.gitverse.ru/repos/"
URL = "https://api.gitverse.ru/repos/dmitriy_1ebedev/mcpshka/actions/runs"
JOBS_URL = "https://api.gitverse.ru/repos/dmitriy_1ebedev/mcpshka/actions/jobs"
LIMIT = 128 * 1024
SHA = re.compile(r"[0-9a-f]{40}\Z")
BRANCH = re.compile(r"mcpshka-snapshots/[0-9a-f]{40}\Z")


def token_bytes():
    fd = os.open(TOKEN, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        st = os.fstat(fd)
        if (not stat.S_ISREG(st.st_mode) or st.st_nlink != 1
                or st.st_uid != os.geteuid() or st.st_mode & 0o077
                or not 1 <= st.st_size <= 4096):
            raise ValueError("token_permission_or_size")
        raw = os.read(fd, 4096).strip()
        if not raw or any(c <= 32 or c >= 127 for c in raw):
            raise ValueError("token_format")
        return raw.decode("ascii")
    finally:
        os.close(fd)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        raise ValueError("redirect_refused")


# main() merges up to MAX_PAGES pages: with more than 30 push runs in the
# repository a single page could never be complete and every snapshot held
# (BUG-20261023-77).
PER_PAGE = 30
MAX_PAGES = 5
MAX_RUNS = PER_PAGE * MAX_PAGES


def interpret(payload, branch, expected):
    # GitVerse run records use ref/commit_sha, not GitHub's head_branch/head_sha.
    # The documented GitVerse result has status=completed but no conclusion:
    # completion alone must NEVER be promoted to an observed CI success.
    if not isinstance(payload, dict) or not isinstance(payload.get("workflow_runs"), list):
        raise ValueError("invalid_provider_result")
    runs = payload["workflow_runs"]
    count = payload.get("total_count")
    if type(count) is not int or count < len(runs) or len(runs) > MAX_RUNS:
        raise ValueError("invalid_result_count")
    matched = []
    seen = set()
    for item in runs:
        if not isinstance(item, dict):
            raise ValueError("invalid_run")
        if item.get("ref") != "refs/heads/" + branch or item.get("event") not in ("push", "workflow_dispatch"):
            continue
        head = item.get("commit_sha")
        if not isinstance(head, str) or not SHA.fullmatch(head):
            raise ValueError("invalid_head")
        if expected and head != expected:
            continue
        ident = item.get("id")
        if type(ident) is not int or ident <= 0 or ident in seen:
            raise ValueError("invalid_run_id")
        seen.add(ident)
        status = item.get("status")
        conclusion = item.get("conclusion")
        # Live GitVerse returns terminal status "success"/"failure", unlike
        # the documented example using "completed" without a conclusion.
        if status in ("success", "failure"):
            if conclusion is not None and conclusion != status:
                raise ValueError("unknown_run_state")
            conclusion = status
        elif status not in ("queued", "waiting", "pending", "requested", "running", "in_progress", "completed", "cancelled", "canceled") or conclusion not in (
                None, "success", "failure", "cancelled", "timed_out", "skipped", "neutral"):
            # Name the state (live GitVerse queues runs as "waiting", BUG-39).
            raise ValueError("unknown_run_state_" + re.sub("[^a-z_]", "", str(status).lower())[:24])
        # A documented "completed" without a conclusion remains UNKNOWN.
        matched.append({"id": ident, "head_sha": head, "status": status,
                        "conclusion": conclusion, "started": item.get("started"),
                        "stopped": item.get("stopped")})
    recent = sorted(matched, key=lambda run: run["id"], reverse=True)
    matched = recent[:1]
    # GitVerse lists newest first: once the snapshot run is found in a listing
    # that is strictly newest-first, nothing newer can follow it, so a partial
    # listing (more than MAX_RUNS runs) is enough. Unordered listings still hold.
    ids = [item.get("id") for item in runs]
    descending = all(type(x) is int for x in ids) and all(x > y for x, y in zip(ids, ids[1:]))
    complete = count == len(runs) or bool(matched and descending)
    state = "HOLD"
    if complete and matched and all(x["status"] in ("completed", "success")
                                    and x["conclusion"] == "success" for x in matched):
        state = "observed_pass"
    return {"schema": "mcpshka.gitverse-ci-observation/v1", "state": state,
            "branch": branch, "expected_head": expected, "runs": matched,
            "complete_page": complete,
            # Newest three outcomes of this snapshot: three identical failures
            # stop a republish (S5.DIAGCI); the state above uses only the newest.
            "recent_outcomes": [x["conclusion"] or x["status"] for x in recent[:3]],
            "trust": "UNTRUSTED", "deploy_authorized": False}


def last_ran(runs):
    """Start time of the newest run that really executed: a run cancelled
    before a runner took it has started == stopped (24.11: 34 such runs)."""
    best = None
    for item in runs if isinstance(runs, list) else []:
        if not isinstance(item, dict):
            continue
        started, stopped = item.get("started"), item.get("stopped")
        if not isinstance(started, str) or started.startswith("1970"):
            continue
        if item.get("status") in ("running", "in_progress") or started != stopped:
            if best is None or started > best:
                best = started
    return best


def never_started(run):
    return run.get("status") in ("waiting", "queued", "pending", "requested") or (
        run.get("status") in ("cancelled", "canceled") and run.get("started") == run.get("stopped"))


def control_sample(get, own_runs):
    sample = {"this_repo_last_ran": last_ran(own_runs), "repos": {}}
    for repo in CONTROL:
        try:
            with get(API + repo + "/actions/runs?per_page=5&page=1") as res:
                data = res.read(LIMIT + 1)
            payload = json.loads(data) if len(data) <= LIMIT else {}
            sample["repos"][repo.split("/")[-1]] = {"last_ran": last_ran(payload.get("workflow_runs"))}
        except Exception:
            sample["repos"][repo.split("/")[-1]] = {"last_ran": None, "error": "unavailable"}
    return sample


# Failure diagnosis: aggregate "failure" alone left agents blind (request
# 1ee12d3aaf37ec26). Read the failed run's jobs and a bounded, redacted
# excerpt of failed job logs. Diagnosis never changes the observed state.
LOG_SCAN = 4 * 1024 * 1024
LOG_TAIL = 256 * 1024
MAX_FAILED_JOBS = 2
MAX_LINES = 20
MAX_LINE = 160
# forge_ci drops a result over 16 KiB; keep the serialized diagnosis well below.
DIAG_BUDGET = 10 * 1024
SIGNAL = re.compile(r"--- FAIL|^FAIL\b|^panic:|##\[error\]|_test\.go:\d+|\btimed out\b|"
                    r"\bexit (?:code|status) \d+|Traceback|Error:|\[build failed\]")
STAMP = re.compile(r"^\d{4}-\d\d-\d\dT[\d:.]+Z ")
REDACT = [re.compile(r"(?i)(bearer|token|authorization|password|secret)([\s:=\"']+)(?:(?:bearer|basic|token)\s+)?\S+"),
          re.compile(r"://[^/\s@]+@"),
          # Long opaque tokens mix letters and digits; Go test names do not.
          re.compile(r"\b(?=[A-Za-z_\-]*\d)(?=[0-9_\-]*[A-Za-z])[A-Za-z0-9_\-]{48,}\b")]


def redact(line, secret):
    if secret:
        line = line.replace(secret, "<redacted>")
    line = REDACT[0].sub(lambda m: m.group(1) + m.group(2) + "<redacted>", line)
    line = REDACT[1].sub("://<redacted>@", line)
    line = REDACT[2].sub("<redacted>", line)
    return line[:MAX_LINE]


def excerpt(text, secret):
    """Signal lines of a log tail: test failures, errors, exit codes."""
    out = []
    for raw in text.splitlines():
        line = STAMP.sub("", raw).strip()
        if line and (SIGNAL.search(line) or ENV_LINE.search(line)):
            line = redact(line, secret)
            if not out or out[-1] != line:
                out.append(line)
    return out[-MAX_LINES:]


def summarize_jobs(payload, secret):
    if not isinstance(payload, dict) or not isinstance(payload.get("jobs"), list):
        raise ValueError("invalid_jobs_result")
    jobs = []
    for item in payload["jobs"][:12]:
        if not isinstance(item, dict) or type(item.get("id")) is not int:
            raise ValueError("invalid_job")
        steps = [redact(str(s.get("name", "")), secret)[:80] for s in item.get("steps") or []
                 if isinstance(s, dict) and s.get("status") == "failure"]
        jobs.append({"id": item["id"], "name": redact(str(item.get("name", "")), secret)[:80],
                     "status": str(item.get("status", ""))[:24], "failed_steps": steps[:4]})
    return jobs


def read_tail(res):
    """Last LOG_TAIL bytes of the first LOG_SCAN; truncated if the log is longer."""
    seen, tail = 0, b""
    while seen < LOG_SCAN:
        chunk = res.read(64 * 1024)
        if not chunk:
            return tail.decode("utf-8", "replace"), False
        seen += len(chunk)
        tail = (tail + chunk)[-LOG_TAIL:]
    return tail.decode("utf-8", "replace"), bool(res.read(1))


def fit(diag):
    # Byte budget of the serialized JSON (non-ASCII becomes \\uXXXX): drop
    # the oldest excerpt lines first, then the job list.
    while len(json.dumps(diag, sort_keys=True)) > DIAG_BUDGET:
        longest = max(diag.get("jobs", []), key=lambda j: len(j.get("excerpt", [])), default=None)
        if longest and longest.get("excerpt"):
            longest["excerpt"].pop(0)
            longest["excerpt_trimmed"] = True
        elif diag.get("jobs"):
            diag["jobs"].pop()
            diag["jobs_trimmed"] = True
        else:
            break
    return diag


# MCP-038: separate infrastructure failures (runner setup, package mirror,
# network) from product test failures, so a transient forge outage gets one
# bounded rerun instead of being reported as a broken product.
ENV_STEP = re.compile(r"(?i)set ?up job|checkout|setup[- ]go|install|apt|dependencies|runner|cache|container")
ENV_LINE = re.compile(r"(?i)could not resolve host|temporary failure in name resolution|connection (?:timed out|refused|reset)|"
                      r"tls handshake|unable to (?:connect|fetch|access)|failed to fetch|\b50[234]\b|"
                      r"lost communication with the server|no space left on device|i/o timeout|"
                      r"network is unreachable|context deadline exceeded \(client\.timeout")
TEST_LINE = re.compile(r"--- FAIL|^FAIL\b|^panic:|_test\.go:\d+|\[build failed\]")


def classify(diag):
    """failure_class ENV_FAILURE | TEST_FAILURE | UNKNOWN with a next action."""
    failed = [j for j in diag.get("jobs", []) if j.get("status") == "failure"]
    lines = [l for j in failed for l in j.get("excerpt", [])]
    if any(TEST_LINE.search(l) for l in lines):
        diag["failure_class"] = "TEST_FAILURE"
        diag["next_action"] = "fix the failing tests shown in the excerpt; do not rerun"
    elif failed and (any(ENV_LINE.search(l) for l in lines) or
                     all(j.get("failed_steps") and all(ENV_STEP.search(s) for s in j["failed_steps"]) for j in failed)):
        diag["failure_class"] = "ENV_FAILURE"
        diag["next_action"] = "infrastructure failure, not a product test failure: forge_ci mode=rerun once; if it repeats, report the provider outage"
    else:
        diag["failure_class"] = "UNKNOWN"
        diag["next_action"] = "read the failed job log before deciding; do not mark the product broken or green"
    return diag


def diagnose(get, run_id, secret):
    try:
        with get(URL + "/" + str(run_id) + "/jobs") as res:
            data = res.read(LIMIT + 1)
            if res.status != 200 or len(data) > LIMIT:
                raise ValueError("jobs_unavailable")
        jobs = summarize_jobs(json.loads(data), secret)
        for job in [j for j in jobs if j["status"] == "failure"][:MAX_FAILED_JOBS]:
            try:
                with get(JOBS_URL + "/" + str(job["id"]) + "/logs") as res:
                    if res.status != 200:
                        raise ValueError("log_unavailable")
                    text, truncated = read_tail(res)
                    job["excerpt"] = excerpt(text, secret)
                    if truncated:
                        job["log_truncated"] = True
            except Exception:
                job["log_code"] = "log_unavailable"
        return fit(classify({"run_id": run_id, "jobs": jobs}))
    except urllib.error.HTTPError as exc:
        return {"run_id": run_id, "code": "http_" + str(exc.code)}
    except Exception as exc:
        code = str(exc)
        return {"run_id": run_id, "code": code if re.fullmatch(r"[a-z_]+", code) else "provider_unverified"}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--branch", required=True)
    parser.add_argument("--expected-head", default="")
    args = parser.parse_args()
    if not BRANCH.fullmatch(args.branch) or (args.expected_head and not SHA.fullmatch(args.expected_head)):
        return fail("invalid_source_identity")
    try:
        secret = token_bytes()
        # GitVerse currently responds HTTP 400 to slash-containing snapshot
        # branch filters. Filter exact ref and SHA locally; incomplete pages HOLD.
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())

        def get(url):
            return opener.open(urllib.request.Request(url, headers={
                "Authorization": "Bearer " + secret,
                "Accept": "application/vnd.gitverse.object+json;version=latest"}), timeout=12)
        runs, total = [], None
        for page in range(1, MAX_PAGES + 1):
            query = urllib.parse.urlencode({"per_page": str(PER_PAGE), "page": str(page)})
            with get(URL + "?" + query) as res:
                if res.status != 200:
                    raise ValueError("provider_http_error")
                data = res.read(LIMIT + 1)
                if len(data) > LIMIT:
                    raise ValueError("result_budget")
            payload = json.loads(data)
            if not isinstance(payload, dict) or not isinstance(payload.get("workflow_runs"), list):
                raise ValueError("invalid_provider_result")
            total = payload.get("total_count") if total is None else total
            runs.extend(payload["workflow_runs"])
            if len(payload["workflow_runs"]) < PER_PAGE or (type(total) is int and len(runs) >= total):
                break
            if interpret({"total_count": total, "workflow_runs": runs}, args.branch, args.expected_head)["complete_page"]:
                break
        report = interpret({"total_count": total, "workflow_runs": runs}, args.branch, args.expected_head)
        if report["runs"] and report["runs"][0]["conclusion"] == "failure":
            report["failure"] = diagnose(get, report["runs"][0]["id"], secret)
        if not report["runs"] or never_started(report["runs"][0]):
            report["control"] = control_sample(get, runs)
        print(json.dumps(report, sort_keys=True))
        return 0
    except FileNotFoundError:
        return fail("api_token_missing")
    except urllib.error.HTTPError as exc:
        return fail("http_" + str(exc.code) if exc.code in (401, 403, 404, 429) else "provider_http_error")
    except (ValueError, OSError, UnicodeError, json.JSONDecodeError) as exc:
        # No raw exception or endpoint details: may contain provider token.
        code = str(exc)
        return fail(code if re.fullmatch(r"[a-z_]+", code) else "provider_unverified")
    except Exception:
        return fail("provider_unverified")


def fail(reason):
    print(json.dumps({"schema": "mcpshka.gitverse-ci-observation/v1",
                      "state": "HOLD", "code": reason, "trust": "UNTRUSTED",
                      "deploy_authorized": False}, sort_keys=True))
    return 2


if __name__ == "__main__":
    sys.exit(main())
