#!/usr/bin/env python3
"""Non-production rollback/forward stand for MCPshka P0.

Uses an alternate loopback port and a temporary state directory. Production
binary, service, tunnel and network are never replaced or stopped.
"""

import argparse
import hashlib
import json
import os
import pathlib
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request


PROD_HEALTH = "http://127.0.0.1:8765/healthz"


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def binary_version(path):
    out = subprocess.check_output([path, "version", "--json"], universal_newlines=True, timeout=5).strip()
    parts = out.split()
    if len(parts) < 2:
        raise RuntimeError("unexpected version output: %r" % out)
    return parts[-1]


def get_health(url, timeout=5.0):
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=0.5) as resp:
                body = json.loads(resp.read().decode("utf-8"))
                return resp.status, body
        except Exception as exc:
            last = exc
            time.sleep(0.05)
    raise RuntimeError("health not ready: %s (%s)" % (url, last))


def ensure_port_free(port):
    sock = socket.socket()
    try:
        sock.bind(("127.0.0.1", port))
    finally:
        sock.close()


def atomic_install(source, target):
    target = pathlib.Path(target)
    stage = target.with_name(target.name + ".next")
    shutil.copy2(source, str(stage))
    os.chmod(str(stage), 0o700)
    with open(str(stage), "rb") as f:
        os.fsync(f.fileno())
    os.replace(str(stage), str(target))
    dfd = os.open(str(target.parent), os.O_RDONLY)
    try:
        os.fsync(dfd)
    finally:
        os.close(dfd)


def stop_process(proc):
    if proc.poll() is not None:
        return
    proc.send_signal(signal.SIGTERM)
    try:
        proc.wait(timeout=3)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait(timeout=3)


def run_health(binary, state_dir, audit_path, port, expected):
    env = os.environ.copy()
    env.update({
        "MCPSHKA_HTTP_ADDR": "127.0.0.1:%d" % port,
        "MCPSHKA_TOKEN": "p0-rollback-stand-token",
        "MCPSHKA_STATE_DIR": state_dir,
        "MCPSHKA_AUDIT_PATH": audit_path,
        "MCPSHKA_JOB_SCOPES": "off",
    })
    proc = subprocess.Popen(
        [binary, "mcp-http"],
        env=env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    try:
        status, body = get_health("http://127.0.0.1:%d/healthz" % port)
        if status != 200 or body.get("version") != expected or body.get("status") != "ok":
            raise RuntimeError("health mismatch for %s: %r" % (expected, body))
        return body
    finally:
        stop_process(proc)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--current", default="/root/repos/mcpshka/bin/mcpshka-0.1.a.42.candidate")
    parser.add_argument("--rollback", default="/root/repos/mcpshka/bin/mcpshka-0.1.a.41.candidate")
    parser.add_argument("--current-version", default="0.1.a.42")
    parser.add_argument("--rollback-version", default="0.1.a.41")
    parser.add_argument("--port", type=int, default=18770)
    args = parser.parse_args()

    current = str(pathlib.Path(args.current).resolve())
    rollback = str(pathlib.Path(args.rollback).resolve())
    if binary_version(current) != args.current_version:
        raise RuntimeError("current candidate version mismatch")
    if binary_version(rollback) != args.rollback_version:
        raise RuntimeError("rollback candidate version mismatch")
    ensure_port_free(args.port)

    prod_before = get_health(PROD_HEALTH)[1]
    if prod_before.get("version") != args.current_version:
        raise RuntimeError("production version changed before stand run: %r" % prod_before)

    with tempfile.TemporaryDirectory(prefix="mcpshka-rollback-stand-") as tmp:
        root = pathlib.Path(tmp)
        stand = root / "mcpshka"
        state = root / "state"
        state.mkdir(mode=0o700)
        audit = str(root / "audit.jsonl")

        atomic_install(current, stand)
        if binary_version(str(stand)) != args.current_version:
            raise RuntimeError("initial stand install mismatch")
        initial_health = run_health(str(stand), str(state), audit, args.port, args.current_version)

        atomic_install(rollback, stand)
        if binary_version(str(stand)) != args.rollback_version:
            raise RuntimeError("rollback install mismatch")
        rollback_health = run_health(str(stand), str(state), audit, args.port, args.rollback_version)

        atomic_install(current, stand)
        if binary_version(str(stand)) != args.current_version:
            raise RuntimeError("forward recovery install mismatch")
        forward_health = run_health(str(stand), str(state), audit, args.port, args.current_version)

    prod_after = get_health(PROD_HEALTH)[1]
    if prod_after.get("version") != args.current_version:
        raise RuntimeError("production changed during stand run: %r" % prod_after)

    print(json.dumps({
        "schema": "mcpshka.rollback-stand/v1",
        "ok": True,
        "production_before": prod_before.get("version"),
        "production_after": prod_after.get("version"),
        "current": {"version": args.current_version, "sha256": sha256_file(current)},
        "rollback": {"version": args.rollback_version, "sha256": sha256_file(rollback)},
        "stand": {
            "initial": initial_health.get("version"),
            "rollback": rollback_health.get("version"),
            "forward_recovery": forward_health.get("version"),
        },
    }, sort_keys=True))


if __name__ == "__main__":
    sys.exit(main())
