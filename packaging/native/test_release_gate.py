import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('release_gate', Path(__file__).with_name('release-gate.py'))
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)


class ReleaseGateTests(unittest.TestCase):
    def plan(self):
        return dict(schema='mcpshka.release-plan/v1', version='0.1.110',
                    candidate_sha256='a' * 64, current_sha256='b' * 64,
                    current_version='0.1.109', source_tree='c' * 40,
                    source_digest='d' * 64, ci_run=38743038805,
                    ci_receipt_sha256='e' * 64, helper_sha256='f' * 64)

    def test_plan_strict_identity(self):
        p = self.plan()
        gate.validate_plan(p)
        for field, value in [('candidate_sha256', 'A' * 64), ('ci_run', True),
                             ('version', '../evil'), ('schema', 'other'),
                             ('current_version', p['version']), ('source_tree', 'a' * 39)]:
            with self.subTest(field=field), self.assertRaises(ValueError):
                gate.validate_plan(dict(p, **{field: value}))
        with self.assertRaises(ValueError):
            gate.validate_plan(dict(p, command='/bin/sh'))

    def test_regular_file_rejects_alias_permissions_and_budget(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / 'image'
            p.write_bytes(b'candidate')
            p.chmod(0o600)
            self.assertEqual(gate.read_regular(p, 100), b'candidate')
            with self.assertRaises(ValueError):
                gate.read_regular(p, 2)
            p.chmod(0o666)
            with self.assertRaises(ValueError):
                gate.read_regular(p, 100)
            p.chmod(0o600)
            alias = Path(tmp) / 'alias'
            alias.symlink_to(p)
            with self.assertRaises(OSError):
                gate.read_regular(alias, 100)
            alias.unlink()
            os.link(p, alias)
            with self.assertRaises(ValueError):
                gate.read_regular(p, 100)

    def test_signature_rejects_changed_plan_signature_and_key(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            key, public = root / 'key', root / 'public'
            subprocess.run(['/usr/bin/openssl', 'genpkey', '-algorithm', 'ED25519',
                            '-out', str(key)], check=True, capture_output=True)
            subprocess.run(['/usr/bin/openssl', 'pkey', '-in', str(key), '-pubout',
                            '-out', str(public)], check=True, capture_output=True)
            payload = root / 'plan'
            payload.write_bytes(gate.canonical(self.plan()))
            sig = root / 'sig'
            subprocess.run(['/usr/bin/openssl', 'pkeyutl', '-sign', '-rawin',
                            '-inkey', str(key), '-in', str(payload), '-out', str(sig)],
                           check=True, capture_output=True)
            gate.verify_signature(public, payload, sig)
            payload.write_bytes(gate.canonical(dict(self.plan(), ci_run=123)))
            with self.assertRaises(ValueError):
                gate.verify_signature(public, payload, sig)
            payload.write_bytes(gate.canonical(self.plan()))
            sig.write_bytes(b'bad')
            with self.assertRaises(ValueError):
                gate.verify_signature(public, payload, sig)

    def test_approval_is_expiring_one_time_and_plan_bound(self):
        p = self.plan()
        record = dict(plan=p, plan_sha256=gate.sha(gate.canonical(p)), approved_at=100,
                      expires_at=700, schema='mcpshka.release-approval/v1')
        gate.validate_approval(record, now=101, consumed=False)
        for modified, now, consumed in [
                (record, 700, False), (record, 99, False), (record, 101, True),
                (dict(record, plan_sha256='0' * 64), 101, False),
                (dict(record, expires_at=10000), 101, False)]:
            with self.subTest(now=now, consumed=consumed), self.assertRaises(ValueError):
                gate.validate_approval(modified, now=now, consumed=consumed)

    def test_non_root_cannot_authorize_or_launch(self):
        from unittest.mock import patch
        with patch.object(gate.os, 'geteuid', return_value=994):
            with self.assertRaisesRegex(ValueError, 'authorized root'):
                gate.require_operator()

    def test_duplicate_json_is_rejected(self):
        with self.assertRaises(ValueError):
            gate.strict_json(b'{"version":"0.1.110","version":"0.1.999"}')

    def test_launch_is_once_even_after_unknown_result(self):
        from unittest.mock import patch
        for lost in (False, True):
            with self.subTest(lost=lost), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                (root / 'bin').mkdir()
                (root / 'packaging/native').mkdir(parents=True)
                helper = root / 'packaging/native/self-deploy.sh'
                helper.write_bytes(b'fixture-helper')
                helper.chmod(0o600)
                p = self.plan()
                p['candidate_sha256'] = gate.sha(b'fixture-candidate')
                p['current_sha256'] = gate.sha(b'fixture-installed')
                p['helper_sha256'] = gate.sha(helper.read_bytes())
                receipt = root / 'receipt'
                receipt.write_bytes(b'fixture-receipt')
                receipt.chmod(0o600)
                p['ci_receipt_sha256'] = gate.sha(receipt.read_bytes())
                planfile = root / 'plan'
                planfile.write_bytes(gate.canonical(p))
                planfile.chmod(0o600)
                real_read, real_run, uid = gate.read_regular, gate.run, os.geteuid()
                calls = []
                real_fstat = os.fstat
                def fstat(fd):
                    info = real_fstat(fd)
                    if os.readlink('/proc/self/fd/' + str(fd)) == str(root / 'authority/.lock'):
                        from types import SimpleNamespace
                        fields = {name: getattr(info, name) for name in dir(info) if name.startswith('st_')}
                        fields['st_uid'] = 0
                        return SimpleNamespace(**fields)
                    return info
                def read(path, limit, owner=None):
                    if str(path) == '/usr/local/bin/mcpshka':
                        return b'fixture-installed'
                    return real_read(path, limit, owner=uid if owner == 0 else owner)
                def run(*args):
                    if args[0] == '/usr/bin/systemd-run':
                        calls.append(args)
                        if lost:
                            raise subprocess.TimeoutExpired(args, 30)
                        return b''
                    return real_run(*args)
                def directory(path):
                    path.mkdir(mode=0o700, exist_ok=True)
                previous_umask = os.umask(0o077)
                try:
                    with patch.object(gate, 'REPO', root), patch.object(gate, 'AUTHORITY', root / 'authority'), \
                            patch.object(gate, 'require_operator'), patch.object(gate, 'private_directory', side_effect=directory), \
                            patch.object(gate, 'read_regular', side_effect=read), patch.object(gate, 'run', side_effect=run), \
                            patch.object(gate.os, 'fstat', side_effect=fstat):
                        image = gate.candidate_path(p)
                        image.write_bytes(b'fixture-candidate')
                        image.chmod(0o600)
                        pin = gate.sha(gate.canonical(p))
                        with self.assertRaisesRegex(ValueError, 'approved plan'):
                            gate.approve_and_deploy(planfile, receipt, '0' * 64)
                        self.assertFalse(calls)
                        if lost:
                            with self.assertRaisesRegex(ValueError, 'UNKNOWN'):
                                gate.approve_and_deploy(planfile, receipt, pin)
                        else:
                            self.assertEqual(gate.approve_and_deploy(planfile, receipt, pin)['state'], 'accepted')
                        self.assertEqual(len(calls), 1)
                        self.assertEqual(calls[0][-2:], (p['candidate_sha256'], p['current_sha256']))
                        with self.assertRaises(FileExistsError):
                            gate.approve_and_deploy(planfile, receipt, pin)
                        self.assertEqual(len(calls), 1)
                        self.assertTrue((root / 'authority' / pin / 'consumed.json').is_file())
                        self.assertFalse((root / 'authority' / pin / 'signing-key.pem').exists())
                finally:
                    os.umask(previous_umask)

