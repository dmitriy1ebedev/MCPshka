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
URL = "https://api.gitverse.ru/repos/dmitriy_1ebedev/mcpshka/actions/runs"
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
        elif status not in ("queued", "waiting", "pending", "requested", "running", "in_progress", "completed") or conclusion not in (
                None, "success", "failure", "cancelled", "timed_out", "skipped", "neutral"):
            # Name the state (live GitVerse queues runs as "waiting", BUG-39).
            raise ValueError("unknown_run_state_" + re.sub("[^a-z_]", "", str(status).lower())[:24])
        # A documented "completed" without a conclusion remains UNKNOWN.
        matched.append({"id": ident, "head_sha": head, "status": status,
                        "conclusion": conclusion})
    matched = sorted(matched, key=lambda run: run["id"], reverse=True)[:1]
    complete = count == len(runs)
    state = "HOLD"
    if complete and matched and all(x["status"] in ("completed", "success")
                                    and x["conclusion"] == "success" for x in matched):
        state = "observed_pass"
    return {"schema": "mcpshka.gitverse-ci-observation/v1", "state": state,
            "branch": branch, "expected_head": expected, "runs": matched,
            "complete_page": complete,
            "trust": "UNTRUSTED", "deploy_authorized": False}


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
        runs, total = [], None
        for page in range(1, MAX_PAGES + 1):
            query = urllib.parse.urlencode({"per_page": str(PER_PAGE), "page": str(page)})
            req = urllib.request.Request(URL + "?" + query, headers={
                "Authorization": "Bearer " + secret,
                "Accept": "application/vnd.gitverse.object+json;version=latest"})
            with opener.open(req, timeout=12) as res:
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
        report = interpret({"total_count": total, "workflow_runs": runs}, args.branch, args.expected_head)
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
