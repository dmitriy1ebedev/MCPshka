"""Acceptance checks for offline state-store migration and restoration."""
import pathlib
import sqlite3
import subprocess
import sys
import tempfile
import unittest

TOOL = pathlib.Path(__file__).with_name('state_store.py')


class StateStoreTest(unittest.TestCase):
    def run_tool(self, *args):
        return subprocess.run([sys.executable, str(TOOL), *map(str, args)],
                              capture_output=True, text=True, timeout=15)

    def fixture(self, root):
        source = root / 'source'
        (source / 'jobs' / 'job-1').mkdir(parents=True)
        (source / 'jobs' / 'job-1' / 'metadata.json').write_bytes(b'{"state":"done"}\n')
        (source / 'jobs' / 'job-1' / 'stdout.log').write_bytes(b'UNTRUSTED log\x00\n')
        (source / 'leases').mkdir()
        (source / 'leases' / 'lease.json').write_bytes(b'{"token":"private-test-token"}\n')
        return source

    def test_restore_reproduces_bytes_after_migration_up_and_down(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            source = self.fixture(root)
            database = root / 'state.db'
            result = self.run_tool('snapshot', source, database)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn('private-test-token', result.stdout + result.stderr)
            self.assertEqual(database.stat().st_mode & 0o777, 0o600)
            for version in (2, 1):
                result = self.run_tool('migrate', database, version)
                self.assertEqual(result.returncode, 0, result.stderr)
                with sqlite3.connect(database) as connection:
                    self.assertEqual(connection.execute('PRAGMA user_version').fetchone()[0], version)
            restored = root / 'restored'
            result = self.run_tool('restore', database, restored)
            self.assertEqual(result.returncode, 0, result.stderr)
            for path in source.rglob('*'):
                if path.is_file():
                    self.assertEqual(path.read_bytes(), (restored / path.relative_to(source)).read_bytes())

    def test_symlink_and_size_limit_fail_without_publishing_database(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            source = self.fixture(root)
            database = root / 'state.db'
            result = self.run_tool('snapshot', source, database, '--max-bytes', 1)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(database.exists())
            link = source / 'leases' / 'link.json'
            link.symlink_to(source / 'leases' / 'lease.json')
            result = self.run_tool('snapshot', source, database)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(database.exists())

    def test_restore_rejects_existing_destination_and_corrupt_payload(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            source = self.fixture(root)
            database = root / 'state.db'
            result = self.run_tool('snapshot', source, database)
            self.assertEqual(result.returncode, 0, result.stderr)
            result = self.run_tool('restore', database, source)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual((source / 'leases' / 'lease.json').read_bytes(), b'{"token":"private-test-token"}\n')
            with sqlite3.connect(database) as connection:
                connection.execute("UPDATE records SET payload=x'00'")
            restored = root / 'restored'
            result = self.run_tool('restore', database, restored)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(restored.exists())

    def test_path_escape_and_unknown_schema_are_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            source = self.fixture(root)
            database = root / 'state.db'
            result = self.run_tool('snapshot', source, database)
            self.assertEqual(result.returncode, 0, result.stderr)
            with sqlite3.connect(database) as connection:
                connection.execute("UPDATE records SET path='../escaped' WHERE path LIKE '%lease.json'")
            result = self.run_tool('restore', database, root / 'restored')
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse((root / 'escaped').exists())
            with sqlite3.connect(database) as connection:
                connection.execute('PRAGMA user_version=99')
            result = self.run_tool('migrate', database, 1)
            self.assertNotEqual(result.returncode, 0)
            with sqlite3.connect(database) as connection:
                self.assertEqual(connection.execute('PRAGMA user_version').fetchone()[0], 99)


if __name__ == '__main__':
    unittest.main()
