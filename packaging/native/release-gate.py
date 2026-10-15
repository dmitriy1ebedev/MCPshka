#!/usr/bin/python3
"""Root-only, one-use signed release approval; no daemon grant endpoint."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import sys
import time

REPO = Path('/root/repos/mcpshka')
AUTHORITY = Path('/var/lib/mcpshka-release-gates')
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


def approve_and_deploy(plan_file, receipt_file, approved_plan_sha256):
    require_operator()
    os.umask(0o077)
    plan = strict_json(read_regular(plan_file, 16384))
    validate_plan(plan)
    receipt = read_regular(receipt_file, 131072)
    candidate = read_regular(candidate_path(plan), LIMIT)
    helper = read_regular(REPO / 'packaging/native/self-deploy.sh', 131072)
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
        deployment = str(int(time.time() * 1000)) + '-' + secrets.token_hex(6)
        status = '/var/lib/mcpshka/deploys/' + deployment + '.json'
        # Consume before launch. Lost replies remain UNKNOWN; never authorize a retry.
        write_new(directory / 'consumed.json', canonical(dict(deployment_id=deployment, consumed_at=int(time.time()))))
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


def main():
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
