#!/usr/bin/python3
"""MCP-368: separately approved confirmation of an already restored pair.

No rollback, restart, chmod, SQLite access, or edits to original audit.
Run only as a SHA-pinned approved task with a separate Face ID.
"""
import fcntl
import hashlib
import json
import os
import re
import stat
import subprocess
import sys
import urllib.request

OWNER = 0
BIN = "/root/repos/mcpshka/bin"
ROOT = "/var/lib/mcpshka-executor"
REPORTS = "/var/lib/mcpshka-release-apply"
LOCK = "/run/mcpshka-self-deploy.lock"
CONTROLLER = "/usr/local/bin/mcpshka"
BROKER = "/usr/local/libexec/mcpshka-broker"
RESOURCES = "/etc/systemd/system/mcpshka-broker.service.d/90-mcpshka-release-resources.conf"
VERSION = "0.27.16"
PREVIOUS = "0.27.15"
OPERATION = "98e7f6d196620675742eb0a84c710d80"
PLAN_SHA = "5ac948c3ea6f3569a6569bb5aa115c4e10e794a610296a248f974c34e3b4be93"
SCHEMA = "mcpshka.paired-rollback-recovery/v1"
AUDIT_SCHEMA = "mcpshka.paired-upgrade-audit/v1"


def hold(reason):
    raise ValueError(reason + ": HOLD")


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def safe_dir(path):
    item = os.lstat(path)
    if not stat.S_ISDIR(item.st_mode) or item.st_uid != OWNER or stat.S_IMODE(item.st_mode) != 0o700:
        hold("unsafe root directory")
    if os.path.realpath(path) != path:
        hold("aliased root directory")


def read(path, limit):
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
    fd = os.open(path, flags)
    with os.fdopen(fd, "rb") as f:
        first = os.fstat(f.fileno())
        if (not stat.S_ISREG(first.st_mode) or first.st_uid != OWNER or first.st_nlink != 1
                or first.st_size <= 0 or first.st_size > limit or first.st_mode & 0o022):
            hold("unsafe protected file")
        data = f.read(limit + 1)
        last, named = os.fstat(f.fileno()), os.lstat(path)
    fields = ("st_dev", "st_ino", "st_mode", "st_uid", "st_nlink", "st_size", "st_mtime_ns", "st_ctime_ns")
    if len(data) != first.st_size or any(getattr(first, x) != getattr(last, x) or
                                          getattr(first, x) != getattr(named, x) for x in fields):
        hold("protected file changed during read")
    return data


def unique_json(raw):
    def pairs(items):
        out = {}
        for k, v in items:
            if k in out:
                hold("duplicate JSON field")
            out[k] = v
        return out
    return json.loads(raw, object_pairs_hook=pairs)


def fixed(command, *args):
    done = subprocess.run([command, *args], env={"PATH": "/usr/bin:/bin", "LANG": "C"},
                          capture_output=True, timeout=8, check=True)
    if len(done.stdout) > 4096:
        hold("oversized systemd answer")
    return done.stdout.decode("ascii")


def worker_stopped(unit):
    if not re.fullmatch(r"mcpshka-release-apply-[a-z0-9-]{1,64}", unit):
        hold("untrusted release worker identity")
    lines = fixed("/usr/bin/systemctl", "show", "--property=ActiveState,MainPID", unit).strip().splitlines()
    if len(lines) != 2 or set(x.split("=", 1)[0] for x in lines) != {"ActiveState", "MainPID"}:
        hold("worker state ambiguous")
    state = dict(x.split("=", 1) for x in lines)
    if state["MainPID"] != "0" or state["ActiveState"] not in ("inactive", "failed"):
        hold("original worker still live")


def process_image(unit, target):
    pid = fixed("/usr/bin/systemctl", "show", "--value", "--property=MainPID", unit).strip()
    if not re.fullmatch(r"[1-9][0-9]{0,8}", pid):
        hold("running pair PID unavailable")
    exe = "/proc/" + pid + "/exe"
    if os.readlink(exe) != target:
        hold("running image differs from installed target")
    # /proc/PID/exe may carry multiple links; it is not a protected regular backup.
    with open(exe, "rb") as f:
        raw = f.read(128 << 20 | 1)
    if not raw or len(raw) > 128 << 20:
        hold("running image is oversized")
    return digest(raw)


def live_health():
    for unit in ("mcpshka-broker.service", "mcpshka.service", "mcpshka-tunnel.service"):
        if fixed("/usr/bin/systemctl", "is-active", unit).strip() != "active":
            hold("release service not active")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    for url, maximum in (("http://127.0.0.1:8765/healthz", 2048),
                         ("http://127.0.0.1:8768/readyz", 32)):
        with opener.open(url, timeout=3) as response:
            if response.status != 200:
                hold("health HTTP status")
            raw = response.read(maximum + 1)
        if len(raw) > maximum:
            hold("health response too long")
        if url.endswith("/healthz"):
            h = unique_json(raw)
            if h.get("version") != PREVIOUS or h.get("status") != "ok":
                hold("restored controller health mismatch")
        elif raw.strip() != b"ready":
            hold("tunnel readiness mismatch")


