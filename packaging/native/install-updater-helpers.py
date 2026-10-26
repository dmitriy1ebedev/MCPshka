#!/usr/bin/python3 -I
"""Face ID-pinned refresh of the root updater helpers from a reviewed snapshot.

Only the fixed helpers below are replaced. The operator first runs --check,
reviews the printed plan and its digest, then runs --apply with that digest
under an active WebAuthn administrative session. Every replaced file keeps a
root-only previous copy and an append-only journal; a failed post-check
restores all of them. No generic root command, path or service is exposed.
"""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile
import time

LIBEXEC = Path("/usr/local/libexec")
HELPERS = {
    "state-store.py": "mcpshka-state-store.py",
    "state-backup.py": "mcpshka-state-backup.py",
    "release-probe.py": "mcpshka-release-probe.py",
}
LEDGER = Path("/var/lib/mcpshka-executor/updater-helpers")
SESSION = Path("/var/lib/mcpshka-executor/admin-session-current.json")
LOCK = Path("/run/mcpshka-self-deploy.lock")
STATE_ROOT = Path("/var/lib/mcpshka")
LIMIT = 1 << 20
OWNER = 0


def sha(data):
    return hashlib.sha256(data).hexdigest()


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":")).encode()


def read(path, limit=LIMIT):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        before = os.fstat(fd)
        if (not stat.S_ISREG(before.st_mode) or before.st_nlink != 1 or not 0 < before.st_size <= limit or
                before.st_uid != OWNER or before.st_mode & 0o022):
            raise ValueError("unsafe helper input: HOLD")
        data = os.read(fd, limit + 1)
        after = os.fstat(fd)
        if len(data) != before.st_size or (before.st_mtime_ns, before.st_ctime_ns) != (after.st_mtime_ns, after.st_ctime_ns):
            raise ValueError("changed helper input: HOLD")
        return data
    finally:
        os.close(fd)


def safe_dir(path, mode=None):
    st = path.lstat()
    if not stat.S_ISDIR(st.st_mode) or st.st_uid != OWNER or st.st_mode & 0o022 or (mode is not None and stat.S_IMODE(st.st_mode) != mode):
        raise ValueError("unsafe root directory: HOLD")
    for parent in path.parents:
        st = parent.lstat()
        if not stat.S_ISDIR(st.st_mode) or st.st_uid != 0 or (st.st_mode & 0o022 and not st.st_mode & stat.S_ISVTX):
            raise ValueError("unsafe root directory parent: HOLD")


def sync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def write_new(path, data, mode=0o600):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, mode)
    with os.fdopen(fd, "wb") as f:
        f.write(data)
        f.flush()
        os.fchmod(f.fileno(), mode)
        os.fsync(f.fileno())
    sync_dir(path.parent)


def replace(target, data):
    fd, tmp = tempfile.mkstemp(prefix=".mcpshka-helper-", dir=target.parent)
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(data)
            f.flush()
            os.fchmod(f.fileno(), 0o755)
            os.fsync(f.fileno())
        os.replace(tmp, target)
        sync_dir(target.parent)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def journal(operation, state):
    when = str(time.time_ns())
    write_new(LEDGER / operation / (when + "-" + state + ".json"),
              canonical({"schema": "mcpshka.updater-helpers-audit/v1", "state": state, "at_ns": when}))


def plan(version, source):
    if not re.fullmatch(r"0\.[0-9]{1,3}\.[0-9]{1,6}", version):
        raise ValueError("invalid version")
    safe_dir(source)
    helpers = []
    for name, installed in sorted(HELPERS.items()):
        candidate = read(source / name)
        compile(candidate, name, "exec")
        current = read(LIBEXEC / installed)
        if sha(candidate) != sha(current):
            helpers.append({"name": name, "target": str(LIBEXEC / installed),
                            "sha256": sha(candidate), "current_sha256": sha(current)})
    if not helpers:
        raise ValueError("installed helpers already match the snapshot")
    body = {"schema": "mcpshka.updater-helpers/v1", "version": version, "source": str(source), "helpers": helpers}
    body["operation_id"] = sha(canonical(body))[:32]
    return body


