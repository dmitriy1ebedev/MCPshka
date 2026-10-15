#!/usr/bin/python3 -I
"""Root-only, one-use signed release approval; no daemon grant endpoint."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import resource
import secrets
import stat
import subprocess
import sys
import time

REPO = Path('/root/repos/mcpshka')
AUTHORITY = Path('/var/lib/mcpshka-release-gates')
HELPER = Path('/usr/local/libexec/mcpshka-self-deploy-guarded')
ENV = {'PATH': '/usr/bin:/bin', 'LANG': 'C', 'LC_ALL': 'C', 'OPENSSL_CONF': '/dev/null'}
FIELDS = {'schema', 'version', 'current_version', 'candidate_sha256', 'current_sha256',
          'source_tree', 'source_digest', 'ci_run', 'ci_receipt_sha256', 'helper_sha256'}
LIMIT = 128 << 20


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False).encode()


def strict_json(raw):
    def unique(pairs):
        result = {}
        for key, value in pairs:
            if key in result:
                raise ValueError('duplicate JSON field: HOLD')
            result[key] = value
        return result
    return json.loads(raw, object_pairs_hook=unique)


def validate_plan(plan):
    if not isinstance(plan, dict) or set(plan) != FIELDS or plan['schema'] != 'mcpshka.release-plan/v1':
        raise ValueError('invalid release plan: HOLD')
    for field in FIELDS - {'schema', 'ci_run', 'version', 'current_version'}:
        width = 40 if field == 'source_tree' else 64
        if not isinstance(plan[field], str) or not re.fullmatch('[a-f0-9]{' + str(width) + '}', plan[field]):
            raise ValueError('invalid release digest: HOLD')
    for field in ('version', 'current_version'):
        if not isinstance(plan[field], str) or not re.fullmatch(r'0\.1\.[0-9]{1,6}', plan[field]):
            raise ValueError('invalid release version: HOLD')
    if plan['version'] == plan['current_version'] or type(plan['ci_run']) is not int or plan['ci_run'] <= 0:
        raise ValueError('invalid release transition: HOLD')


def read_regular(path, limit, owner=None):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        before = os.fstat(fd)
        if (not stat.S_ISREG(before.st_mode) or before.st_nlink != 1 or
                not 0 < before.st_size <= limit or before.st_mode & 0o002 or
                (owner is not None and (before.st_uid != owner or before.st_mode & 0o022))):
            raise ValueError('unsafe release file: HOLD')
        chunks, count = [], 0
        while count <= limit:
            chunk = os.read(fd, min(65536, limit + 1 - count))
            if not chunk:
                break
            chunks.append(chunk)
            count += len(chunk)
        pin = lambda s: (s.st_dev, s.st_ino, s.st_nlink, s.st_mode, s.st_uid,
                         s.st_size, s.st_mtime_ns, s.st_ctime_ns)
        if count != before.st_size or pin(before) != pin(os.fstat(fd)) or pin(before) != pin(os.lstat(path)):
            raise ValueError('release file changed: HOLD')
        return b''.join(chunks)
    finally:
        os.close(fd)


def run(*args):
    return subprocess.run(args, check=True, timeout=30, env=ENV, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout


def verify_signature(public, payload, signature):
    try:
        run('/usr/bin/openssl', 'pkeyutl', '-verify', '-pubin', '-rawin',
            '-inkey', str(public), '-in', str(payload), '-sigfile', str(signature))
    except subprocess.CalledProcessError as error:
        raise ValueError('release signature invalid: HOLD') from error


def validate_approval(record, *, now, consumed):
    if not isinstance(record, dict) or set(record) != {'schema', 'plan', 'plan_sha256', 'approved_at', 'expires_at'}:
        raise ValueError('invalid approval: HOLD')
    validate_plan(record['plan'])
    if (record['schema'] != 'mcpshka.release-approval/v1' or consumed or
            record['plan_sha256'] != sha(canonical(record['plan'])) or
            type(record['approved_at']) is not int or type(record['expires_at']) is not int or
            not record['approved_at'] <= now < record['expires_at'] <= record['approved_at'] + 600):
        raise ValueError('approval expired, consumed or mismatched: HOLD')


def require_operator():
    if os.geteuid() != 0:
        raise ValueError('authorized root launcher required')


def private_directory(path):
    if os.path.realpath(path) != str(path):
        raise ValueError('aliased authority: HOLD')
    path.mkdir(mode=0o700, exist_ok=True)
    info = path.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != 0 or stat.S_IMODE(info.st_mode) != 0o700:
        raise ValueError('unsafe authority directory: HOLD')


def sync_directory(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def write_new(path, raw, mode=0o600):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, mode)
    with os.fdopen(fd, 'wb') as stream:
        stream.write(raw)
        stream.flush()
        os.fsync(stream.fileno())
    sync_directory(path.parent)


def candidate_path(plan):
    return REPO / 'bin' / ('mcpshka-' + plan['version'] + '.' + plan['candidate_sha256'][:12] + '.candidate')


def approve_and_deploy(plan_file, receipt_file, approved_plan_sha256, broker_args=None):
    require_operator()
    os.umask(0o077)
    plan = strict_json(read_regular(plan_file, 16384))
    validate_plan(plan)
    if broker_args is not None:
        validate_broker_request(broker_args, plan)
    receipt = read_regular(receipt_file, 131072)
    validate_receipt(strict_json(receipt), plan)
    candidate = read_regular(candidate_path(plan), LIMIT)
    helper = read_regular(HELPER, 131072, owner=0)
    if (sha(receipt) != plan['ci_receipt_sha256'] or sha(candidate) != plan['candidate_sha256'] or
            sha(helper) != plan['helper_sha256'] or
            sha(read_regular('/usr/local/bin/mcpshka', LIMIT, owner=0)) != plan['current_sha256']):
        raise ValueError('release inputs differ from plan: HOLD')
    space = os.statvfs('/var/lib')
    if space.f_bavail * space.f_frsize - len(candidate) < max(3 << 30, space.f_blocks * space.f_frsize // 10):
        raise ValueError('release disk reserve insufficient: HOLD')
    # The root launcher supplies this pin only after explicit human authorization.
    # A CI receipt or chat log cannot itself provide launch authority.
    plan_hash = sha(canonical(plan))
    if approved_plan_sha256 != plan_hash:
        raise ValueError('explicit approved plan SHA256 required: HOLD')
    private_directory(AUTHORITY)
    lock = os.open(AUTHORITY / '.lock', os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
    try:
        info = os.fstat(lock)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o600:
            raise ValueError('unsafe approval lock: HOLD')
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        directory = AUTHORITY / plan_hash
        directory.mkdir(mode=0o700)
        sync_directory(AUTHORITY)
        private_directory(directory)
        now = int(time.time())
        record = dict(schema='mcpshka.release-approval/v1', plan=plan, plan_sha256=plan_hash,
                      approved_at=now, expires_at=now + 600)
        write_new(directory / 'approval.json', canonical(record))
        write_new(directory / 'ci-receipt.json', receipt)
        write_new(directory / 'candidate', candidate)
        write_new(directory / 'helper.sh', helper, 0o700)
        key = directory / 'signing-key.pem'
        try:
            run('/usr/bin/openssl', 'genpkey', '-algorithm', 'ED25519', '-out', str(key))
            run('/usr/bin/openssl', 'pkey', '-in', str(key), '-pubout', '-out', str(directory / 'public.pem'))
            run('/usr/bin/openssl', 'pkeyutl', '-sign', '-rawin', '-inkey', str(key),
                '-in', str(directory / 'approval.json'), '-out', str(directory / 'approval.sig'))
        finally:
            key.unlink(missing_ok=True)
        for name in ('approval.json', 'ci-receipt.json', 'candidate', 'helper.sh', 'public.pem', 'approval.sig'):
            read_regular(directory / name, LIMIT, owner=0)
        verify_signature(directory / 'public.pem', directory / 'approval.json', directory / 'approval.sig')
        saved = strict_json(read_regular(directory / 'approval.json', 16384, owner=0))
        validate_approval(saved, now=int(time.time()), consumed=(directory / 'consumed.json').exists())
        if (saved != record or sha(read_regular(directory / 'candidate', LIMIT, owner=0)) != plan['candidate_sha256'] or
                sha(read_regular(directory / 'helper.sh', 131072, owner=0)) != plan['helper_sha256']):
            raise ValueError('sealed release changed: HOLD')
        deployment = broker_args[1] if broker_args is not None else str(int(time.time() * 1000)) + '-' + secrets.token_hex(6)
        status = '/var/lib/mcpshka/deploys/' + deployment + '.json'
        # Consume before launch. Lost replies remain UNKNOWN; never authorize a retry.
        write_new(directory / 'consumed.json', canonical(dict(deployment_id=deployment, consumed_at=int(time.time()))))
        if broker_args is not None:
            os.execve(str(directory / 'helper.sh'),
                      [str(directory / 'helper.sh'), 'deploy', deployment, str(candidate_path(plan)),
                       plan['version'], plan['current_version'], status,
                       plan['candidate_sha256'], plan['current_sha256']], ENV)
            raise RuntimeError('exec unexpectedly returned')
        command = ['/usr/bin/systemd-run', '--unit=mcpshka-deploy-' + deployment, '--collect', '--no-block',
                   '--property=Type=oneshot', '--property=TimeoutStartSec=300s', '--property=UMask=0077',
                   '--property=MemoryMax=256M', '--property=CPUQuota=100%', '--property=TasksMax=64',
                   str(directory / 'helper.sh'), 'deploy', deployment, str(candidate_path(plan)),
                   plan['version'], plan['current_version'], status, plan['candidate_sha256'], plan['current_sha256']]
        try:
            run(*command)
        except (subprocess.SubprocessError, OSError) as error:
            raise ValueError('launch UNKNOWN; reconcile deployment ' + deployment + '; do not replay') from error
        return dict(state='accepted', deployment_id=deployment, approval=str(directory),
                    candidate_sha256=plan['candidate_sha256'], status_path=status)
    finally:
        os.close(lock)


def validate_receipt(receipt, plan):
    fields = {'schema', 'provider', 'repository', 'run_id', 'source_sha', 'head_sha', 'tree',
              'source_digest', 'conclusion', 'suites', 'artifact_id', 'artifact_archive_sha256', 'binary_sha256'}
    suites = {'release', 'race', 'fuzz', 'build', 'release-arm64'}
    if (not isinstance(receipt, dict) or set(receipt) != fields or
            receipt['schema'] != 'mcpshka.operator-verified-ci/v1' or
            receipt['provider'] != 'github' or receipt['repository'] != 'dmitriy1ebedev/mcpshka' or
            type(receipt['run_id']) is not int or receipt['run_id'] != plan['ci_run'] or
            receipt['tree'] != plan['source_tree'] or receipt['source_digest'] != plan['source_digest'] or
            receipt['binary_sha256'] != plan['candidate_sha256'] or receipt['conclusion'] != 'success' or
            receipt['suites'] != {name: 'success' for name in suites} or
            type(receipt['artifact_id']) is not int or receipt['artifact_id'] <= 0):
        raise ValueError('CI gates, source or artifact mismatch: HOLD')
    for field, size in [('source_sha', 40), ('head_sha', 40), ('artifact_archive_sha256', 64)]:
        if not isinstance(receipt[field], str) or not re.fullmatch('[a-f0-9]{' + str(size) + '}', receipt[field]):
            raise ValueError('invalid CI identity: HOLD')


def validate_broker_shape(args):
    if (len(args) != 6 or args[0] != 'deploy' or
            not re.fullmatch('[0-9]{13}-[a-f0-9]{12}', args[1]) or
            Path(args[2]).parent != REPO / 'bin' or
            not re.fullmatch(r'mcpshka-0\.1\.[0-9]{1,6}\.[a-f0-9]{12}\.candidate', Path(args[2]).name) or
            args[5] != '/var/lib/mcpshka/deploys/' + args[1] + '.json'):
        raise ValueError('invalid fixed native deploy request: HOLD')


def validate_broker_request(args, plan):
    validate_broker_shape(args)
    validate_plan(plan)
    if (args[2] != str(candidate_path(plan)) or args[3] != plan['version'] or
            args[4] != plan['current_version']):
        raise ValueError('native deploy differs from approved plan: HOLD')
    return args[1]


def broker_deploy(args):
    require_operator()
    validate_broker_shape(args)
    resource.setrlimit(resource.RLIMIT_AS, (384 << 20, 384 << 20))
    resource.setrlimit(resource.RLIMIT_CPU, (120, 120))
    plan_file = Path(args[2] + '.release-plan.json')
    plan = strict_json(read_regular(plan_file, 16384))
    validate_broker_request(args, plan)
    # This fixed broker request carries delegated operator authority. Companion
    # evidence alone cannot trigger a grant or choose privileged executable code.
    return approve_and_deploy(plan_file, Path(args[2] + '.ci-receipt.json'),
                              sha(canonical(plan)), broker_args=args)


def write_broker_failure(args):
    validate_broker_shape(args)
    helper = Path('/usr/local/libexec/mcpshka-state-store.py')
    read_regular(helper, 131072, owner=0)
    record = dict(deployment_id=args[1], state='failed', target_version=args[3],
                  current_version=args[4], finished_at=time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()))
    subprocess.run(['/usr/bin/python3', '-I', '-S', str(helper), 'write', '/var/lib/mcpshka',
                    'deploys/' + args[1] + '.json'], input=canonical(record), check=True, timeout=10,
                   env=ENV, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def main():
    if len(sys.argv) > 1 and sys.argv[1] == 'deploy':
        try:
            broker_deploy(sys.argv[1:])
        except (OSError, ValueError, subprocess.SubprocessError):
            try:
                write_broker_failure(sys.argv[1:])
            except (OSError, ValueError, subprocess.SubprocessError):
                pass  # The original accepted status remains UNKNOWN; inspect its unit.
            raise
        return
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['check-plan', 'approve-deploy'])
    parser.add_argument('--plan', required=True, type=Path)
    parser.add_argument('--ci-receipt', type=Path)
    parser.add_argument('--approved-plan-sha256')
    args = parser.parse_args()
    if args.action == 'check-plan':
        plan = strict_json(read_regular(args.plan, 16384))
        validate_plan(plan)
        print(json.dumps(dict(state='UNTRUSTED_PLAN', plan_sha256=sha(canonical(plan)), deploy_authorized=False)))
    else:
        if args.ci_receipt is None:
            parser.error('--ci-receipt is required')
        print(json.dumps(approve_and_deploy(args.plan, args.ci_receipt, args.approved_plan_sha256)))


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
