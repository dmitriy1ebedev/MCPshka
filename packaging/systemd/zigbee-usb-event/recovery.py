"""One device event, one guarded Zigbee2MQTT start. Never changes USB power."""
import fcntl
import hashlib
import json
import os
import re
import stat
import subprocess
import time
from pathlib import Path

DOCKER = ("/usr/bin/docker", "--host", "unix:///run/docker.sock")
UDEV = "/usr/bin/udevadm"
PREFIX = "/dev/serial/by-id/usb-SONOFF_"
NAME = "zigbee2mqtt"
ADMIN = Path("/etc/mcpshka/zigbee-usb-event")
STATE = Path("/var/lib/mcpshka-zigbee-usb-event")
ID_RE = re.compile(r"[0-9a-f]{64}")
SERIAL_RE = re.compile(r"[A-Za-z0-9]{8,64}")


class Unknown(Exception):
    """Observation unavailable or mutation outcome unconfirmed."""


def missing_episode(device, snapshot):
    """Return exact immutable container and failed-start timestamp, not a verdict on ordinary exits."""
    if not isinstance(snapshot, dict) or snapshot.get("Name") != "/" + NAME:
        return None
    cid = snapshot.get("Id")
    if not isinstance(cid, str) or not ID_RE.fullmatch(cid):
        return None
    state, host = snapshot.get("State"), snapshot.get("HostConfig")
    if not isinstance(state, dict) or not isinstance(host, dict):
        return None
    if state.get("Status") != "exited" or state.get("ExitCode") != 1:
        return None
    if any(state.get(field) is not False for field in ("Running", "Restarting", "Paused", "Dead")):
        return None
    policy = host.get("RestartPolicy")
    if not isinstance(policy, dict) or policy.get("Name") != "unless-stopped":
        return None
    devices = host.get("Devices")
    expected = {"PathOnHost": device, "PathInContainer": "/dev/ttyUSB0", "CgroupPermissions": "rwm"}
    if devices != [expected]:
        return None
    expected_error = f'error gathering device information while adding custom device "{device}": no such file or directory'
    if state.get("Error") != expected_error:
        return None
    end = state.get("FinishedAt")
    if not isinstance(end, str) or not re.fullmatch(r"20\d\d-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z", end):
        return None
    return cid, end


def recover(device, adapter, inspect, paused, claim, start, settle):
    if paused():
        return "MAINTENANCE"
    token = adapter()
    if token is None:
        return "WAIT_ADAPTER"
    episode = missing_episode(device, inspect())
    if episode is None:
        return "NO_ACTION"
    settle()
    if adapter() != token:
        return "WAIT_ADAPTER"
    if missing_episode(device, inspect()) != episode:
        return "CHANGED"
    if paused():
        return "MAINTENANCE"
    if adapter() != token:
        return "WAIT_ADAPTER"
    digest = hashlib.sha256("\0".join((device, *episode)).encode()).hexdigest()
    if not claim(digest):
        return "ALREADY_CLAIMED"
    # The durable intent precedes the only mutation. Do not retry on timeout.
    try:
        start(episode[0])
    except Unknown:
        return "START_UNKNOWN"
    return "START_SUBMITTED"


def run(args, timeout=5):
    try:
        completed = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                   stderr=subprocess.DEVNULL, timeout=timeout, check=True,
                                   env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"})
        if len(completed.stdout) > 1024 * 1024:
            raise Unknown()
        return completed.stdout
    except (OSError, subprocess.SubprocessError) as err:
        raise Unknown() from err


def docker_snapshot():
    try:
        # Project only the fields used for a decision. Never emit Docker config/env.
        projection = ('{"Id":{{json .Id}},"Name":{{json .Name}},"State":{{json .State}},'
                      '"HostConfig":{"Devices":{{json .HostConfig.Devices}},'
                      '"RestartPolicy":{{json .HostConfig.RestartPolicy}}}}')
        return json.loads(run((*DOCKER, "inspect", "--type", "container", "--format", projection, NAME)))
    except (Unknown, ValueError):
        return None


def adapter_token(device, serial):
    try:
        link = Path(device)
        if not link.is_symlink():
            return None
        before = link.stat()
        if not stat.S_ISCHR(before.st_mode):
            return None
        props = dict(line.split("=", 1) for line in
                     run((UDEV, "info", "--query=property", "--name", device)).decode().splitlines()
                     if "=" in line)
        if (props.get("ID_VENDOR_ID"), props.get("ID_MODEL_ID"), props.get("ID_SERIAL_SHORT")) != ("10c4", "ea60", serial):
            return None
        after = link.stat()
        if (before.st_ino, before.st_rdev, before.st_ctime_ns) != (after.st_ino, after.st_rdev, after.st_ctime_ns):
            return None
        return after.st_ino, after.st_rdev, after.st_ctime_ns
    except (Unknown, UnicodeError, OSError):
        return None


def marker_present(path):
    # A dangling symlink or inaccessible marker is a hold, never affirmative absence.
    try:
        path.lstat()
        return True
    except FileNotFoundError:
        return False


def claim_episode(digest, directory=STATE):
    marks = list(directory.glob("attempt-*"))
    if len(marks) >= 128 or any(time.time() - mark.stat().st_mtime < 1800 for mark in marks):
        return False
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW
    try:
        fd = os.open(directory / ("attempt-" + digest), flags, 0o600)
    except FileExistsError:
        return False
    with os.fdopen(fd, "wb") as marker:
        marker.write(b"reserved\n")
        marker.flush()
        os.fsync(marker.fileno())
    dirfd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(dirfd)
    finally:
        os.close(dirfd)
    return True


def main():
    device, serial = os.environ.get("ZIGBEE_BY_ID", ""), os.environ.get("ZIGBEE_USB_SERIAL", "")
    if (not device.startswith(PREFIX) or not re.fullmatch(r"/dev/serial/by-id/[A-Za-z0-9_.-]{1,200}", device)
            or not SERIAL_RE.fullmatch(serial)):
        print("CONFIG_HOLD")
        return 2
    try:
        with (STATE / "lock").open("ab") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            result = recover(device, lambda: adapter_token(device, serial), docker_snapshot,
                             lambda: not marker_present(ADMIN / "enabled") or marker_present(ADMIN / "maintenance"),
                             claim_episode, lambda cid: run((*DOCKER, "start", cid), timeout=15),
                             lambda: time.sleep(2))
    except (OSError, Unknown):
        print("OBSERVATION_HOLD")
        return 2
    print(result)
    return 2 if result == "START_UNKNOWN" else 0


if __name__ == "__main__":
    raise SystemExit(main())