def require_session(session_id, owner, generation):
    if not re.fullmatch("[a-f0-9]{32}", session_id) or not re.fullmatch("[a-zA-Z0-9_.-]{1,64}", owner) or generation <= 0:
        raise ValueError("Face ID administrative session pins required")
    current = json.loads(read(SESSION, limit=4096))
    if (current.get("state") != "active" or current.get("id") != session_id or current.get("owner") != owner or
            current.get("generation") != generation or current.get("policy") != "mcpshka-administration/v1" or
            current.get("auth_method") != "webauthn"):
        raise ValueError("Face ID administration revoked or superseded: HOLD")


def post_check():
    # The refreshed helper must still read the live authority read-only.
    if not (STATE_ROOT / "state.mode").exists():
        return
    proc = subprocess.run(["/usr/bin/python3", "-I", str(LIBEXEC / HELPERS["state-store.py"]), "status", str(STATE_ROOT)],
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=330,
                          env={"PATH": "/usr/bin:/bin", "LANG": "C", "LC_ALL": "C"})
    out = json.loads(proc.stdout[:4096] or b"{}")
    if proc.returncode or out.get("mode") != "sqlite-v1":
        raise RuntimeError("state helper post-check failed")


def locked(action):
    fd = os.open(LOCK, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        os.close(fd)
        raise ValueError("another deployment holds the lock: HOLD")
    try:
        return action()
    finally:
        os.close(fd)


def apply(body, digest):
    if sha(canonical(body)) != digest:
        raise ValueError("snapshot or installed helpers changed since review: HOLD")
    if not LEDGER.exists():
        os.mkdir(LEDGER, 0o700)
    safe_dir(LEDGER, 0o700)
    directory = LEDGER / body["operation_id"]
    os.mkdir(directory, 0o700)
    write_new(directory / "plan.json", canonical(body))
    journal(body["operation_id"], "STARTED")
    images = []
    for item in body["helpers"]:
        target = Path(item["target"])
        previous, candidate = read(target), read(Path(body["source"]) / item["name"])
        if sha(previous) != item["current_sha256"] or sha(candidate) != item["sha256"]:
            raise ValueError("helper changed during apply: HOLD")
        write_new(directory / (item["name"] + ".previous"), previous)
        images.append((target, candidate, previous))
    try:
        for target, candidate, _ in images:
            replace(target, candidate)
        post_check()
    except BaseException:
        for target, _, previous in images:
            replace(target, previous)
        journal(body["operation_id"], "ROLLED_BACK")
        raise
    journal(body["operation_id"], "SUCCEEDED")
    return {"operation_id": body["operation_id"], "state": "SUCCEEDED", "helpers": [i["name"] for i in body["helpers"]]}


def rollback(operation_id):
    if not re.fullmatch("[a-f0-9]{32}", operation_id):
        raise ValueError("invalid operation")
    directory = LEDGER / operation_id
    safe_dir(directory, 0o700)
    body = json.loads(read(directory / "plan.json"))
    images = []
    for item in body["helpers"]:
        target = Path(item["target"])
        previous = read(directory / (item["name"] + ".previous"))
        if sha(previous) != item["current_sha256"] or sha(read(target)) != item["sha256"]:
            raise ValueError("installed helper is not the one this operation wrote: HOLD")
        images.append((target, previous))
    for target, previous in images:
        replace(target, previous)
    journal(operation_id, "REVERTED")
    return {"operation_id": operation_id, "state": "REVERTED"}


def main():
    ap = argparse.ArgumentParser()
    mode = ap.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true")
    mode.add_argument("--apply", metavar="PLAN_SHA256")
    mode.add_argument("--rollback", metavar="OPERATION_ID")
    ap.add_argument("--version", default="")
    ap.add_argument("--source", default="")
    ap.add_argument("--session-id", default="")
    ap.add_argument("--owner", default="")
    ap.add_argument("--generation", type=int, default=0)
    args = ap.parse_args()
    if os.geteuid() != 0:
        raise ValueError("root only")
    os.umask(0o077)
    if args.rollback:
        require_session(args.session_id, args.owner, args.generation)
        out = locked(lambda: rollback(args.rollback))
    else:
        body = plan(args.version, Path(args.source))
        if args.check:
            out = {"plan": body, "plan_sha256": sha(canonical(body))}
        else:
            require_session(args.session_id, args.owner, args.generation)
            out = locked(lambda: apply(body, args.apply))
    print(json.dumps(out, sort_keys=True))


if __name__ == "__main__":
    main()
