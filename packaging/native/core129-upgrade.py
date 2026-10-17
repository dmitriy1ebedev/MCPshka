#!/usr/bin/python3 -I
"""Fixed independently approved core129 transition; never called by MCP admission."""
import contextlib
import datetime as dt
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile
import time
import urllib.request

BUNDLE = Path('/root/repos/mcpshka/bin/mcpshka-core-0.1.129.2708762ea905.candidate')
MANIFEST_SHA = '66bd35f71970bc789db72d8e1031f989837356dba68435488c59fd2095af7662'
EXECUTOR = Path('/var/lib/mcpshka-executor')
STATE = EXECUTOR / 'core-upgrade-0.1.129'
SELF = Path('/usr/local/libexec/mcpshka-core129-upgrade.py')
SOURCE_OWNER = 994
FENCES = Path('/var/lib/mcpshka-deploy-fences')
CONTROL_LOCK = EXECUTOR / 'core129-upgrade.lock'
RESOURCE_LOCKS = (EXECUTOR / 'admin-session.lock',
                  Path('/var/lib/mcpshka-release-gates/.lock'),
                  Path('/run/mcpshka-self-deploy.lock'), EXECUTOR / 'ha-automations.lock')
PARTS = [
    dict(name='mcpshka-broker', target='/usr/local/libexec/mcpshka-broker', size=13075662,
         previous_sha256='03fa67e1a2cb873f3aada0957b334a922e8be22a3808a7eb13c336f10fcd0aba',
         candidate_sha256='2708762ea9058b58a1f816ca6f05378a454d46a2a7bd609609f0a571f574c390'),
    dict(name='release-gate.py', target='/usr/local/libexec/mcpshka-self-deploy', size=30099,
         previous_sha256='339997cc83a83a6466ae3653286b626b717ba5d51c6043182f80ba3c0b43b3fb',
         candidate_sha256='751509d7d30261f73f74279b248d0ad1891e1c127283074f6e05a96255158ecf'),
    dict(name='self-deploy.sh', target='/usr/local/libexec/mcpshka-self-deploy-guarded', size=10740,
         previous_sha256='24553b70ae2af0c47860e78b632a00e11dcb3f04325951710a25d2851e761fce',
         candidate_sha256='6b5a3addc1157b5a7e81e9f306c6a19e2e85d65407e990c05d1a1ea557b6b842'),
]
PHASES = {'PREPARED', 'APPROVED', 'LAUNCHING', 'ACTIVATING', 'VERIFIED',
          'ROLLING_BACK', 'ROLLED_BACK', 'ROLLBACK_FAILED_HOLD'}
ENV = {'PATH': '/usr/sbin:/usr/bin:/sbin:/bin', 'LANG': 'C', 'LC_ALL': 'C', 'HOME': '/root'}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def private_directory(path):
    info = path.lstat()
    if (path.resolve() != path or not stat.S_ISDIR(info.st_mode)
            or info.st_uid != os.geteuid() or stat.S_IMODE(info.st_mode) != 0o700):
        raise RuntimeError('unsafe private state directory: HOLD')


def read_fixed(path, owner=None, limit=32 << 20):
    owner = os.geteuid() if owner is None else owner
    if path.resolve() != path:
        raise RuntimeError('aliased input: HOLD')
    parent = path.parent.lstat()
    if not stat.S_ISDIR(parent.st_mode) or parent.st_uid != owner or parent.st_mode & 0o022:
        raise RuntimeError('unsafe component parent: HOLD')
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as f:
        before = os.fstat(f.fileno())
        if (not stat.S_ISREG(before.st_mode) or before.st_uid != owner
                or before.st_nlink != 1 or before.st_mode & 0o022
                or not 0 < before.st_size <= limit):
            raise RuntimeError('unsafe component or receipt: HOLD')
        data = f.read(limit + 1)
        after, named = os.fstat(f.fileno()), path.lstat()
        stable = ('st_dev', 'st_ino', 'st_size', 'st_mtime_ns', 'st_ctime_ns',
                  'st_uid', 'st_gid', 'st_mode', 'st_nlink')
        if (len(data) != before.st_size or any(getattr(before, k) != getattr(after, k) for k in stable)
                or (after.st_dev, after.st_ino) != (named.st_dev, named.st_ino)):
            raise RuntimeError('input changed while reading: HOLD')
        return data


def sync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def atomic_write(path, data, mode):
    fd, name = tempfile.mkstemp(prefix='.core129-', dir=path.parent)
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


