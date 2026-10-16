#!/usr/bin/env python3
"""Fail-closed, private-only MosHub Git snapshot publisher.

No production credentials are read during plan. Publish requires a verified
private MosHub API project, pinned SSH host key and a dedicated deploy key.
The snapshot ref is immutable and never modifies remote main.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import urllib.parse
import urllib.request

REPO = Path(__file__).resolve().parents[2]
KEY = Path("/var/lib/mcpshka/moshub/id_ed25519")
KNOWN = Path("/var/lib/mcpshka/moshub/known_hosts")
TOKEN = Path("/var/lib/mcpshka/moshub/api_token")
PROJECT = Path("/var/lib/mcpshka/moshub/project")
LIMIT = 32768
PROJECT_RE = re.compile(r"[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*\Z")
SHA_RE = re.compile(r"[0-9a-f]{40}\Z")


def fail(code):
    print(json.dumps({"schema": "mcpshka.moshub-snapshot/v1", "state": "HOLD",
                      "code": code, "published": False, "trust": "UNTRUSTED"},
                     sort_keys=True))
    return 2


def git(root, *args, env=None, data=None):
    cmd = ["git", "-C", str(root), *args]
    p = subprocess.run(cmd, input=data, stdout=subprocess.PIPE,
                       stderr=subprocess.DEVNULL, env=env, timeout=20,
                       check=False)
    if p.returncode or len(p.stdout) > LIMIT:
        raise RuntimeError("git_operation_unverified")
    return p.stdout.decode("utf-8", errors="strict").strip()


def source_identity(root):
    if git(root, "symbolic-ref", "--quiet", "--short", "HEAD") != "main":
        raise RuntimeError("source_branch_not_main")
    if git(root, "status", "--porcelain", "--untracked-files=no"):
        raise RuntimeError("source_tracked_changes_present")
    sha = git(root, "rev-parse", "HEAD")
    tree = git(root, "rev-parse", "HEAD^{tree}")
    if not SHA_RE.fullmatch(sha) or not SHA_RE.fullmatch(tree):
        raise RuntimeError("invalid_git_source")
    return sha, tree


def remote(project):
    if not PROJECT_RE.fullmatch(project) or ".." in project.split("/"):
        raise RuntimeError("invalid_project_name")
    return "git@hub.mos.ru:" + project + ".git"


def private_file(path, maximum=8192):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    try:
        info = os.fstat(fd)
        if (not stat.S_ISREG(info.st_mode) or info.st_nlink != 1
                or info.st_uid != os.geteuid() or info.st_mode & 0o077
                or info.st_size < 1 or info.st_size > maximum):
            raise RuntimeError("credentials_not_isolated")
        content = os.read(fd, maximum + 1)
        if len(content) != info.st_size:
            raise RuntimeError("credential_read_incomplete")
        return content
    finally:
        os.close(fd)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *unused):
        raise RuntimeError("moshub_unexpected_redirect")


def verify_private_project(project):
    # Never print a response or token. No proxies/redirects to untrusted hosts.
    token = private_file(TOKEN, 4096).strip()
    if not token or b"\n" in token or b"\r" in token:
        raise RuntimeError("credential_invalid")
    path = urllib.parse.quote(project, safe="")
    req = urllib.request.Request("https://hub.mos.ru/api/v4/projects/" + path,
                                 headers={"PRIVATE-TOKEN": token.decode("ascii")})
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
    try:
        with opener.open(req, timeout=12) as response:
            if response.status != 200:
                raise RuntimeError("moshub_api_not_verified")
            payload = response.read(LIMIT + 1)
    except Exception:
        raise RuntimeError("moshub_api_unavailable_or_unauthorized") from None
    if len(payload) > LIMIT:
        raise RuntimeError("moshub_api_over_budget")
    try:
        obj = json.loads(payload)
    except Exception:
        raise RuntimeError("moshub_api_invalid") from None
    if (not isinstance(obj, dict) or obj.get("path_with_namespace") != project
            or obj.get("visibility") != "private"
            or obj.get("ssh_url_to_repo") != remote(project)
            or obj.get("archived") is True):
        raise RuntimeError("project_identity_or_privacy_unverified")
    return obj.get("id")


def ssh_environment():
    private_file(KEY, 16384)
    known = private_file(KNOWN, 16384).decode("ascii")
    if not any(line.startswith("hub.mos.ru ") for line in known.splitlines()):
        raise RuntimeError("moshub_host_pin_missing")
    env = os.environ.copy()
    env["GIT_TERMINAL_PROMPT"] = "0"
    env["GIT_SSH_COMMAND"] = (
        "ssh -F /dev/null -i " + str(KEY)
        + " -o IdentitiesOnly=yes -o BatchMode=yes"
        + " -o UserKnownHostsFile=" + str(KNOWN)
        + " -o StrictHostKeyChecking=yes -o ConnectTimeout=10")
    return env


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["plan", "publish"])
    args = parser.parse_args()
    try:
        sha, tree = source_identity(REPO)
        ref = "refs/heads/mcpshka-snapshots/" + sha
        plan = {"schema": "mcpshka.moshub-snapshot/v1",
                "source_commit": sha, "source_tree": tree,
                "remote_ref": ref, "published": False, "trust": "UNTRUSTED"}
        if args.mode == "plan":
            missing = [name for name, path in (("project", PROJECT), ("ssh_identity", KEY),
                        ("known_hosts", KNOWN), ("api_token", TOKEN)) if not path.is_file()]
            plan.update(state="HOLD" if missing else "CONFIG_PRESENT_UNVERIFIED",
                        missing=missing,
                        next_step="verify private project via authenticated API before publish")
            print(json.dumps(plan, sort_keys=True))
            return 0
        project = private_file(PROJECT, 256).decode("ascii").strip()
        target = remote(project)
        verify_private_project(project)
        env = ssh_environment()
        dates = git(REPO, "show", "-s", "--format=%aI%n%cI", sha).splitlines()
        if len(dates) != 2:
            raise RuntimeError("git_dates_unverified")
        env.update(GIT_AUTHOR_NAME="MCPshka Snapshot", GIT_AUTHOR_EMAIL="snapshot@mcpshka.local",
                   GIT_COMMITTER_NAME="MCPshka Snapshot", GIT_COMMITTER_EMAIL="snapshot@mcpshka.local",
                   GIT_AUTHOR_DATE=dates[0], GIT_COMMITTER_DATE=dates[1])
        message = ("MCPshka MosHub snapshot\n\nSource-Commit: " + sha
                   + "\nSource-Tree: " + tree + "\n").encode()
        snap = git(REPO, "commit-tree", tree, env=env, data=message)
        if not SHA_RE.fullmatch(snap):
            raise RuntimeError("snapshot_identity_invalid")
        before = git(REPO, "ls-remote", "--heads", target, ref, env=env)
        if before:
            existing = before.split()[0]
            if existing != snap:
                raise RuntimeError("remote_ref_conflict")
            state = "ALREADY_PRESENT"
        else:
            # Empty expected lease: concurrent first writer must not be replaced.
            git(REPO, "push", "--force-with-lease=" + ref + ":", target,
                snap + ":" + ref, env=env)
            state = "PUBLISHED"
        after = git(REPO, "ls-remote", "--heads", target, ref, env=env)
        if not after or after.split()[0] != snap:
            raise RuntimeError("remote_verification_failed")
        plan.update(state=state, snapshot_commit=snap, published=True,
                    project=project, source_verified=True,
                    deploy_authorized=False)
        print(json.dumps(plan, sort_keys=True))
        return 0
    except Exception as exc:
        # Error code only; never leak URLs, credentials, filesystem or Git stderr.
        code = str(exc) if isinstance(exc, RuntimeError) and re.fullmatch(r"[a-z_]+", str(exc)) else "moshub_unverified"
        return fail(code)


if __name__ == "__main__":
    sys.exit(main())
