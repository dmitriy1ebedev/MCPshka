#!/usr/bin/env python3
"""Publish one open-core export tree to the public GitHub repository.

The tree comes from opencore.Export (internal/opencore): the exact source
commit minus private paths, owner identifiers replaced, audit clean. This
script only commits that tree on top of the public main and pushes without
force; it never sees the private repository. A tree identical to the public
main is UNCHANGED. Runs as the mcpshka service user with its GitHub API
token (never in argv or output); stdout is one JSON line.
"""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

TOKEN = Path("/var/lib/mcpshka/github/api_token")
WORK = Path("/var/lib/mcpshka/opencore/publish.git")
REPO_RE = re.compile(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+\Z")
SHA_RE = re.compile(r"[0-9a-f]{40}\Z")
DIGEST_RE = re.compile(r"[0-9a-f]{64}\Z")
AUTHOR = {"GIT_AUTHOR_NAME": "MCPshka", "GIT_AUTHOR_EMAIL": "mcpshka@users.noreply.github.com",
          "GIT_COMMITTER_NAME": "MCPshka", "GIT_COMMITTER_EMAIL": "mcpshka@users.noreply.github.com"}


def emit(**fields):
    out = {"schema": "mcpshka.opencore-publish/v1", "trust": "UNTRUSTED"}
    out.update(fields)
    print(json.dumps(out, sort_keys=True))


def token():
    st = TOKEN.stat()
    if st.st_uid != os.geteuid() or st.st_mode & 0o077:
        raise PermissionError("token_permissions")
    value = TOKEN.read_text().strip()
    if not value or len(value) > 512 or any(c.isspace() for c in value):
        raise ValueError("token_invalid")
    return value


def git(*args, header=None, env=None, check=True):
    cmd = ["git", "--git-dir", str(WORK), "-c", "credential.helper="]
    if header:
        cmd += ["-c", "http.extraHeader=" + header]
    base = {"PATH": "/usr/bin:/bin", "GIT_TERMINAL_PROMPT": "0", "HOME": "/nonexistent", "LANG": "C"}
    base.update(env or {})
    p = subprocess.run(cmd + list(args), stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, env=base, timeout=600)
    if check and p.returncode != 0:
        raise RuntimeError(args[0] + "_failed")
    return p.stdout.decode().strip()


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("--tree", required=True)
    ap.add_argument("--commit", required=True)
    ap.add_argument("--digest", required=True)
    ap.add_argument("--repo", required=True)
    ap.add_argument("--version", default="")
    a = ap.parse_args(argv)
    if not (SHA_RE.match(a.commit) and DIGEST_RE.match(a.digest) and REPO_RE.match(a.repo)) or not Path(a.tree).is_dir():
        emit(state="HOLD", code="invalid_input")
        return 2
    url = "https://github.com/" + a.repo + ".git"
    try:
        header = "Authorization: Basic " + base64.b64encode(("x-access-token:" + token()).encode()).decode()
        if not WORK.exists():
            subprocess.run(["git", "init", "-q", "--bare", str(WORK)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        line = git("ls-remote", url, "refs/heads/main", header=header)
        base = line.split()[0] if line else ""
        if base:
            git("fetch", "-q", "--depth=1", url, "+refs/heads/main:refs/remotes/public/main", header=header)
            if git("rev-parse", "refs/remotes/public/main") != base:
                raise RuntimeError("fetch_mismatch")
        with tempfile.TemporaryDirectory() as tmp:
            env = {"GIT_INDEX_FILE": os.path.join(tmp, "index"), "GIT_WORK_TREE": a.tree}
            git("add", "-A", "--force", ".", env=env)
            tree = git("write-tree", env=env)
        if base and git("rev-parse", base + "^{tree}") == tree:
            emit(state="UNCHANGED", public_commit=base, tree=tree, source_commit=a.commit)
            return 0
        title = "MCPshka " + a.version + " open core" if a.version else "MCPshka open core"
        msg = title + "\n\nSource-Commit: " + a.commit + "\nTree-Digest: " + a.digest + "\n"
        args = ["commit-tree", tree, "-m", msg] + (["-p", base] if base else [])
        new = git(*args, env=AUTHOR)
        # Non-forced: a public main that moved meanwhile rejects the push.
        git("push", "-q", url, new + ":refs/heads/main", header=header, check=False)
        if git("ls-remote", url, "refs/heads/main", header=header).split()[:1] != [new]:
            raise RuntimeError("push_unverified")
        emit(state="PUBLISHED", public_commit=new, parent=base, tree=tree, source_commit=a.commit, tree_digest=a.digest, repository=a.repo)
        return 0
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as e:
        code = str(e) if isinstance(e, (ValueError, RuntimeError, PermissionError)) else type(e).__name__
        emit(state="HOLD", code=code[:80])
        return 2


if __name__ == "__main__":
    sys.exit(main())