@contextlib.contextmanager
def lock(path):
    fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
    with os.fdopen(fd, 'rb+') as f:
        info = os.fstat(fd)
        if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid()
                or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o600):
            raise RuntimeError('unsafe maintenance lock: HOLD')
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield


def resources(stack):
    for path in RESOURCE_LOCKS:
        stack.enter_context(lock(path))


def strict_json(raw):
    def pairs(values):
        out = {}
        for key, value in values:
            if key in out:
                raise RuntimeError('duplicate state field: HOLD')
            out[key] = value
        return out
    return json.loads(raw, object_pairs_hook=pairs)


def save(value):
    atomic_write(STATE / 'receipt.json', json.dumps(value, sort_keys=True).encode() + b'\n', 0o600)


def record():
    private_directory(STATE)
    value = strict_json(read_fixed(STATE / 'receipt.json', limit=8192))
    fields = {'schema', 'manifest_sha256', 'operator_sha256', 'phase', 'sequence',
              'action', 'authorization', 'approved_at'}
    if (set(value) != fields or value['schema'] != 'mcpshka.core-transition/v1'
            or value['manifest_sha256'] != MANIFEST_SHA
            or value['operator_sha256'] != digest(read_fixed(SELF, limit=65536))
            or value['phase'] not in PHASES or type(value['sequence']) is not int
            or not 0 <= value['sequence'] < 1 << 53
            or value['action'] not in ('', 'deploy', 'rollback')):
        raise RuntimeError('invalid core transition binding: HOLD')
    if value['phase'] != 'PREPARED' and (value['authorization'] != 'independent-root-operator'
                                      or not value['approved_at']):
        raise RuntimeError('independent core approval absent: HOLD')
    return value


def installed():
    observed = {}
    for part in PARTS:
        sha = digest(read_fixed(Path(part['target'])))
        if sha not in (part['previous_sha256'], part['candidate_sha256']):
            raise RuntimeError('foreign installed component: HOLD')
        observed[part['name']] = sha
    return observed


def rollback_barrier():
    try:
        info = FENCES.lstat()
    except FileNotFoundError:
        return
    if (FENCES.resolve() != FENCES or not stat.S_ISDIR(info.st_mode)
            or info.st_uid != os.geteuid() or info.st_mode & 0o022):
        raise RuntimeError('deployment fence authority unsafe: HOLD')
    if next(FENCES.iterdir(), None) is not None:
        raise RuntimeError('permanent deployment fences prevent downgrade to unaware helpers: HOLD')


def sealed():
    if digest(read_fixed(STATE / 'manifest.json', limit=16384)) != MANIFEST_SHA:
        raise RuntimeError('sealed manifest mismatch: HOLD')
    result = {}
    for part in PARTS:
        for prefix, field in (('previous-', 'previous_sha256'), ('candidate-', 'candidate_sha256')):
            key = prefix + part['name']
            result[key] = read_fixed(STATE / key)
            if digest(result[key]) != part[field]:
                raise RuntimeError('sealed component mismatch: HOLD')
    return result


def call(*args, timeout=20):
    result = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            timeout=timeout, env=ENV)
    if result.returncode or len(result.stdout) > 8192 or len(result.stderr) > 8192:
        raise RuntimeError('fixed maintenance command failed: HOLD')
    return result.stdout


