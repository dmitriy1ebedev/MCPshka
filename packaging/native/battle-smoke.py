#!/usr/bin/env python3
"""Battle smoke for the installed MCPshka production MCP service.

Python 3.7+ stdlib only. Exercises the real HTTP MCP endpoint, not Go internals.
"""

import argparse
import json
import os
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8765"
ENV_FILE = "/etc/mcpshka/mcpshka.env"
AUTH_HEADER_FILE = "/etc/mcpshka/mcp-auth-header"


class MCPClient:
    def __init__(self, token):
        self.token = token
        self.session_id = None
        self.next_id = 1

    def _request(self, payload, path="/mcp", extra_headers=None):
        data = json.dumps(payload, separators=(",", ":")).encode("utf-8")
        headers = {
            "Authorization": "Bearer " + self.token,
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }
        if self.session_id:
            headers["Mcp-Session-Id"] = self.session_id
        if extra_headers:
            headers.update(extra_headers)
        req = urllib.request.Request(BASE + path, data=data, headers=headers, method="POST")
        with urllib.request.urlopen(req, timeout=5) as resp:
            sid = resp.headers.get("Mcp-Session-Id")
            if sid:
                self.session_id = sid
            return json.loads(resp.read().decode("utf-8"))

    def initialize(self):
        payload = {
            "jsonrpc": "2.0",
            "id": self.next_id,
            "method": "initialize",
            "params": {
                "protocolVersion": "2025-11-25",
                "capabilities": {},
                "clientInfo": {"name": "mcpshka-battle-smoke", "version": "1"},
            },
        }
        self.next_id += 1
        return self._request(payload)

    def tools(self):
        payload = {"jsonrpc": "2.0", "id": self.next_id, "method": "tools/list", "params": {}}
        self.next_id += 1
        return self._request(payload)

    def call_raw(self, name, args):
        payload = {
            "jsonrpc": "2.0",
            "id": self.next_id,
            "method": "tools/call",
            "params": {"name": name, "arguments": args},
        }
        self.next_id += 1
        return self._request(payload)

    def call(self, name, args):
        body = self.call_raw(name, args)
        if "error" in body:
            raise RuntimeError("%s RPC error: %s" % (name, body["error"]))
        result = body.get("result", {})
        if result.get("isError"):
            text = " ".join(
                item.get("text", "") for item in result.get("content", [])
                if item.get("type") == "text"
            )
            raise RuntimeError("%s tool error: %s" % (name, text))
        return result.get("structuredContent", {})

    def call_expect_error(self, name, args):
        body = self.call_raw(name, args)
        if "error" in body:
            return
        result = body.get("result", {})
        if result.get("isError"):
            return
        raise AssertionError("%s unexpectedly succeeded" % name)

    def download_range(self, path, start, end):
        req = urllib.request.Request(
            BASE + path,
            headers={
                "Authorization": "Bearer " + self.token,
                "Range": "bytes=%d-%d" % (start, end),
            },
            method="GET",
        )
        with urllib.request.urlopen(req, timeout=5) as resp:
            if resp.status != 206:
                raise AssertionError("artifact range status=%s" % resp.status)
            return resp.read()


def read_token():
    try:
        with open(AUTH_HEADER_FILE, "r") as f:
            header = f.read(4096).strip()
        if header.startswith("Bearer "):
            token = header[len("Bearer "):].strip()
            if token:
                return token
    except OSError:
        pass

    with open(ENV_FILE, "r") as f:
        for line in f:
            if line.startswith("MCPSHKA_TOKEN="):
                token = line.split("=", 1)[1].strip()
                if token:
                    return token
    raise RuntimeError("MCP bearer credential not found")


def wait_job(client, job_id, timeout=15):
    deadline = time.time() + timeout
    while time.time() < deadline:
        state = client.call("job_status", {"job_id": job_id})
        if state.get("state") not in ("running", "cancelling"):
            return state
        time.sleep(0.05)
    raise RuntimeError("job %s did not finish in %.1fs" % (job_id, timeout))


def docker_names():
    try:
        out = subprocess.check_output(
            ["docker", "ps", "--format", "{{.Names}}"],
            stderr=subprocess.STDOUT,
            universal_newlines=True,
            timeout=5,
        )
        return sorted(x for x in out.splitlines() if x)
    except Exception:
        return None


