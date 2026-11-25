#!/usr/bin/env python3
"""Fail-closed GitHub SSH deployment preflight; never reads private key content."""
import argparse
import base64
import hashlib
import os
from pathlib import Path
import stat
import subprocess
import sys

GITHUB_ED25519_SHA256 = "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU"
DEFAULT_REPO = "git@github.com:dmitriy1ebedev/mcpshka-ci.git"

def check(directory: Path, *, connect=False, repo=DEFAULT_REPO, runner=subprocess.run):
    issues = []
    if connect and (directory != Path("/var/lib/mcpshka/git-ssh") or repo != DEFAULT_REPO):
        return ["network check requires pinned credential directory and repository"]
    if not directory.is_dir() or directory.is_symlink():
        return ["credential directory missing or symlink"]
    for name in ("identity", "known_hosts"):
        path = directory / name
        try:
            info = path.lstat()
        except OSError:
            issues.append(f"{name}: missing")
            continue
        if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077:
            issues.append(f"{name}: must be a regular file with no group/other permissions")
        if info.st_uid != os.geteuid():
            issues.append(f"{name}: wrong owner")
    info = directory.stat()
    if info.st_uid != os.geteuid() or info.st_mode & 0o077:
        issues.append("credential directory: owner or mode invalid")
    hosts = directory / "known_hosts"
    if hosts.is_file():
        valid = False
        for line in hosts.read_text(encoding="utf-8", errors="replace").splitlines():
            if not line.strip() or line.lstrip().startswith("#"):
                continue
            parts = line.split()
            if len(parts) != 3 or parts[0] != "github.com" or parts[1] != "ssh-ed25519":
                issues.append("known_hosts: unexpected host key")
                continue
            try:
                blob = base64.b64decode(parts[2], validate=True)
                fingerprint = "SHA256:" + base64.b64encode(hashlib.sha256(blob).digest()).decode("ascii").rstrip("=")
                pinned = fingerprint == GITHUB_ED25519_SHA256
                valid = valid or pinned
                if not pinned:
                    issues.append("known_hosts: unexpected host key")
            except (ValueError, base64.binascii.Error):
                issues.append("known_hosts: unexpected host key")
        if not valid:
            issues.append("known_hosts: GitHub ED25519 fingerprint mismatch")
    if issues or not connect:
        return issues
    # Git invokes GIT_SSH_COMMAND through a shell. GIT_SSH avoids that parser:
    # a fixed wrapper with no caller-controlled arguments or interpolation.
    wrapper = Path(__file__).with_name("github_ssh_transport.sh")
    if not wrapper.is_file() or wrapper.is_symlink() or not os.access(wrapper, os.X_OK):
        return ["pinned SSH transport wrapper unavailable"]
    env = dict(os.environ)
    env.pop("GIT_SSH_COMMAND", None)
    env["GIT_SSH"] = str(wrapper.resolve())
    result = runner(["git", "ls-remote", repo, "HEAD"], env=env, capture_output=True, text=True, timeout=25, check=False)
    if result.returncode:
        issues.append(f"git ls-remote failed (exit {result.returncode}); inspect sanitized SSH diagnostics")
    return issues

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--directory", default="/var/lib/mcpshka/git-ssh")
    parser.add_argument("--connect", action="store_true")
    args = parser.parse_args()
    problems = check(Path(args.directory), connect=args.connect)
    for problem in problems:
        print("FAIL:", problem)
    if problems:
        return 1
    print("PASS: local SSH credential policy" + (" and GitHub connection" if args.connect else ""))
    return 0

if __name__ == "__main__":
    sys.exit(main())