def unit_active(sequence):
    if sequence == 0:
        return False
    result = subprocess.run(['/usr/bin/systemctl', 'show',
        '--property=LoadState', '--property=ActiveState', '--property=MainPID',
        'mcpshka-core129-' + str(sequence)], env=ENV, timeout=5,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if result.returncode not in (0, 1) or len(result.stdout) > 4096 or len(result.stderr) > 4096:
        raise RuntimeError('worker unit observation failed: HOLD')
    fields = dict(line.split('=', 1) for line in result.stdout.decode().splitlines() if '=' in line)
    if (set(fields) != {'LoadState', 'ActiveState', 'MainPID'}
            or fields['LoadState'] not in ('loaded', 'not-found') or not fields['MainPID'].isdigit()
            or fields['ActiveState'] not in ('active', 'activating', 'deactivating', 'inactive', 'failed')):
        raise RuntimeError('worker unit evidence invalid: HOLD')
    return fields['ActiveState'] not in ('inactive', 'failed') or fields['MainPID'] != '0'


def quiet_tasks():
    entries = list(EXECUTOR.iterdir())
    if len(entries) > 2000:
        raise RuntimeError('privileged task inventory budget: HOLD')
    session_path = EXECUTOR / 'admin-session-current.json'
    try:
        session = strict_json(read_fixed(session_path, limit=4096))
    except FileNotFoundError:
        session = {}
    if session and session.get('state') not in ('revoked', 'closed'):
        raise RuntimeError('administrative session active or ambiguous: HOLD')
    now = dt.datetime.now(dt.timezone.utc)
    for path in entries:
        if not re.fullmatch(r'(task|passkey)-[a-f0-9]{32}\.json', path.name):
            continue
        value = strict_json(read_fixed(path, limit=65536))
        if value.get('cancelled') or value.get('state') in ('rolled_back', 'closed', 'revoked'):
            continue
        if value.get('admin_session_id'):
            # No current grant means these generation-bound tasks cannot execute.
            continue
        expires = dt.datetime.fromisoformat(value['expires_at'].replace('Z', '+00:00'))
        if expires.tzinfo is None or expires > now:
            raise RuntimeError('active privileged task or challenge: HOLD')


def quiet_launchers():
    entries = list(Path('/proc').iterdir())
    if len(entries) > 4096:
        raise RuntimeError('launcher observation budget: HOLD')
    names = {'mcpshka-self-deploy', 'release-gate.py', 'self-deploy.sh', 'mcpshka-self-deploy-guarded'}
    for entry in entries:
        if not entry.name.isdigit() or int(entry.name) == os.getpid():
            continue
        try:
            with (entry / 'cmdline').open('rb') as f:
                raw = f.read(32769)
        except FileNotFoundError:
            continue
        if len(raw) > 32768:
            raise RuntimeError('launcher observation budget: HOLD')
        for arg in map(os.fsdecode, raw.split(b'\0')):
            if Path(arg).name in names or (arg.startswith('/var/lib/mcpshka-release-gates/') and arg.endswith('/helper.sh')):
                raise RuntimeError('deployment launcher active: HOLD')


def require_frontend():
    if digest(read_fixed(Path('/usr/local/bin/mcpshka'))) != 'a052d85c7cdf8251a79181d356de55a99345218ddc749a432e05a37b0304b6d2':
        raise RuntimeError('frontend identity changed: HOLD')


def frontend_health():
    require_frontend()
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open('http://127.0.0.1:8765/healthz', timeout=3) as r:
        body = json.loads(r.read(2049))
    if body.get('version') != '0.1.129' or body.get('status') != 'ok':
        raise RuntimeError('frontend health/version mismatch')


def health(candidate):
    frontend_health()
    expected = PARTS[0]['candidate_sha256' if candidate else 'previous_sha256']
    pid = int(call('/usr/bin/systemctl', 'show', '--value', '--property=MainPID', 'mcpshka-broker.service', timeout=3).strip())
    if pid <= 0:
        raise RuntimeError('broker process absent')
    with open('/proc/' + str(pid) + '/exe', 'rb') as f:
        if digest(f.read((32 << 20) + 1)) != expected:
            raise RuntimeError('running broker identity mismatch')
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open('http://127.0.0.1:8768/readyz', timeout=3) as r:
        if r.read(2049).strip() != b'ready':
            raise RuntimeError('tunnel not ready')
    if candidate:
        protocol = json.loads(call(PARTS[0]['target'], 'admin-session', 'inspect'))
        if protocol.get('protocol') != 1 or protocol.get('policy') != 'mcpshka-administration/v1':
            raise RuntimeError('administrative protocol mismatch')


def wait_healthy(check):
    deadline = time.monotonic() + 35
    while True:
        try:
            check()
            return
        except (RuntimeError, OSError, ValueError, subprocess.TimeoutExpired):
            if time.monotonic() >= deadline:
                raise RuntimeError('health deadline exceeded') from None
            time.sleep(1)


def prepare():
    with lock(CONTROL_LOCK), contextlib.ExitStack() as stack:
        private_directory(EXECUTOR)
        if STATE.exists():
            record()
            sealed()
            return status()
        resources(stack)
        blob = read_fixed(BUNDLE / 'manifest.json', owner=SOURCE_OWNER, limit=16384)
        if digest(blob) != MANIFEST_SHA or strict_json(blob).get('components') != PARTS:
            raise RuntimeError('fixed candidate manifest mismatch: HOLD')
        data = {}
        for part in PARTS:
            for prefix, path, owner, field in (
                ('candidate-', BUNDLE / part['name'], SOURCE_OWNER, 'candidate_sha256'),
                ('previous-', Path(part['target']), None, 'previous_sha256')):
                raw = read_fixed(path, owner=owner)
                if digest(raw) != part[field]:
                    raise RuntimeError('candidate or installed component changed: HOLD')
                data[prefix + part['name']] = raw
        space = os.statvfs(EXECUTOR)
        if space.f_bavail * space.f_frsize < max(3 << 30, space.f_blocks * space.f_frsize // 10) + (64 << 20):
            raise RuntimeError('disk reserve insufficient: HOLD')
        quiet_tasks()
        quiet_launchers()
        health(False)
        STATE.mkdir(mode=0o700)
        for name, raw in data.items():
            atomic_write(STATE / name, raw, 0o600)
        atomic_write(STATE / 'manifest.json', blob, 0o600)
        save(dict(schema='mcpshka.core-transition/v1', manifest_sha256=MANIFEST_SHA,
                  operator_sha256=digest(read_fixed(SELF, limit=65536)), phase='PREPARED',
                  sequence=0, action='', authorization='', approved_at=''))
        sync_dir(EXECUTOR)
    return status()


def approve(plan_sha):
    with lock(CONTROL_LOCK):
        value = record()
        sealed()
        if plan_sha != MANIFEST_SHA or value['phase'] not in ('PREPARED', 'APPROVED', 'ROLLED_BACK') or unit_active(value['sequence']):
            raise RuntimeError('exact independent approval not admissible: HOLD')
        if installed() != {p['name']: p['previous_sha256'] for p in PARTS}:
            raise RuntimeError('approval requires previous components: HOLD')
        if value['phase'] == 'APPROVED':
            return status()
        value.update(phase='APPROVED', authorization='independent-root-operator',
                     approved_at=dt.datetime.now(dt.timezone.utc).isoformat())
        save(value)
    return status()


def status():
    try:
        STATE.lstat()
    except FileNotFoundError:
        return dict(schema='mcpshka.core-transition/v1', state='NOT_PREPARED',
                    manifest_sha256=MANIFEST_SHA, retry_allowed=False, next_action='prepare')
    private_directory(STATE)
    try:
        (STATE / 'receipt.json').lstat()
    except FileNotFoundError:
        return dict(schema='mcpshka.core-transition/v1', state='PREPARATION_INCOMPLETE_HOLD',
                    manifest_sha256=MANIFEST_SHA, retry_allowed=False,
                    next_action='independent_root_inspection_preserve_snapshots')
    value = record()
    state = value['phase']
    if state in ('LAUNCHING', 'ACTIVATING', 'ROLLING_BACK'):
        state = 'RUNNING' if unit_active(value['sequence']) else 'UNKNOWN'
    next_action = 'follow_fixed_transition'
    if state == 'UNKNOWN':
        next_action = ('inspect_then_recover_rollback' if value['action'] == 'rollback'
                       else 'inspect_status_or_explicit_pinned_rollback')
    return dict(schema=value['schema'], state=state, phase=value['phase'],
                sequence=value['sequence'], manifest_sha256=MANIFEST_SHA,
                observed_components=installed(), retry_allowed=False,
                next_action=next_action)


def launch(action, recover_sequence=None):
    if action not in ('deploy', 'rollback'):
        raise RuntimeError('unsupported core action')
    with lock(CONTROL_LOCK):
        value = record()
        sealed()
        installed()
        if action == 'rollback':
            rollback_barrier()
        recovering = recover_sequence is not None
        if recovering and (action != 'rollback' or value['action'] != 'rollback'
                or value['phase'] not in ('LAUNCHING', 'ROLLING_BACK')
                or value['sequence'] != recover_sequence or unit_active(value['sequence'])):
            raise RuntimeError('rollback recovery sequence or worker evidence mismatch: HOLD')
        if not recovering and value['phase'] in ('LAUNCHING', 'ACTIVATING', 'ROLLING_BACK') and value['action'] == action:
            return status()
        if (action == 'deploy' and value['phase'] == 'VERIFIED') or (action == 'rollback' and value['phase'] == 'ROLLED_BACK'):
            return status()
        allowed = {'APPROVED'} if action == 'deploy' else {'LAUNCHING', 'ACTIVATING', 'VERIFIED', 'ROLLING_BACK', 'ROLLBACK_FAILED_HOLD'}
        if value['phase'] not in allowed or unit_active(value['sequence']):
            raise RuntimeError('worker active or action not admissible: HOLD')
        value.update(phase='LAUNCHING', action=action, sequence=value['sequence'] + 1)
        save(value)
    try:
        call('/usr/bin/systemd-run', '--unit=mcpshka-core129-' + str(value['sequence']),
             '--collect', '--property=Type=exec', '--property=RuntimeMaxSec=150',
             '--property=MemoryMax=256M', '--property=CPUQuota=100%', '--property=TasksMax=16',
             '/usr/bin/python3', '-I', '-S', str(SELF), 'worker', action, str(value['sequence']))
    except Exception:
        raise RuntimeError('worker launch UNKNOWN; inspect same transition; do not resubmit') from None
    return status()


def start_dependents():
    for unit in ('mcpshka-broker.service', 'mcpshka.service'):
        call('/usr/bin/systemctl', 'start', unit)
    wait_healthy(frontend_health)
    call('/usr/bin/systemctl', 'start', 'mcpshka-tunnel.service')


def replace_components(data, candidate):
    if not candidate:
        rollback_barrier()
    installed()
    for part in PARTS:
        raw = data[('candidate-' if candidate else 'previous-') + part['name']]
        atomic_write(Path(part['target']), raw, 0o755)


def stop_broker():
    call('/usr/bin/systemctl', 'stop', 'mcpshka-broker.service')
    if call('/usr/bin/systemctl', 'show', '--value', '--property=MainPID', 'mcpshka-broker.service').strip() != b'0':
        raise RuntimeError('broker still running: HOLD')
    quiet_tasks()
    quiet_launchers()


def worker(action, sequence):
    with lock(CONTROL_LOCK), contextlib.ExitStack() as stack:
        value = record()
        if value['phase'] != 'LAUNCHING' or value['action'] != action or value['sequence'] != sequence:
            raise RuntimeError('worker sequence superseded or already consumed: HOLD')
        resources(stack)
        data = sealed()
        observed = installed()
        if action == 'deploy' and observed != {p['name']: p['previous_sha256'] for p in PARTS}:
            raise RuntimeError('deployment source identity changed: HOLD')
        require_frontend()
        if action == 'rollback':
            rollback_barrier()
        if action == 'deploy':
            health(False)
        quiet_tasks()
        quiet_launchers()
        value['phase'] = 'ACTIVATING' if action == 'deploy' else 'ROLLING_BACK'
        save(value)
        try:
            stop_broker()
            replace_components(data, action == 'deploy')
            start_dependents()
            wait_healthy(lambda: health(action == 'deploy'))
            value['phase'] = 'VERIFIED' if action == 'deploy' else 'ROLLED_BACK'
            save(value)
        except Exception:
            try:
                rollback_barrier()
                stop_broker()
                replace_components(data, False)
                start_dependents()
                wait_healthy(lambda: health(False))
                value['phase'] = 'ROLLED_BACK'
                save(value)
            except Exception:
                value['phase'] = 'ROLLBACK_FAILED_HOLD'
                save(value)
                raise RuntimeError('rollback unverified: HOLD; retain root snapshots') from None
            raise RuntimeError('core transition failed; previous components restored and verified') from None
    return status()


def verify():
    value = record()
    if value['phase'] not in ('VERIFIED', 'ROLLED_BACK'):
        raise RuntimeError('transition is not terminal: HOLD')
    candidate = value['phase'] == 'VERIFIED'
    field = 'candidate_sha256' if candidate else 'previous_sha256'
    if installed() != {p['name']: p[field] for p in PARTS}:
        raise RuntimeError('terminal components changed: HOLD')
    health(candidate)
    return status()


def main():
    if os.geteuid() != 0 or Path(__file__).absolute() != SELF:
        raise RuntimeError('independent operator must use reviewed root-owned fixed helper')
    read_fixed(SELF, limit=65536)
    private_directory(EXECUTOR)
    args = sys.argv[1:]
    if args == ['prepare']:
        return prepare()
    if len(args) == 2 and args[0] == 'approve':
        return approve(args[1])
    if args == ['status']:
        return status()
    if args == ['verify']:
        return verify()
    if args in (['deploy'], ['rollback']):
        return launch(args[0])
    if len(args) == 2 and args[0] == 'recover-rollback' and re.fullmatch('[1-9][0-9]{0,15}', args[1]):
        return launch('rollback', recover_sequence=int(args[1]))
    if len(args) == 3 and args[0] == 'worker' and args[1] in ('deploy', 'rollback') and re.fullmatch('[1-9][0-9]{0,15}', args[2]):
        return worker(args[1], int(args[2]))
    raise RuntimeError('expected prepare/approve/status/deploy/verify/rollback/recover-rollback; no caller paths')


if __name__ == '__main__':
    try:
        print(json.dumps(main(), sort_keys=True))
    except Exception as error:
        print(json.dumps(dict(state='HOLD', error=str(error))), file=sys.stderr)
        sys.exit(1)
