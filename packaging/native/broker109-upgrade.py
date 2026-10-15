#!/usr/bin/python3
"""One independently authorized root operation; no arguments or shell commands."""
import datetime as dt
import contextlib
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
import urllib.request

SOURCE = Path('/root/repos/mcpshka/.agents/worktrees/release-tests-20261014/bin/mcpshka-broker-0.1.109.candidate')
TARGET = Path('/usr/local/libexec/mcpshka-broker')
STATE = Path('/var/lib/mcpshka-executor')
PREVIOUS_SHA = '2d8fdf811e9a9319287f5f963b7685c055e2f49c74c62fdca3b455c0e6594783'
CANDIDATE_SHA = '03fa67e1a2cb873f3aada0957b334a922e8be22a3808a7eb13c336f10fcd0aba'
SOURCE_COMMIT = 'd90e1a21507f6539a6f192188061ec3745f83931'
UNIT = 'mcpshka-broker.service'


def digest(data):
    return hashlib.sha256(data).hexdigest()


def read_fixed(path, owner=0, limit=128 << 20):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as f:
        s = os.fstat(f.fileno())
        if (not stat.S_ISREG(s.st_mode) or s.st_uid != owner or s.st_nlink != 1
                or s.st_mode & 0o022 or not 0 < s.st_size <= limit):
            raise RuntimeError('unsafe or oversized input: HOLD')
        data = f.read(limit + 1)
        if len(data) != s.st_size:
            raise RuntimeError('input changed while reading: HOLD')
        return data


def sync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def atomic_write(path, data, mode):
    fd, name = tempfile.mkstemp(prefix='.broker109-', dir=path.parent)
    try:
        with os.fdopen(fd, 'wb') as f:
            os.fchmod(f.fileno(), mode)
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.replace(name, path)
        sync_dir(path.parent)
    finally:
        if os.path.exists(name):
            os.unlink(name)


def receipt(directory, state):
    data = {'state': state, 'source_commit': SOURCE_COMMIT,
            'authorization': 'independent-root-operator',
            'operator_sha256': digest(Path(__file__).read_bytes()),
            'previous_sha256': PREVIOUS_SHA, 'candidate_sha256': CANDIDATE_SHA,
            'timestamp': dt.datetime.now(dt.timezone.utc).isoformat()}
    atomic_write(directory / 'receipt.json', json.dumps(data).encode() + b'\n', 0o600)


def quiet_tasks(directory):
    paths = []
    for count, p in enumerate(directory.iterdir(), 1):
        if count > 2000:
            raise RuntimeError('task inspection budget exceeded: HOLD')
        if re.fullmatch(r'(task|passkey)-[0-9a-f]{32}\.json', p.name):
            paths.append(p)
            if len(paths) > 1000:
                raise RuntimeError('task inspection budget exceeded: HOLD')
    now = dt.datetime.now(dt.timezone.utc)
    for p in paths:
        value = json.loads(read_fixed(p, limit=65536))
        expires = dt.datetime.fromisoformat(value['expires_at'].replace('Z', '+00:00'))
        if expires.tzinfo is None:
            raise RuntimeError('ambiguous task expiry: HOLD')
        if expires > now and value.get('state') not in ('rolled_back', 'revoked'):
            raise RuntimeError('active privileged task or passkey challenge: HOLD')


def call(*argv, timeout=20):
    result = subprocess.run(argv, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            timeout=timeout, env={'PATH': '/usr/sbin:/usr/bin:/sbin:/bin', 'HOME': '/root'})
    if result.returncode or len(result.stdout) > 8192:
        raise RuntimeError('fixed maintenance command failed: HOLD')
    return result.stdout


def health(expected_sha):
    call('/usr/bin/systemctl', 'is-active', '--quiet', UNIT, timeout=2)
    pid = int(call('/usr/bin/systemctl', 'show', '--value', '--property=MainPID', UNIT, timeout=2).strip())
    if pid <= 0:
        raise RuntimeError('broker process missing')
    with open(f'/proc/{pid}/exe', 'rb') as f:
        data = f.read((128 << 20) + 1)
    if len(data) > 128 << 20 or digest(data) != expected_sha:
        raise RuntimeError('running broker does not match the pinned binary')
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open('http://127.0.0.1:8765/healthz', timeout=2) as response:
        value = json.loads(response.read(2049))
    if value.get('version') != '0.1.108' or value.get('status') != 'ok':
        raise RuntimeError('existing controller health/version changed')
    call('/usr/bin/systemctl', 'is-active', '--quiet', 'mcpshka-tunnel.service', timeout=2)
    with opener.open('http://127.0.0.1:8768/readyz', timeout=2) as response:
        if response.read(2049).strip() != b'ready':
            raise RuntimeError('controller tunnel is not ready')


def wait_health(expected_sha):
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        try:
            health(expected_sha)
            return
        except (RuntimeError, OSError, ValueError, subprocess.TimeoutExpired):
            time.sleep(1)
    raise RuntimeError('broker health deadline exceeded')


