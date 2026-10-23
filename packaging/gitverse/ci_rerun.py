#!/usr/bin/env python3
"""Dispatch the fixed snapshot workflow once; never retry an ambiguous POST."""
import argparse
import json
from pathlib import Path
import runpy
import sys
import urllib.parse
import urllib.request

status = runpy.run_path(str(Path(__file__).with_name("ci_status.py")))
URL = status["URL"].removesuffix("/runs") + "/workflows/snapshot-contracts.yml/dispatches"


def dispatch(commit):
    if not status["SHA"].fullmatch(commit):
        raise ValueError("invalid_source_identity")
    branch = "mcpshka-snapshots/" + commit
    secret = status["token_bytes"]()
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), status["NoRedirect"]())
    # GitVerse takes branch in the query and inputs directly in the body.
    req = urllib.request.Request(URL + "?" + urllib.parse.urlencode({"branch": branch}),
                                 data=b"{}", method="POST", headers={
        "Authorization": "Bearer " + secret,
        "Accept": "application/vnd.gitverse.object+json;version=1",
        "Content-Type": "application/json"})
    with opener.open(req, timeout=12) as res:
        if res.status != 204:
            raise ValueError("dispatch_unverified")
    return {"schema": "mcpshka.gitverse-dispatch/v1", "state": "accepted",
            "branch": branch, "commit": commit, "deploy_authorized": False}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--commit", required=True)
    args = parser.parse_args()
    try:
        report = dispatch(args.commit)
    except Exception:
        # The provider may have accepted the POST. Observe runs; never retry here.
        print(json.dumps({"state": "UNKNOWN", "code": "dispatch_unverified",
                          "next_action": "forge_ci mode=status; do not replay",
                          "deploy_authorized": False}))
        return 2
    print(json.dumps(report, sort_keys=True))
    return 0


if __name__ == "__main__":
    sys.exit(main())
