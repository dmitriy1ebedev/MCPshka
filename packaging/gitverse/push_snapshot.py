#!/usr/bin/env python3
"""Publish a single-commit snapshot of current MCPshka HEAD to GitVerse.

Local history remains intact. Remote main is replaced with one parentless
snapshot commit using force-with-lease, so accidental concurrent remote writes
are never overwritten silently.
"""

import argparse
import json
import os
import subprocess
import sys


def run(args, cwd, input_text=None, check=True, env=None):
    proc = subprocess.run(
        args,
        cwd=cwd,
        input=input_text,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
    )
    if check and proc.returncode != 0:
        detail = (proc.stderr or proc.stdout).strip()
        raise RuntimeError("%s: %s" % (" ".join(args), detail))
    return proc


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default="/root/repos/mcpshka")
    parser.add_argument("--remote", default="origin")
    parser.add_argument("--branch", default="main")
    args = parser.parse_args()

    status = run(["git", "status", "--porcelain"], args.root).stdout.strip()
    if status:
        raise RuntimeError("worktree must be clean before snapshot publish")

    source = run(["git", "rev-parse", "HEAD"], args.root).stdout.strip()
    tree = run(["git", "rev-parse", "HEAD^{tree}"], args.root).stdout.strip()

    message = "MCPshka snapshot\n\nSource-Commit: %s\n" % source
    identity = os.environ.copy()
    identity.update({
        "GIT_AUTHOR_NAME": "MCPshka Snapshot",
        "GIT_AUTHOR_EMAIL": "snapshot@mcpshka.local",
        "GIT_COMMITTER_NAME": "MCPshka Snapshot",
        "GIT_COMMITTER_EMAIL": "snapshot@mcpshka.local",
    })
    snapshot = run(["git", "commit-tree", tree], args.root, input_text=message, env=identity).stdout.strip()

    ref = "refs/heads/" + args.branch
    remote = run(["git", "ls-remote", "--heads", args.remote, ref], args.root).stdout.strip()
    expected = remote.split()[0] if remote else ""

    push_args = ["git", "push", args.remote, "%s:%s" % (snapshot, ref)]
    if expected:
        push_args.append("--force-with-lease=%s:%s" % (ref, expected))
    else:
        push_args.append("--force-with-lease=%s:" % ref)
    run(push_args, args.root)

    after = run(["git", "ls-remote", "--heads", args.remote, ref], args.root).stdout.strip()
    actual = after.split()[0] if after else ""
    if actual != snapshot:
        raise RuntimeError("remote snapshot verification failed")

    parents = run(["git", "rev-list", "--parents", "-n", "1", snapshot], args.root).stdout.strip().split()
    if len(parents) != 1:
        raise RuntimeError("snapshot commit unexpectedly has parent history")

    print(json.dumps({
        "schema": "mcpshka.gitverse-snapshot/v1",
        "ok": True,
        "source_commit": source,
        "snapshot_commit": snapshot,
        "remote_ref": ref,
        "previous_remote_commit": expected or None,
        "parent_count": 0,
    }, sort_keys=True))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps({"schema": "mcpshka.gitverse-snapshot/v1", "ok": False, "error": str(exc)}), file=sys.stderr)
        sys.exit(1)
