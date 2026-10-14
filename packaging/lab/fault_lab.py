#!/usr/bin/env python3
"""Isolated P0 fault-injection harness.

Runs only loopback test processes and /dev/full. It never stops production
mcpshka, the real tunnel, LANE, Docker, or host networking.
"""

import argparse
import errno
import json
import os
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request


def wait_http(url, timeout=5.0):
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=0.5) as resp:
                return resp.status
        except Exception as exc:
            last = exc
            time.sleep(0.05)
    raise RuntimeError("endpoint not ready: %s (%s)" % (url, last))


def wait_port_closed(host, port, timeout=3.0):
    deadline = time.time() + timeout
    while time.time() < deadline:
        sock = socket.socket()
        sock.settimeout(0.2)
        try:
            rc = sock.connect_ex((host, port))
        finally:
            sock.close()
        if rc != 0:
            return
        time.sleep(0.05)
    raise RuntimeError("port still open: %s:%s" % (host, port))


def stop_process(proc):
    if proc.poll() is not None:
        return
    proc.send_signal(signal.SIGKILL)
    try:
        proc.wait(timeout=3)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait(timeout=3)


def scenario_tunnel_drop(port):
    proc = subprocess.Popen(
        [sys.executable, "-m", "http.server", str(port), "--bind", "127.0.0.1"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    try:
        wait_http("http://127.0.0.1:%d/" % port)
        stop_process(proc)
        wait_port_closed("127.0.0.1", port)
        return {"name": "tunnel_drop", "ok": True, "detail": "loopback transport killed and observed down"}
    finally:
        stop_process(proc)


def scenario_mcpshka_kill(binary, port):
    with tempfile.TemporaryDirectory(prefix="mcpshka-p0-lab-") as tmp:
        env = os.environ.copy()
        env.update({
            "MCPSHKA_HTTP_ADDR": "127.0.0.1:%d" % port,
            "MCPSHKA_TOKEN": "p0-lab-token",
            "MCPSHKA_STATE_DIR": os.path.join(tmp, "jobs"),
            "MCPSHKA_AUDIT_PATH": os.path.join(tmp, "audit.jsonl"),
            "MCPSHKA_JOB_SCOPES": "off",
        })
        proc = subprocess.Popen(
            [binary, "mcp-http"],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        try:
            wait_http("http://127.0.0.1:%d/healthz" % port)
            stop_process(proc)
            wait_port_closed("127.0.0.1", port)
            return {"name": "mcpshka_kill", "ok": True, "detail": "isolated mcpshka killed; production untouched"}
        finally:
            stop_process(proc)


def scenario_disk_full():
    try:
        with open("/dev/full", "wb", buffering=0) as fh:
            fh.write(b"mcpshka-p0-fault\n")
    except OSError as exc:
        if exc.errno == errno.ENOSPC:
            return {"name": "disk_full", "ok": True, "detail": "kernel ENOSPC reproduced via /dev/full"}
        raise
    raise RuntimeError("/dev/full did not return ENOSPC")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", default="/usr/local/bin/mcpshka")
    parser.add_argument("--mcp-port", type=int, default=18765)
    parser.add_argument("--tunnel-port", type=int, default=18766)
    args = parser.parse_args()

    before = wait_http("http://127.0.0.1:8765/healthz")
    results = [
        scenario_tunnel_drop(args.tunnel_port),
        scenario_mcpshka_kill(args.binary, args.mcp_port),
        scenario_disk_full(),
    ]
    after = wait_http("http://127.0.0.1:8765/healthz")
    ok = before == 200 and after == 200 and all(item["ok"] for item in results)
    print(json.dumps({
        "schema": "mcpshka.p0-fault-lab/v1",
        "ok": ok,
        "production_health_before": before,
        "production_health_after": after,
        "scenarios": results,
    }, sort_keys=True))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