def check_protocol():
    result = json.loads(call(str(TARGET), 'root-task', 'inspect'))
    if (result.get('plan_version') != 1 or result.get('state') != 'available'
            or result.get('scope') != 'homeassistant_automations'):
        raise RuntimeError('broker protocol is incompatible')


def main():
    if os.geteuid() != 0 or len(os.sys.argv) != 1:
        raise RuntimeError('independently authorized root invocation required')
    script = Path(__file__).absolute()
    read_fixed(script, limit=65536)
    for p in (STATE, TARGET.parent):
        s = p.lstat()
        if p.resolve() != p or not stat.S_ISDIR(s.st_mode) or s.st_uid != 0 or s.st_mode & 0o022:
            raise RuntimeError('unsafe maintenance directory: HOLD')
    if STATE.stat().st_mode & 0o077:
        raise RuntimeError('root state must remain private')
    previous = read_fixed(TARGET)
    if digest(previous) == CANDIDATE_SHA:
        health(CANDIDATE_SHA)
        check_protocol()
        print('BROKER_109_ALREADY_VERIFIED; no mutation')
        return
    if digest(previous) != PREVIOUS_SHA or SOURCE.resolve() != SOURCE:
        raise RuntimeError('installed broker or candidate path changed: HOLD')
    candidate = read_fixed(SOURCE, owner=994)
    if digest(candidate) != CANDIDATE_SHA:
        raise RuntimeError('candidate checksum mismatch: HOLD')
    space = os.statvfs(STATE)
    if space.f_bavail * space.f_frsize < max(3 << 30, space.f_blocks * space.f_frsize // 10) + len(previous) + len(candidate):
        raise RuntimeError('disk reserve insufficient: HOLD')
    with contextlib.ExitStack() as stack:
        for path in (Path('/run/mcpshka-self-deploy.lock'), STATE / 'ha-automations.lock'):
            fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
            lock = stack.enter_context(os.fdopen(fd, 'rb+'))
            s = os.fstat(lock.fileno())
            if not stat.S_ISREG(s.st_mode) or s.st_uid != 0 or s.st_nlink != 1 or s.st_mode & 0o077:
                raise RuntimeError('unsafe maintenance lock')
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        health(PREVIOUS_SHA)
        quiet_tasks(STATE)
        directory = Path(tempfile.mkdtemp(prefix='broker-upgrade-0.1.109.', dir=STATE))
        receipt(directory, 'PREPARED')
        stopped = changed = False
        try:
            stopped = True
            call('/usr/bin/systemctl', 'stop', UNIT)
            if int(call('/usr/bin/systemctl', 'show', '--value', '--property=MainPID', UNIT).strip()) != 0:
                raise RuntimeError('previous broker still running')
            quiet_tasks(STATE)
            if digest(read_fixed(TARGET)) != PREVIOUS_SHA:
                raise RuntimeError('installed broker changed during maintenance')
            atomic_write(directory / 'previous', previous, 0o600)
            if digest(read_fixed(directory / 'previous')) != PREVIOUS_SHA:
                raise RuntimeError('backup verification failed: HOLD')
            receipt(directory, 'SWAPPING')
            changed = True
            atomic_write(TARGET, candidate, 0o755)
            call('/usr/bin/systemctl', 'start', UNIT)
            # Requires= stops the controller when its broker is stopped.
            call('/usr/bin/systemctl', 'start', 'mcpshka.service')
            call('/usr/bin/systemctl', 'start', 'mcpshka-tunnel.service')
            wait_health(CANDIDATE_SHA)
            check_protocol()
            receipt(directory, 'HELPER_VERIFIED')
        except BaseException:
            try:
                if changed:
                    backup = read_fixed(directory / 'previous')
                    if digest(backup) != PREVIOUS_SHA or digest(read_fixed(TARGET)) not in (PREVIOUS_SHA, CANDIDATE_SHA):
                        raise RuntimeError('rollback identity changed: HOLD')
                    atomic_write(TARGET, backup, 0o755)
                if stopped:
                    call('/usr/bin/systemctl', 'restart', UNIT)
                    call('/usr/bin/systemctl', 'start', 'mcpshka.service')
                    call('/usr/bin/systemctl', 'start', 'mcpshka-tunnel.service')
                    wait_health(PREVIOUS_SHA)
                receipt(directory, 'ROLLED_BACK' if changed else 'ABORTED')
            except BaseException:
                receipt(directory, 'ROLLBACK_FAILED_HOLD')
                raise RuntimeError(f'rollback unverified; preserve {directory}') from None
            raise RuntimeError(f'upgrade failed; previous broker verified; preserve {directory}') from None
        print(f'BROKER_109_HELPER_VERIFIED; backup/receipt retained: {directory}')
        print('Owner WebAuthn, automatic task execution and frontend deploy still require verification.')


if __name__ == '__main__':
    main()
