import contextlib
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

SOURCE = Path(__file__).with_name('core129-upgrade.py')


class CoreUpgrade(unittest.TestCase):
    def setUp(self):
        spec = importlib.util.spec_from_file_location('core129', SOURCE)
        self.g = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.g)
        self.stack = contextlib.ExitStack()
        self.addCleanup(self.stack.close)
        root = Path(self.stack.enter_context(tempfile.TemporaryDirectory()))
        root.chmod(0o700)
        executor, bundle = root / 'executor', root / 'bundle'
        executor.mkdir(mode=0o700)
        bundle.mkdir(mode=0o700)
        self.parts = []
        for i, name in enumerate(('mcpshka-broker', 'release-gate.py', 'self-deploy.sh')):
            old, new = ('old-' + str(i)).encode(), ('new-' + str(i)).encode()
            target = root / ('installed-' + str(i))
            target.write_bytes(old)
            target.chmod(0o755)
            (bundle / name).write_bytes(new)
            (bundle / name).chmod(0o600)
            self.parts.append(dict(name=name, target=str(target), previous_sha256=hashlib.sha256(old).hexdigest(), candidate_sha256=hashlib.sha256(new).hexdigest(), size=len(new)))
        manifest = dict(components=self.parts)
        blob = json.dumps(manifest).encode()
        (bundle / 'manifest.json').write_bytes(blob)
        (bundle / 'manifest.json').chmod(0o600)
        operator = root / 'operator.py'
        operator.write_bytes(b'# reviewed fixed operator\n')
        operator.chmod(0o600)
        self.manifest_sha = hashlib.sha256(blob).hexdigest()
        patches = dict(BUNDLE=bundle, STATE=executor / 'core129', EXECUTOR=executor,
                       MANIFEST_SHA=self.manifest_sha, PARTS=self.parts, SELF=operator,
                       SOURCE_OWNER=os.geteuid(), CONTROL_LOCK=root / 'control.lock',
                       FENCES=root / 'fences',
                       RESOURCE_LOCKS=tuple(root / (str(i) + '.lock') for i in range(4)))
        for k, v in patches.items():
            self.stack.enter_context(patch.object(self.g, k, v))
        self.calls = []
        self.stack.enter_context(patch.object(self.g, 'call', side_effect=lambda *a, **kw: self.calls.append(a) or b'0\n'))
        self.stack.enter_context(patch.object(self.g, 'unit_active', return_value=False))
        self.stack.enter_context(patch.object(self.g, 'health'))
        self.stack.enter_context(patch.object(self.g, 'require_frontend', create=True))
        self.stack.enter_context(patch.object(self.g, 'frontend_health', create=True))
        self.stack.enter_context(patch.object(self.g, 'quiet_tasks'))
        self.stack.enter_context(patch.object(self.g, 'quiet_launchers'))
        # The fixture lives on the host temp dir (a 1.9 GiB tmpfs on H96), so
        # the real reserve check (max(3 GiB, 10 %)) failed every case there
        # while CI passed (BUG-20261103-8). Disk headroom is a fixed fake; the
        # reserve itself is tested in test_prepare_refuses_low_disk_reserve.
        self.disk = os.statvfs_result((4096, 4096, 1 << 22, 1 << 21, 1 << 21, 0, 0, 0, 0, 255))
        self.stack.enter_context(patch.object(self.g.os, 'statvfs', side_effect=lambda _p: self.disk))

    def test_prepare_refuses_low_disk_reserve(self):
        # 16 GiB volume with 1 GiB free: below max(3 GiB, 10 %).
        self.disk = os.statvfs_result((4096, 4096, 1 << 22, 1 << 18, 1 << 18, 0, 0, 0, 0, 255))
        with self.assertRaisesRegex(RuntimeError, 'disk reserve insufficient'):
            self.g.prepare()

    def prepared(self):
        self.g.prepare()
        self.g.approve(self.manifest_sha)

    def launch(self, action='deploy'):
        self.g.launch(action)
        return self.g.record()['sequence']

    def test_prepare_approval_and_sealed_inputs(self):
        self.g.prepare()
        self.assertEqual(self.g.record()['phase'], 'PREPARED')
        with self.assertRaises(RuntimeError):
            self.g.approve('0' * 64)
        self.g.approve(self.manifest_sha)
        # Changing the unprivileged source after sealing cannot alter root execution.
        for p in self.parts:
            (self.g.BUNDLE / p['name']).write_bytes(b'untrusted replacement')
        sequence = self.launch()
        self.g.worker('deploy', sequence)
        self.assertEqual(self.g.record()['phase'], 'VERIFIED')
        for i, p in enumerate(self.parts):
            self.assertEqual(Path(p['target']).read_bytes(), ('new-' + str(i)).encode())
        for unit in ('mcpshka-broker.service', 'mcpshka.service', 'mcpshka-tunnel.service'):
            self.assertIn(('/usr/bin/systemctl', 'start', unit), self.calls)

    def test_status_before_prepare_has_no_authority(self):
        value = self.g.status()
        self.assertEqual(value['state'], 'NOT_PREPARED')
        self.assertFalse(value['retry_allowed'])
        self.assertFalse(self.g.STATE.exists())

    def test_interrupted_prepare_is_diagnosed_without_overwriting_snapshots(self):
        with patch.object(self.g, 'save', side_effect=KeyboardInterrupt('prepare crash')), self.assertRaises(KeyboardInterrupt):
            self.g.prepare()
        before = {p.name: p.read_bytes() for p in self.g.STATE.iterdir()}
        value = self.g.status()
        self.assertEqual(value['state'], 'PREPARATION_INCOMPLETE_HOLD')
        self.assertFalse(value['retry_allowed'])
        with self.assertRaises((RuntimeError, OSError)):
            self.g.prepare()
        self.assertEqual(before, {p.name: p.read_bytes() for p in self.g.STATE.iterdir()})
        for i, part in enumerate(self.parts):
            self.assertEqual(Path(part['target']).read_bytes(), ('old-' + str(i)).encode())

    def test_repeat_command_and_lost_launch_reply_do_not_dispatch_twice(self):
        self.prepared()
        with patch.object(self.g, 'call', side_effect=subprocess.TimeoutExpired('systemd-run', 5)):
            with self.assertRaises(RuntimeError):
                self.g.launch('deploy')
        self.assertEqual(self.g.status()['state'], 'UNKNOWN')
        before = len(self.calls)
        self.g.launch('deploy')
        self.assertEqual(len(self.calls), before)

    def test_partial_swap_failure_restores_all_three_components(self):
        self.prepared()
        sequence = self.launch()
        write = self.g.atomic_write
        def fail(path, data, mode):
            if str(path) == self.parts[1]['target'] and data == b'new-1':
                raise OSError('injected swap failure')
            return write(path, data, mode)
        with patch.object(self.g, 'atomic_write', side_effect=fail), self.assertRaises(RuntimeError):
            self.g.worker('deploy', sequence)
        self.assertEqual(self.g.record()['phase'], 'ROLLED_BACK')
        for i, p in enumerate(self.parts):
            self.assertEqual(Path(p['target']).read_bytes(), ('old-' + str(i)).encode())

    def test_restart_after_partial_swap_requires_explicit_rollback(self):
        self.prepared()
        sequence = self.launch()
        write = self.g.atomic_write
        def crash(path, data, mode):
            if str(path) == self.parts[1]['target'] and data == b'new-1':
                raise KeyboardInterrupt('simulated hard crash')
            return write(path, data, mode)
        with patch.object(self.g, 'atomic_write', side_effect=crash), self.assertRaises(KeyboardInterrupt):
            self.g.worker('deploy', sequence)
        self.assertEqual(self.g.status()['state'], 'UNKNOWN')
        before = len(self.calls)
        self.g.launch('deploy')
        self.assertEqual(len(self.calls), before)
        rollback = self.launch('rollback')
        self.g.worker('rollback', rollback)
        self.assertEqual(self.g.record()['phase'], 'ROLLED_BACK')
        with self.assertRaises(RuntimeError):
            self.g.worker('deploy', sequence)

    def test_incomplete_installation_or_changed_candidate_keeps_hold(self):
        for path in (Path(self.parts[0]['target']), self.g.BUNDLE / self.parts[1]['name']):
            with self.subTest(path=path):
                saved = path.read_bytes()
                path.unlink()
                with self.assertRaises((RuntimeError, OSError)):
                    self.g.prepare()
                self.assertFalse(self.g.STATE.exists())
                path.write_bytes(saved)
                path.chmod(0o600)

    def test_foreign_content_is_not_overwritten_by_rollback(self):
        self.prepared()
        sequence = self.launch()
        self.g.worker('deploy', sequence)
        Path(self.parts[0]['target']).write_bytes(b'foreign live version')
        before = len(self.calls)
        with self.assertRaises(RuntimeError):
            self.g.launch('rollback')
        self.assertEqual(Path(self.parts[0]['target']).read_bytes(), b'foreign live version')
        self.assertEqual(len(self.calls), before)

    def test_conflicting_lock_prevents_mutation(self):
        self.prepared()
        with self.g.lock(self.g.CONTROL_LOCK), self.assertRaises((RuntimeError, OSError)):
            self.g.launch('deploy')
        self.assertEqual(self.g.record()['phase'], 'APPROVED')

    def test_corrupt_receipt_or_backup_is_not_authority(self):
        self.prepared()
        backup = self.g.STATE / 'previous-mcpshka-broker'
        backup.write_bytes(b'corrupt')
        with self.assertRaises(RuntimeError):
            self.g.launch('deploy')
        self.assertEqual(self.g.record()['phase'], 'APPROVED')

    def test_active_worker_blocks_second_dispatch(self):
        self.prepared()
        with patch.object(self.g, 'unit_active', return_value=True), self.assertRaises(RuntimeError):
            self.g.launch('deploy')
        self.assertEqual(self.g.record()['phase'], 'APPROVED')

    def test_access_time_change_is_not_a_content_mutation(self):
        actual = os.fstat
        count = 0
        def fstat(fd):
            nonlocal count
            info = actual(fd)
            fields = {name: getattr(info, name) for name in dir(info) if name.startswith('st_')}
            fields['st_atime'] = count
            count += 1
            return SimpleNamespace(**fields)
        with patch.object(self.g.os, 'fstat', side_effect=fstat):
            self.assertEqual(self.g.read_fixed(Path(self.parts[0]['target'])), b'old-0')

    def test_frontend_drift_holds_before_stopping_or_replacing_anything(self):
        self.prepared()
        sequence = self.launch()
        before = len(self.calls)
        with patch.object(self.g, 'require_frontend', side_effect=RuntimeError('frontend drift')):
            with self.assertRaises(RuntimeError):
                self.g.worker('deploy', sequence)
        self.assertEqual(len(self.calls), before)
        for i, p in enumerate(self.parts):
            self.assertEqual(Path(p['target']).read_bytes(), ('old-' + str(i)).encode())

    def test_writable_component_parent_is_not_trusted(self):
        target = Path(self.parts[0]['target'])
        target.parent.chmod(0o777)
        try:
            with self.assertRaises(RuntimeError):
                self.g.read_fixed(target)
        finally:
            target.parent.chmod(0o700)

    def test_unstopped_broker_prevents_even_automatic_rollback_writes(self):
        self.prepared()
        sequence = self.launch()
        write = self.g.atomic_write
        touched = []
        def observe(path, data, mode):
            if str(path) in {p['target'] for p in self.parts}:
                touched.append(str(path))
            return write(path, data, mode)
        with patch.object(self.g, 'call', return_value=b'42\n'), \
                patch.object(self.g, 'atomic_write', side_effect=observe), self.assertRaises(RuntimeError):
            self.g.worker('deploy', sequence)
        self.assertEqual(touched, [])
        self.assertEqual(self.g.record()['phase'], 'ROLLBACK_FAILED_HOLD')

    def test_health_wait_has_a_deadline(self):
        with patch.object(self.g.time, 'monotonic', side_effect=[0, 36]), \
                patch.object(self.g.time, 'sleep') as sleep:
            with self.assertRaisesRegex(RuntimeError, 'deadline'):
                self.g.wait_healthy(lambda: (_ for _ in ()).throw(RuntimeError('not ready')))
            sleep.assert_not_called()

    def test_new_deployment_fence_prevents_downgrade_to_unaware_helpers(self):
        self.prepared()
        self.g.worker('deploy', self.launch())
        self.g.FENCES.mkdir(mode=0o755)
        (self.g.FENCES / 'permanent.json').write_bytes(b'preserve permanent exclusion')
        before = len(self.calls)
        with self.assertRaises(RuntimeError):
            self.g.launch('rollback')
        self.assertEqual(len(self.calls), before)
        self.assertEqual(self.g.record()['phase'], 'VERIFIED')

    def test_interrupted_rollback_can_be_explicitly_recovered_with_a_new_sequence(self):
        self.prepared()
        self.g.worker('deploy', self.launch())
        sequence = self.launch('rollback')
        write = self.g.atomic_write
        def crash(path, data, mode):
            if str(path) == self.parts[1]['target'] and data == b'old-1':
                raise KeyboardInterrupt('rollback hard crash')
            return write(path, data, mode)
        with patch.object(self.g, 'atomic_write', side_effect=crash), self.assertRaises(KeyboardInterrupt):
            self.g.worker('rollback', sequence)
        self.assertEqual(self.g.status()['state'], 'UNKNOWN')
        self.assertEqual(self.g.status()['next_action'], 'inspect_then_recover_rollback')
        self.g.launch('rollback', recover_sequence=sequence)
        fresh = self.g.record()['sequence']
        self.assertGreater(fresh, sequence)
        with self.assertRaises(RuntimeError):
            self.g.worker('rollback', sequence)
        self.g.worker('rollback', fresh)
        self.assertEqual(self.g.record()['phase'], 'ROLLED_BACK')

    def test_recovery_rejects_live_worker_and_wrong_sequence(self):
        self.prepared()
        self.g.worker('deploy', self.launch())
        sequence = self.launch('rollback')
        for live, expected in ((True, sequence), (False, sequence + 1)):
            with patch.object(self.g, 'unit_active', return_value=live), self.assertRaises(RuntimeError):
                self.g.launch('rollback', recover_sequence=expected)
        self.assertEqual(self.g.record()['sequence'], sequence)
