#!/usr/bin/env python3
"""Bounded read-only GitVerse CI evidence. Never authorizes a deployment."""
import argparse
import json
import os
import re
import stat
import sys
import urllib.error
import urllib.request

TOKEN = "/var/lib/mcpshka/gitverse/api_token"
URL = "https://api.gitverse.ru/repos/dmitriy_1ebedev/mcpshka/actions/runs?per_page=30"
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


def interpret(payload, branch, expected):
    if not isinstance(payload, dict) or not isinstance(payload.get("workflow_runs"), list):
        raise ValueError("invalid_provider_result")
    runs = payload["workflow_runs"]
    if len(runs) > 30:
        raise ValueError("result_budget")
    matched = []
    for item in runs:
        if not isinstance(item, dict):
            raise ValueError("invalid_run")
        if item.get("head_branch") != branch:
            continue
        head = item.get("head_sha")
        if not isinstance(head, str) or not SHA.fullmatch(head):
            raise ValueError("invalid_head")
        if expected and head != expected:
            continue
        ident = item.get("id")
        if type(ident) is not int or ident <= 0:
            raise ValueError("invalid_run_id")
        status = item.get("status")
        result = item.get("conclusion")
        if status not in ("queued", "in_progress", "completed") or result not in (
                None, "success", "failure", "cancelled", "timed_out", "skipped", "neutral"):
            raise ValueError("unknown_run_state")
        matched.append({"id": ident, "head_sha": head, "status": status, "conclusion": result})
    state = "HOLD"
    if len(runs) < 30 and matched and all(x["status"] == "completed" and x["conclusion"] == "success" for x in matched):
        state = "observed_pass"
    return {"schema": "mcpshka.gitverse-ci-observation/v1", "state": state,
            "branch": branch, "expected_head": expected, "runs": matched,
            "complete_page": len(runs) < 30,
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
        req = urllib.request.Request(URL, headers={
            "Authorization": "Bearer " + secret,
            "Accept": "application/vnd.gitverse.object+json;version=latest"})
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
        with opener.open(req, timeout=12) as res:
            if res.status != 200:
                raise ValueError("provider_http_error")
            data = res.read(LIMIT + 1)
            if len(data) > LIMIT:
                raise ValueError("result_budget")
        report = interpret(json.loads(data), args.branch, args.expected_head)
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
