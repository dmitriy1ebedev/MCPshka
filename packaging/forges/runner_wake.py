#!/usr/bin/env python3
"""Wake one temporary CI runner; a lost POST reply must never be replayed."""
import json
import os
from pathlib import Path
import re
import runpy
import sys
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[2]


def credentials(site):
    if site == "github":
        forge = runpy.run_path(str(ROOT / "packaging/forges/extra_forge.py"))
        return (forge["SITES"][site]["api"] + "/actions/workflows/runner.yml/dispatches",
                {"Authorization": "Bearer " + forge["token"](site),
                 "Accept": "application/vnd.github+json",
                 "X-GitHub-Api-Version": "2022-11-28", "User-Agent": "mcpshka-runner-wake"},
                (200, 204))
    if site == "gitverse":
        status = runpy.run_path(str(ROOT / "packaging/gitverse/ci_status.py"))
        return (status["URL"].removesuffix("/runs") + "/workflows/runner.yml/dispatches?branch=main",
                {"Authorization": "Bearer " + status["token_bytes"](),
                 "Accept": "application/vnd.gitverse.object+json;version=1"}, (204,))
    snap = runpy.run_path(str(ROOT / "packaging/moshub/snapshot.py"))
    secret = snap["private_file"](snap["TOKEN"], 4096).strip().decode("ascii")
    if not secret or any(c.isspace() for c in secret):
        raise ValueError("invalid_provider_token")
    return ("https://hub.mos.ru/api/v4/projects/87912/pipeline", {"PRIVATE-TOKEN": secret}, (201,))


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        raise ValueError("redirect_refused")


def dispatch(site):
    origin = os.environ.get("MCPSHKA_RUNNER_URL", "")
    token = os.environ.get("MCPSHKA_RUNNER_TOKEN", "")
    url = urllib.parse.urlsplit(origin)
    if (url.scheme != "https" or not url.hostname or url.username or url.password
            or url.path or url.query or url.fragment
            or not re.fullmatch(r"mrt_[a-f0-9]{64}", token)):
        raise ValueError("invalid_runner_credentials")
    endpoint, headers, expected = credentials(site)
    inputs = {"url": origin, "token": token}
    if site == "github":
        body = {"ref": "main", "inputs": inputs}
    elif site == "gitverse":
        body = inputs
    else:
        body = {"ref": "main", "variables": [
            {"key": "MCPSHKA_RUNNER_URL", "value": origin},
            {"key": "MCPSHKA_RUNNER_TOKEN", "value": token}]}
    headers["Content-Type"] = "application/json"
    req = urllib.request.Request(endpoint, data=json.dumps(body).encode(),
                                 headers=headers, method="POST")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
    with opener.open(req, timeout=12) as response:
        if response.status not in expected:
            raise ValueError("dispatch_unverified")


def main(site):
    reason, state = "DISPATCH_ACCEPTED", "accepted"
    try:
        dispatch(site)
    except Exception:
        # Even an error may follow acceptance: do not retry this POST.
        reason, state = "DISPATCH_UNVERIFIED_DO_NOT_REPLAY", "refused"
    print(json.dumps({"schema": "mcpshka.runner-wake/v1", "site": site,
                      "state": state, "reason": reason}, sort_keys=True))
    return 0 if state == "accepted" else 2