def pass_line(name, detail=""):
    if detail:
        print("PASS %-20s %s" % (name, detail))
    else:
        print("PASS %s" % name)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--diag", action="store_true", help="also run real DIAG project_test")
    args = parser.parse_args()

    before_docker = docker_names()
    token = read_token()
    client = MCPClient(token)

    init = client.initialize()
    server = init["result"]["serverInfo"]
    installed = subprocess.check_output(
        ["/usr/local/bin/mcpshka", "version"], universal_newlines=True
    ).strip()
    if server["name"] != "MCPshka" or server["version"] not in installed:
        raise AssertionError("server/binary version mismatch: %r vs %r" % (server, installed))
    pass_line("initialize", "%s %s" % (server["name"], server["version"]))

    listed = client.tools()["result"]["tools"]
    names = {tool["name"] for tool in listed}
    required = {
        "protected_core_list", "device_status", "exec_start", "job_status", "job_output", "job_cancel",
        "fs_read", "fs_patch", "artifact_get", "project_detect", "project_test",
        "project_build", "broker_install", "project_lease_acquire", "project_lease_status",
        "project_lease_release", "idempotency_status", "git_status",
    }
    missing = sorted(required - names)
    if missing:
        raise AssertionError("missing tools: %s" % ", ".join(missing))
    pass_line("tool-surface", "%d tools" % len(names))

    status = client.call("device_status", {})
    if status.get("hostname") == "":
        raise AssertionError("device_status missing hostname")
    pass_line("device-status", status.get("hostname", "?"))

    core = client.call("protected_core_list", {})
    core_names = {item.get("name") for item in core.get("components", [])}
    required_core = {"auth", "policy", "approval", "updater", "rescue", "privileged-broker", "protected-core-manifest"}
    if not required_core.issubset(core_names):
        raise AssertionError("protected core manifest incomplete: %r" % sorted(core_names))
    pass_line("protected-core", "%d components" % len(core_names))

    idem_key = "battle-%d-%d" % (os.getpid(), int(time.time()))
    idem_args = {
        "command": "printf",
        "args": ["idempotency-smoke\\n"],
        "workdir": "/tmp",
        "timeout_seconds": 30,
        "output_limit_bytes": 4096,
        "idempotency_key": idem_key,
    }
    idem_first = client.call("exec_start", idem_args)
    idem_second = client.call("exec_start", idem_args)
    if idem_first.get("id") != idem_second.get("id"):
        raise AssertionError("idempotent retry launched duplicate jobs")
    idem_done = wait_job(client, idem_first["id"], timeout=5)
    if idem_done.get("state") != "done":
        raise AssertionError("idempotent job failed: %r" % idem_done)
    idem_status = client.call("idempotency_status", {"key": idem_key})
    if idem_status.get("state") != "completed" or idem_status.get("operation") != "exec_start":
        raise AssertionError("idempotency status mismatch: %r" % idem_status)
    client.call_expect_error(
        "exec_start",
        {
            "command": "printf",
            "args": ["different\\n"],
            "workdir": "/tmp",
            "idempotency_key": idem_key,
        },
    )
    pass_line("idempotency", "retry reused original job")

    lease = client.call(
        "project_lease_acquire",
        {"path": "/root/repos", "owner": "battle-smoke"},
    )
    lease_token = lease.get("token")
    if not lease_token or lease.get("status", {}).get("owner") != "battle-smoke":
        raise AssertionError("lease acquire result invalid: %r" % lease)
    held = client.call("project_lease_status", {"path": "/root/repos"})
    if not held.get("held") or held.get("owner") != "battle-smoke":
        raise AssertionError("lease status mismatch: %r" % held)
    client.call_expect_error(
        "project_lease_acquire",
        {"path": "/root/repos", "owner": "battle-smoke-conflict"},
    )
    client.call_expect_error(
        "project_lease_release",
        {"path": "/root/repos", "token": "wrong-token"},
    )
    released = client.call(
        "project_lease_release",
        {"path": "/root/repos", "token": lease_token},
    )
    if not released.get("released"):
        raise AssertionError("lease release failed: %r" % released)
    pass_line("project-lease", "single writer + token release")

    battle_dir = tempfile.mkdtemp(prefix=".mcpshka-battle-", dir="/root/repos")
    path = os.path.join(battle_dir, "sample.txt")
    symlink = os.path.join(battle_dir, "escape")
    try:
        with open(path, "w") as f:
            f.write("alpha beta\n")

        first = client.call("fs_read", {"path": path, "cursor": 0, "limit": 64})
        if first.get("text") != "alpha beta\n" or not first.get("sha256"):
            raise AssertionError("unexpected fs_read result")
        if first.get("trust") != "UNTRUSTED":
            raise AssertionError("fs_read missing UNTRUSTED label: %r" % first.get("trust"))
        git_diff = client.call("git_diff", {"path": "/root/repos/mcpshka", "cached": False, "context_lines": 0, "limit": 4096})
        if git_diff.get("trust") != "UNTRUSTED":
            raise AssertionError("git_diff missing UNTRUSTED label: %r" % git_diff.get("trust"))
        service_logs = client.call("service_logs", {"service": "mcpshka.service", "since_seconds": 60, "lines": 5, "max_bytes": 4096})
        if service_logs.get("trust") != "UNTRUSTED":
            raise AssertionError("service_logs missing UNTRUSTED label: %r" % service_logs.get("trust"))
        pass_line("trust-labels", "fs/git/journal=UNTRUSTED")
        patched = client.call(
            "fs_patch",
            {
                "path": path,
                "old_text": "alpha",
                "new_text": "omega",
                "expected_sha256": first["sha256"],
                "expected_replacements": 1,
            },
        )
        if patched.get("replacements") != 1:
            raise AssertionError("fs_patch replacement mismatch")
        second = client.call("fs_read", {"path": path, "cursor": 0, "limit": 64})
        if second.get("text") != "omega beta\n":
            raise AssertionError("fs_patch verification failed")
        pass_line("filesystem", "read/hash/atomic-patch")

        os.symlink("/etc/passwd", symlink)
        client.call_expect_error("fs_read", {"path": symlink, "cursor": 0, "limit": 32})
        pass_line("symlink-boundary", "escape rejected")

        ticket = client.call("artifact_get", {"path": path})
        chunk = client.download_range(ticket["download_path"], 0, 4)
        if chunk != b"omega":
            raise AssertionError("artifact range mismatch: %r" % chunk)
        pass_line("artifact-range", "5 bytes via ticket")
    finally:
        for candidate in (symlink, path):
            try:
                os.unlink(candidate)
            except OSError:
                pass
        try:
            os.rmdir(battle_dir)
        except OSError:
            pass

    flood = client.call(
        "exec_start",
        {
            "command": "seq",
            "args": ["1", "50000"],
            "workdir": "/tmp",
            "timeout_seconds": 30,
            "output_limit_bytes": 32768,
        },
    )
    flood_done = wait_job(client, flood["id"], timeout=10)
    if flood_done.get("state") != "done" or flood_done.get("exit_code") != 0:
        raise AssertionError("flood job failed: %r" % flood_done)
    if int(flood_done.get("output_dropped_bytes", 0)) <= 0:
        raise AssertionError("output quota did not drop excess bytes")
    output = client.call(
        "job_output",
        {"job_id": flood["id"], "stream": "stdout", "cursor": 0, "limit": 65536},
    )
    if int(output.get("total_bytes", 0)) > 32768:
        raise AssertionError("stored output exceeded quota")
    pass_line(
        "output-quota",
        "stored=%s dropped=%s" % (
            flood_done.get("output_stored_bytes"),
            flood_done.get("output_dropped_bytes"),
        ),
    )

    sleeper = client.call(
        "exec_start",
        {
            "command": "sleep",
            "args": ["30"],
            "workdir": "/tmp",
            "timeout_seconds": 60,
            "output_limit_bytes": 4096,
        },
    )
    sleeper_status = client.call("job_status", {"job_id": sleeper["id"]})
    proc = sleeper_status.get("process") or {}
    if not proc.get("alive") or int(proc.get("process_count", 0)) < 1:
        raise AssertionError("running process group not observed: %r" % proc)
    if not proc.get("leader_state") or int(proc.get("rss_bytes", 0)) <= 0:
        raise AssertionError("process observation missing state/RSS: %r" % proc)
    pass_line(
        "process-observe",
        "count=%s state=%s" % (proc.get("process_count"), proc.get("leader_state")),
    )
    client.call("job_cancel", {"job_id": sleeper["id"]})
    cancelled = wait_job(client, sleeper["id"], timeout=5)
    if cancelled.get("state") != "cancelled":
        raise AssertionError("cancel state=%r" % cancelled)
    pass_line("job-cancel", cancelled["state"])

    timeout_job = client.call(
        "exec_start",
        {
            "command": "sleep",
            "args": ["5"],
            "workdir": "/tmp",
            "timeout_seconds": 1,
            "output_limit_bytes": 4096,
        },
    )
    timed = wait_job(client, timeout_job["id"], timeout=5)
    if timed.get("state") != "timed_out":
        raise AssertionError("timeout state=%r" % timed)
    pass_line("job-timeout", timed["state"])

    if os.path.isdir("/root/repos/diag"):
        detected = client.call("project_detect", {"path": "/root/repos/diag"})
        if detected.get("root") != "/root/repos/diag":
            raise AssertionError("DIAG root mismatch: %r" % detected)
        client.call("git_status", {"path": "/root/repos/diag", "limit": 8192})
        pass_line("diag-detect", ",".join(detected.get("kinds", [])))

        if args.diag:
            real = client.call(
                "project_test",
                {
                    "path": "/root/repos/diag",
                    "timeout_seconds": 180,
                    "output_limit_bytes": 1048576,
                },
            )
            final = wait_job(client, real["job"]["id"], timeout=190)
            if final.get("state") != "done" or final.get("exit_code") != 0:
                err = client.call(
                    "job_output",
                    {
                        "job_id": real["job"]["id"],
                        "stream": "stderr",
                        "cursor": 0,
                        "limit": 16384,
                    },
                )
                raise AssertionError("DIAG test failed: %r stderr=%r" % (final, err.get("text")))
            pass_line("diag-project-test", "exit=0")

    after_docker = docker_names()
    if before_docker is not None and after_docker is not None and before_docker != after_docker:
        raise AssertionError("Docker running set changed during battle smoke")
    if before_docker is not None:
        pass_line("docker-side-effect", "%d running unchanged" % len(after_docker))

    active = subprocess.check_output(
        ["systemctl", "is-active", "mcpshka.service"], universal_newlines=True
    ).strip()
    if active != "active":
        raise AssertionError("mcpshka.service is %s" % active)
    pass_line("service-health", active)

    print("BATTLE_SMOKE=PASS")


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print("BATTLE_SMOKE=FAIL %s" % exc, file=sys.stderr)
        sys.exit(1)
