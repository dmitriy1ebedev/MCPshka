#!/usr/bin/env python3
"""Publish a single-commit snapshot of current MCPshka HEAD to GitVerse.

Local history remains intact. Remote main is replaced with one parentless
snapshot commit using force-with-lease, so accidental concurrent remote writes
are never overwritten silently.
"""

import json
import os
import pathlib
import subprocess
import sys

ROOT = "/root/repos/mcpshka"
REMOTE_URL = "git@gitverse.ru:dmitriy_1ebedev/mcpshka.git"
BRANCH = "main"
KEY_PATH = "/var/lib/mcpshka/gitverse/id_ed25519"
KNOWN_HOSTS = "/var/lib/mcpshka/gitverse/known_hosts"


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
    key = pathlib.Path(KEY_PATH)
    known_hosts = pathlib.Path(KNOWN_HOSTS)
    if not key.is_file() or not known_hosts.is_file():
        raise RuntimeError("dedicated GitVerse deploy key is not configured")

    status = run(["git", "status", "--porcelain"], ROOT).stdout.strip()
    if status:
        raise RuntimeError("worktree must be clean before snapshot publish")

    source = run(["git", "rev-parse", "HEAD"], ROOT).stdout.strip()
    tree = run(["git", "rev-parse", "HEAD^{tree}"], ROOT).stdout.strip()
    dates = run(["git", "show", "-s", "--format=%aI%n%cI", source], ROOT).stdout.splitlines()
    if len(dates) != 2:
        raise RuntimeError("cannot derive deterministic snapshot dates")

    message = "MCPshka snapshot\n\nSource-Commit: %s\n" % source
    identity = os.environ.copy()
    identity.update({
        "GIT_AUTHOR_NAME": "MCPshka Snapshot",
        "GIT_AUTHOR_EMAIL": "snapshot@mcpshka.local",
        "GIT_COMMITTER_NAME": "MCPshka Snapshot",
        "GIT_COMMITTER_EMAIL": "snapshot@mcpshka.local",
        "GIT_AUTHOR_DATE": dates[0],
        "GIT_COMMITTER_DATE": dates[1],
        "GIT_SSH_COMMAND": "ssh -i %s -o IdentitiesOnly=yes -o UserKnownHostsFile=%s -o StrictHostKeyChecking=yes" % (KEY_PATH, KNOWN_HOSTS),
    })
    snapshot = run(["git", "commit-tree", tree], ROOT, input_text=message, env=identity).stdout.strip()

    ref = "refs/heads/" + BRANCH
    remote = run(["git", "ls-remote", "--heads", REMOTE_URL, ref], ROOT, env=identity).stdout.strip()
    expected = remote.split()[0] if remote else ""

    push_args = ["git", "push", REMOTE_URL, "%s:%s" % (snapshot, ref)]
    if expected:
        push_args.append("--force-with-lease=%s:%s" % (ref, expected))
    else:
        push_args.append("--force-with-lease=%s:" % ref)
    run(push_args, ROOT, env=identity)

    after = run(["git", "ls-remote", "--heads", REMOTE_URL, ref], ROOT, env=identity).stdout.strip()
    actual = after.split()[0] if after else ""
    if actual != snapshot:
        raise RuntimeError("remote snapshot verification failed")

    parents = run(["git", "rev-list", "--parents", "-n", "1", snapshot], ROOT).stdout.strip().split()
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
