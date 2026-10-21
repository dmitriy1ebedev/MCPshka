#!/usr/bin/env python3
"""Run bounded MosHub checks and retain source-bound cloud results on failure."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import time


def identity(branch, message, tree):
    match = re.fullmatch(r"mcpshka-snapshots/([0-9a-f]{40})", branch)
    sources = re.findall(r"^Source-Commit: ([0-9a-f]{40})$", message, re.M)
    trees = re.findall(r"^Source-Tree: ([0-9a-f]{40})$", message, re.M)
    if not match or sources != [match[1]] or trees != [tree]:
        raise ValueError("snapshot identity mismatch")
    return match[1]


def run_checks(source_sha, tree, output):
    started = time.monotonic()
    commands = [["go", "test", "-p", "2", "./..."],
                ["python3", "packaging/lab/build_matrix.py", "--arch", "arm64",
                 "--output-dir", str(output), "--timeout", "720"]]
    codes = []
    for command in commands:
        try:
            codes.append(subprocess.run(command, timeout=780, check=False).returncode)
        except (OSError, subprocess.TimeoutExpired):
            codes.append(124)
    digest = None
    if codes[1] == 0:
        binary = output / "mcpshka-linux-arm64"
        try:
            with binary.open("rb") as stream:
                digest = hashlib.file_digest(stream, "sha256").hexdigest()
            (output / "mcpshka-linux-arm64.sha256").write_text(
                digest + "  mcpshka-linux-arm64\n")
        except OSError:
            codes[1] = 1
    result = {"schema": "mcpshka.cloud-results/v1", "provider": "moshub",
              "source_sha": source_sha, "tree": tree,
              "state": "failed" if any(codes) else "passed",
              "planned_checks": 2, "observed_checks": len(codes),
              "exit_codes": codes, "seconds": time.monotonic() - started,
              "failed_tests": [], "artifact_sha256": digest,
              "trust": "UNTRUSTED", "deploy_authorized": False}
    (output / "summary.json").write_text(json.dumps(result, sort_keys=True) + "\n")
    return 1 if any(codes) else 0


def main():
    def git(*args):
        return subprocess.check_output(["git", *args], text=True, timeout=10).strip()
    tree = git("rev-parse", "HEAD^{tree}")
    sha = identity(os.environ.get("CI_COMMIT_BRANCH", ""), git("show", "-s", "--format=%B"), tree)
    if git("rev-list", "--parents", "-n", "1", "HEAD") != git("rev-parse", "HEAD"):
        raise ValueError("snapshot has parents")
    output = Path("moshub-results")
    output.mkdir(exist_ok=True)
    return run_checks(sha, tree, output)


if __name__ == "__main__":
    raise SystemExit(main())
