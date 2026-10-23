#!/usr/bin/env python3
"""Fast-forward GitVerse main to the integrated local main; never forces.

After integration_publish_main the canonical main moved, but GitVerse main
stayed behind until someone repointed it through the API by hand. This moves
it only forward: the commit must be local main and the remote main its
ancestor; anything else holds with a reason code.
"""
import argparse
import importlib.util
import json
from pathlib import Path
import re
import sys

_spec = importlib.util.spec_from_file_location("snapshot_immutable", Path(__file__).with_name("snapshot_immutable.py"))
snap = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(snap)

REF = "refs/heads/main"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["plan", "publish"])
    parser.add_argument("--commit", required=True)
    args = parser.parse_args()
    result = {"schema": "mcpshka.gitverse-mirror/v1", "commit": args.commit, "remote_ref": REF, "mirrored": False}
    try:
        if not re.fullmatch(r"[a-f0-9]{40}", args.commit):
            raise RuntimeError("commit_invalid")
        if snap.git("rev-parse", "refs/heads/main") != args.commit:
            raise RuntimeError("commit_is_not_local_main")
        if args.mode == "plan":
            result["state"] = "PLANNED_UNVERIFIED"
            print(json.dumps(result, sort_keys=True))
            return 0
        env = snap.ssh_env()
        remote = snap.remote_ref(REF, env)
        result["remote_before"] = remote
        if remote == args.commit:
            result.update(state="ALREADY_PRESENT", mirrored=True)
            print(json.dumps(result, sort_keys=True))
            return 0
        if remote is None or snap.run(["git", "-C", str(snap.REPO), "cat-file", "-t", remote], allow_fail=True).stdout.strip() != b"commit":
            raise RuntimeError("remote_main_unknown_locally")
        if snap.run(["git", "-C", str(snap.REPO), "merge-base", "--is-ancestor", remote, args.commit], allow_fail=True).returncode != 0:
            raise RuntimeError("remote_main_not_ancestor")
        # Plain push: the remote refuses anything but a fast-forward.
        snap.git("push", snap.REMOTE, args.commit + ":" + REF, env=env, timeout=120)
        if snap.remote_ref(REF, env) != args.commit:
            raise RuntimeError("remote_readback_not_proven")
        result.update(state="MIRRORED", mirrored=True)
    except RuntimeError as e:  # StepFailed included
        result.update(state="HOLD", reason=str(e))
    print(json.dumps(result, sort_keys=True))
    return 0 if result["mirrored"] else 3


if __name__ == "__main__":
    sys.exit(main())
