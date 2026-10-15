import datetime as dt
from contextlib import contextmanager
import importlib.util
import json
import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('broker109', Path(__file__).with_name('broker109-upgrade.py'))
upgrade = importlib.util.module_from_spec(spec)
spec.loader.exec_module(upgrade)


@contextmanager
def simulated_root():
    # Exercise root-only logic on private fixtures; host commands stay mocked.
    real_fstat, real_lstat = os.fstat, Path.lstat
    def root_owned(info):
        fields = {name: getattr(info, name) for name in dir(info) if name.startswith('st_')}
        fields['st_uid'] = 0
        return SimpleNamespace(**fields)
    with patch.object(upgrade.os, 'geteuid', return_value=0), \
            patch.object(upgrade.os, 'fstat', side_effect=lambda fd: root_owned(real_fstat(fd))), \
            patch.object(Path, 'lstat', autospec=True, side_effect=lambda path: root_owned(real_lstat(path))):
        yield


class UpgradeTests(unittest.TestCase):
    @simulated_root()
    def test_requires_dependency_is_started_after_upgrade_and_rollback(self):
        for rollback in (False, True):
            with self.subTest(rollback=rollback), tempfile.TemporaryDirectory() as d:
                root = Path(d)
                state = root / 'state'
                state.mkdir(mode=0o700)
                target, source = root / 'broker', root / 'candidate'
                target.write_bytes(b'previous')
                source.write_bytes(b'candidate')
                target.chmod(0o755)
                original_read = upgrade.read_fixed
                def read(path, **kwargs):
                    if path == Path(upgrade.__file__).absolute():
                        return b'test root-owned launcher'
                    return b'candidate' if path == source else original_read(path, **kwargs)
                def safe_path(value):
                    return root / 'deploy.lock' if str(value) == '/run/mcpshka-self-deploy.lock' else Path(value)
                def protocol():
                    if rollback:
                        raise RuntimeError('injected incompatible candidate')
                with patch.object(upgrade, 'STATE', state), patch.object(upgrade, 'TARGET', target), patch.object(upgrade, 'SOURCE', source), \
                        patch.object(upgrade, 'PREVIOUS_SHA', upgrade.digest(b'previous')), patch.object(upgrade, 'CANDIDATE_SHA', upgrade.digest(b'candidate')), \
                        patch.object(upgrade, 'read_fixed', side_effect=read), patch.object(upgrade, 'Path', side_effect=safe_path), \
                        patch.object(upgrade, 'health'), patch.object(upgrade, 'wait_health'), patch.object(upgrade, 'check_protocol', side_effect=protocol), \
                        patch.object(upgrade, 'call', return_value=b'0\n') as call, \
                        patch.object(upgrade.os, 'statvfs', return_value=SimpleNamespace(f_bavail=10 << 20, f_frsize=4096, f_blocks=20 << 20)), \
                        patch.object(upgrade.os.sys, 'argv', ['bootstrap']):
                    if rollback:
                        with self.assertRaisesRegex(RuntimeError, 'previous broker verified'):
                            upgrade.main()
                    else:
                        upgrade.main()
                    starts = [c for c in call.call_args_list if c.args == ('/usr/bin/systemctl', 'start', 'mcpshka.service')]
                    self.assertEqual(len(starts), 2 if rollback else 1)
                    tunnels = [c for c in call.call_args_list if c.args == ('/usr/bin/systemctl', 'start', 'mcpshka-tunnel.service')]
                    self.assertEqual(len(tunnels), 2 if rollback else 1)
                self.assertEqual(target.read_bytes(), b'previous' if rollback else b'candidate')

    def test_unprivileged_invocation_cannot_enter_maintenance(self):
        with patch.object(upgrade.os, 'geteuid', return_value=994):
            with self.assertRaisesRegex(RuntimeError, 'authorized root'):
                upgrade.main()

    def test_read_rejects_aliases_permissions_owners_and_limits(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / 'candidate'
            p.write_bytes(b'pinned')
            p.chmod(0o600)
            self.assertEqual(upgrade.read_fixed(p, owner=os.geteuid()), b'pinned')
            with self.assertRaises(RuntimeError):
                upgrade.read_fixed(p, owner=os.geteuid() + 1)
            with self.assertRaises(RuntimeError):
                upgrade.read_fixed(p, owner=os.geteuid(), limit=2)
            p.chmod(0o666)
            with self.assertRaises(RuntimeError):
                upgrade.read_fixed(p, owner=os.geteuid())
            p.chmod(0o600)
            alias = Path(d) / 'alias'
            alias.symlink_to(p)
            with self.assertRaises(OSError):
                upgrade.read_fixed(alias, owner=os.geteuid())
            alias.unlink()
            os.link(p, alias)
            with self.assertRaises(RuntimeError):
                upgrade.read_fixed(p, owner=os.geteuid())

    def test_atomic_backup_and_receipt_preserve_private_files(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            p = root / 'binary'
            upgrade.atomic_write(p, b'old', 0o600)
            upgrade.atomic_write(p, b'new', 0o755)
            self.assertEqual(p.read_bytes(), b'new')
            self.assertEqual(p.stat().st_mode & 0o777, 0o755)
            upgrade.receipt(root, 'ROLLBACK_FAILED_HOLD')
            self.assertEqual(json.loads((root / 'receipt.json').read_text())['state'], 'ROLLBACK_FAILED_HOLD')
            self.assertEqual((root / 'receipt.json').stat().st_mode & 0o777, 0o600)
            self.assertFalse(list(root.glob('.broker109-*')))

    @simulated_root()
    def test_quiet_check_holds_active_and_malformed_tasks(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            p = root / ('task-' + 'a' * 32 + '.json')
            def save(value):
                p.write_text(json.dumps(value))
                p.chmod(0o600)
            now = dt.datetime.now(dt.timezone.utc)
            good = {'state': 'authorized', 'expires_at': (now - dt.timedelta(minutes=1)).isoformat()}
            save(good)
            upgrade.quiet_tasks(root)
            good['expires_at'] = (now + dt.timedelta(minutes=1)).isoformat()
            save(good)
            with self.assertRaisesRegex(RuntimeError, 'active privileged'):
                upgrade.quiet_tasks(root)
            good['state'] = 'rolled_back'
            save(good)
            upgrade.quiet_tasks(root)
            p.write_text('{')
            with self.assertRaises(ValueError):
                upgrade.quiet_tasks(root)

    def test_failed_replace_keeps_previous_binary_and_cleans_only_own_temporary(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            p = root / 'binary'
            p.write_bytes(b'previous')
            with patch.object(upgrade.os, 'replace', side_effect=OSError('injected rename failure')):
                with self.assertRaises(OSError):
                    upgrade.atomic_write(p, b'candidate', 0o755)
            self.assertEqual(p.read_bytes(), b'previous')
            self.assertFalse(list(root.glob('.broker109-*')))

    @simulated_root()
    def test_pending_passkey_challenge_blocks_upgrade(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            p = root / ('passkey-' + 'b' * 32 + '.json')
            p.write_text(json.dumps({'expires_at': (dt.datetime.now(dt.timezone.utc) + dt.timedelta(minutes=1)).isoformat()}))
            p.chmod(0o600)
            with self.assertRaisesRegex(RuntimeError, 'active privileged'):
                upgrade.quiet_tasks(root)

    def test_health_retries_obey_one_wall_clock_deadline(self):
        for error in (OSError('not ready'), upgrade.subprocess.TimeoutExpired('systemctl', 2)):
            with self.subTest(error=type(error).__name__), \
                    patch.object(upgrade.time, 'monotonic', side_effect=[0, 0, 31]), \
                    patch.object(upgrade.time, 'sleep') as sleep, \
                    patch.object(upgrade, 'health', side_effect=error) as health:
                with self.assertRaisesRegex(RuntimeError, 'deadline'):
                    upgrade.wait_health('pinned')
                self.assertEqual(health.call_count, 1)
                sleep.assert_called_once_with(1)

    @simulated_root()
    def test_active_task_does_not_stop_the_running_broker(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            state = root / 'state'
            state.mkdir(mode=0o700)
            target, source = root / 'broker', root / 'candidate'
            target.write_bytes(b'previous')
            source.write_bytes(b'candidate')
            target.chmod(0o755)
            permit = state / ('task-' + 'c' * 32 + '.json')
            permit.write_text(json.dumps({'state': 'authorized', 'expires_at': (dt.datetime.now(dt.timezone.utc) + dt.timedelta(minutes=1)).isoformat()}))
            permit.chmod(0o600)
            original_read = upgrade.read_fixed
            def read(path, **kwargs):
                if path == Path(upgrade.__file__).absolute():
                    return b'test root-owned launcher'
                return b'candidate' if path == source else original_read(path, **kwargs)
            def safe_path(value):
                return root / 'deploy.lock' if str(value) == '/run/mcpshka-self-deploy.lock' else Path(value)
            with patch.object(upgrade, 'STATE', state), patch.object(upgrade, 'TARGET', target), patch.object(upgrade, 'SOURCE', source), \
                    patch.object(upgrade, 'PREVIOUS_SHA', upgrade.digest(b'previous')), patch.object(upgrade, 'CANDIDATE_SHA', upgrade.digest(b'candidate')), \
                    patch.object(upgrade, 'read_fixed', side_effect=read), patch.object(upgrade, 'Path', side_effect=safe_path), \
                    patch.object(upgrade, 'health'), patch.object(upgrade, 'wait_health'), patch.object(upgrade, 'call', return_value=b'0\n') as call, \
                    patch.object(upgrade.os, 'statvfs', return_value=SimpleNamespace(f_bavail=10 << 20, f_frsize=4096, f_blocks=20 << 20)), \
                    patch.object(upgrade.os.sys, 'argv', ['bootstrap']):
                with self.assertRaisesRegex(RuntimeError, 'active privileged'):
                    upgrade.main()
                call.assert_not_called()
            self.assertEqual(target.read_bytes(), b'previous')


if __name__ == '__main__':
    unittest.main()
