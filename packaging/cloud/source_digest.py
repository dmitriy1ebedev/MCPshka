#!/usr/bin/env python3
"""Stable SHA-256 of committed release source, independent of remote commit ancestry."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import tarfile

SOURCE_PATHS = ("cmd/", "internal/", "packaging/", "skills/", ".github/workflows/", ".gitverse/workflows/")
SOURCE_FILES = {"go.mod", "go.sum", "Makefile"}
MAX_FILE = 16 << 20
MAX_TOTAL = 128 << 20
MAX_FILES = 20000

class InvalidSource(ValueError):
    pass

def source_digest(repo="."):
    proc = subprocess.Popen(["git", "-C", str(repo), "archive", "--format=tar", "HEAD"],
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    files = []
    total = 0
    try:
        with tarfile.open(fileobj=proc.stdout, mode="r|") as archive:
            for member in archive:
                path = member.name
                if path not in SOURCE_FILES and not path.startswith(SOURCE_PATHS):
                    continue
                if path.startswith("/") or ".." in Path(path).parts:
                    raise InvalidSource("unsafe source path")
                if member.isdir():
                    continue
                if not member.isfile() or member.size > MAX_FILE:
                    raise InvalidSource("nonregular or oversized source entry")
                total += member.size
                if total > MAX_TOTAL or len(files) >= MAX_FILES:
                    raise InvalidSource("source budget exceeded")
                with archive.extractfile(member) as stream:
                    contents = stream.read(MAX_FILE + 1)
                if len(contents) != member.size:
                    raise InvalidSource("truncated source entry")
                files.append((path, hashlib.sha256(contents).digest()))
    except (tarfile.TarError, OSError) as e:
        proc.kill()
        proc.wait()
        raise InvalidSource("invalid git archive") from e
    finally:
        proc.stdout.close()
    error = proc.stderr.read(2048)
    proc.stderr.close()
    if proc.wait(timeout=20) != 0:
        raise InvalidSource("git archive failure: " + error.decode("utf-8", "replace")[:120])
    if not files or not any(name == "go.mod" for name, _ in files):
        raise InvalidSource("empty or invalid release source")
    files.sort()
    result = hashlib.sha256(b"mcpshka-release-source/v1\0")
    for name, digest in files:
        result.update(name.encode("utf-8") + b"\0" + digest)
    return {"schema": "mcpshka.source-identity/v1",
            "source_digest": result.hexdigest(), "file_count": len(files),
            "total_bytes": total}

def main():
    p = argparse.ArgumentParser()
    p.add_argument("--repo", default=".")
    a = p.parse_args()
    print(json.dumps(source_digest(a.repo), sort_keys=True))

if __name__ == "__main__":
    main()
