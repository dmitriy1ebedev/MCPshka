"""Updater helper refresh is pinned, Face ID-gated and reverts on failure."""
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location("helpers", Path(__file__).with_name("install-updater-helpers.py"))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class UpdaterHelpersTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        os.chmod(root, 0o700)
        self.libexec, self.source, self.ledger = root / "libexec", root / "source", root / "ledger"
        for d in (self.libexec, self.source, self.ledger):
            d.mkdir(mode=0o700)
        for name, installed in m.HELPERS.items():
            (self.libexec / installed).write_bytes(b"old = %r\n" % name)
            (self.source / name).write_bytes(b"new = %r\n" % name)
        (self.source / "release-probe.py").write_bytes((self.libexec / m.HELPERS["release-probe.py"]).read_bytes())
        self.session = root / "session.json"
        self.session.write_text(json.dumps({"state": "active", "id": "a" * 32, "owner": "op", "generation": 3,
                                            "policy": "mcpshka-administration/v1", "auth_method": "webauthn"}))
        patches = {"OWNER": os.getuid(), "LIBEXEC": self.libexec, "LEDGER": self.ledger, "SESSION": self.session,
                   "STATE_ROOT": root / "absent-state", "LOCK": root / "lock"}
        for name, value in patches.items():
            p = mock.patch.object(m, name, value)
            p.start()
            self.addCleanup(p.stop)
        # Parents of a test temp directory are not root-owned on CI runners.
        p = mock.patch.object(m.Path, "parents", property(lambda self: ()))
        p.start()
        self.addCleanup(p.stop)

    def installed(self, name):
        return (self.libexec / m.HELPERS[name]).read_bytes()

    def test_plan_skips_unchanged_and_apply_rollback_round_trip(self):
        body = m.plan("0.1.153", self.source)
        self.assertEqual([h["name"] for h in body["helpers"]], ["state-backup.py", "state-store.py"])
        digest = m.sha(m.canonical(body))
        with self.assertRaisesRegex(ValueError, "changed since review"):
            m.apply(body, "0" * 64)
        out = m.apply(body, digest)
        self.assertEqual(out["state"], "SUCCEEDED")
        self.assertEqual(self.installed("state-store.py"), b"new = 'state-store.py'\n")
        with self.assertRaises(FileExistsError):
            m.apply(body, digest)
        self.assertEqual(m.rollback(body["operation_id"])["state"], "REVERTED")
        self.assertEqual(self.installed("state-store.py"), b"old = 'state-store.py'\n")
        with self.assertRaisesRegex(ValueError, "not the one"):
            m.rollback(body["operation_id"])

    def test_failed_post_check_restores_every_helper(self):
        body = m.plan("0.1.153", self.source)
        with mock.patch.object(m, "post_check", side_effect=RuntimeError("probe")):
            with self.assertRaises(RuntimeError):
                m.apply(body, m.sha(m.canonical(body)))
        self.assertEqual(self.installed("state-store.py"), b"old = 'state-store.py'\n")
        self.assertEqual(self.installed("state-backup.py"), b"old = 'state-backup.py'\n")
        states = sorted(p.name.split("-", 1)[1] for p in (self.ledger / body["operation_id"]).glob("*-*.json"))
        self.assertEqual(states, ["ROLLED_BACK.json", "STARTED.json"])

    def test_session_pins_and_unsafe_inputs_fail_closed(self):
        m.require_session("a" * 32, "op", 3)
        for args in (("b" * 32, "op", 3), ("a" * 32, "other", 3), ("a" * 32, "op", 4), ("x", "op", 3)):
            with self.subTest(args=args), self.assertRaises(ValueError):
                m.require_session(*args)
        (self.source / "state-store.py").chmod(0o666)
        with self.assertRaisesRegex(ValueError, "unsafe helper input"):
            m.plan("0.1.153", self.source)
        (self.source / "state-store.py").chmod(0o644)
        (self.source / "state-backup.py").write_bytes(b"def broken(:\n")
        with self.assertRaises(SyntaxError):
            m.plan("0.1.153", self.source)
        with self.assertRaises(ValueError):
            m.plan("latest", self.source)


if __name__ == "__main__":
    unittest.main()