def reconcile():
    if os.geteuid() != 0:
        hold("root approval required")
    safe_dir(ROOT)
    # Existing locks are flocked exclusively through read-only descriptors:
    # the approved task's strict filesystem sandbox need not write either lock.
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC
    with os.fdopen(os.open(LOCK, flags), "rb", buffering=0) as deploy, os.fdopen(
            os.open(ROOT + "/ha-automations.lock", flags), "rb", buffering=0) as task:
        for fd in (deploy, task):
            info = os.fstat(fd.fileno())
            if not stat.S_ISREG(info.st_mode) or info.st_uid != OWNER or info.st_nlink != 1 or info.st_mode & 0o022:
                hold("unsafe root lock")
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        plan = read(BIN + "/mcpshka-coordinated-release-" + VERSION + ".json", 16384)
        if digest(plan) != PLAN_SHA:
            hold("original manifest digest changed")
        p = unique_json(plan)
        if (p.get("schema") != "mcpshka.coordinated-upgrade/v2" or
                p.get("operation_id") != OPERATION or p.get("version") != VERSION or
                p.get("current_version") != PREVIOUS):
            hold("original plan differs from approved operation")
        audit = ROOT + "/coordinated-upgrades"
        safe_dir(audit)
        work = audit + "/" + OPERATION
        safe_dir(work)
        entries = sorted(x for x in os.listdir(work) if x.endswith(".json"))
        if not 1 <= len(entries) <= 128 or not re.fullmatch(r"[0-9]+-ROLLBACK_FAILED\.json", entries[-1]):
            hold("original terminal audit missing")
        failure = read(work + "/" + entries[-1], 65536)
        event = unique_json(failure)
        if event.get("schema") != AUDIT_SCHEMA or event.get("state") != "ROLLBACK_FAILED":
            hold("original terminal audit changed")
        safe_dir(REPORTS)
        report = unique_json(read(REPORTS + "/" + VERSION + ".json", 16384))
        if report.get("operation_id") != OPERATION or report.get("version") != VERSION:
            hold("original worker report mismatch")
        unit = report.get("unit")
        if not isinstance(unit, str):
            hold("missing original worker")
        worker_stopped(unit)
        for path, want in ((work + "/controller.previous", p["current_controller_sha256"]),
                           (work + "/broker.previous", p["current_broker_sha256"]),
                           (CONTROLLER, p["current_controller_sha256"]),
                           (BROKER, p["current_broker_sha256"])):
            if digest(read(path, 128 << 20)) != want:
                hold("installed or backup pair differs from original plan")
        marker = work + "/broker.resources.absent"
        previous = work + "/broker.resources.previous"
        if os.path.lexists(marker):
            if os.path.lexists(previous) or read(marker, 4096) != b"absent" or os.path.lexists(RESOURCES):
                hold("broker resources not restored")
        elif not os.path.lexists(previous) or read(previous, 4096) != read(RESOURCES, 4096):
            hold("broker resources not restored")
        prior = work + "/controller.prior-rollback"
        if os.path.lexists(prior) and read(prior, 128 << 20) != read(CONTROLLER + ".previous", 128 << 20):
            hold("rollback reference not restored")
        live_health()
        if process_image("mcpshka.service", CONTROLLER) != p["current_controller_sha256"] or (
            process_image("mcpshka-broker.service", BROKER) != p["current_broker_sha256"]
        ):
            hold("running pair differs from restored images")
        receipt = {"schema": SCHEMA, "operation_id": OPERATION, "version": VERSION,
                   "restored_version": PREVIOUS, "plan_sha256": PLAN_SHA, "failure_sha256": digest(failure),
                   "controller_sha256": p["current_controller_sha256"],
                   "broker_sha256": p["current_broker_sha256"], "worker_unit": unit}
        raw = json.dumps(receipt, sort_keys=True, separators=(",", ":")).encode()
        outdir = REPORTS + "/rollback-recovery"
        try:
            os.mkdir(outdir, 0o700)
        except FileExistsError:
            pass
        safe_dir(outdir)
        path = outdir + "/" + OPERATION + ".json"
        try:
            fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o600)
        except FileExistsError:
            if read(path, 4096) != raw:
                hold("different recovery receipt exists")
        else:
            with os.fdopen(fd, "wb") as file:
                file.write(raw)
                file.flush()
                os.fsync(file.fileno())
            folder = os.open(outdir, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
            try:
                os.fsync(folder)
            finally:
                os.close(folder)
        return {"state": "RECOVERED", "operation_id": OPERATION, "restored_version": PREVIOUS,
                "original_state": "ROLLBACK_FAILED", "receipt_sha256": digest(raw)}


if __name__ == "__main__":
    try:
        if len(sys.argv) != 1:
            hold("no command arguments accepted")
        print(json.dumps(reconcile(), sort_keys=True))
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print("recovery HOLD: " + str(error)[:200], file=sys.stderr)
        sys.exit(1)
