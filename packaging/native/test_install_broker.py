import os
import json
import sys
from pathlib import Path
import tempfile
import unittest
import importlib.util
from unittest import mock


class InstallerInputTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.script = Path(__file__).with_name("install-broker.sh").read_text()
        code = cls.script.split("<<'RELEASE_INPUTS'\n", 1)[1].split("\nRELEASE_INPUTS", 1)[0]
        namespace = {}
        exec(code.rsplit("\n_verify_inputs(sys.argv[1:], 0)", 1)[0], namespace)
        cls.verify = staticmethod(namespace["_verify_inputs"])

    def test_preflight_precedes_all_installs_and_checks_service_uid(self):
        self.assertLess(self.script.index("RELEASE_INPUTS\n"), self.script.index("groupadd --system"))
        self.assertIn('_verify_inputs(sys.argv[1:], 0)', self.script)
        self.assertIn('"$BROKER_TARGET" call systemctl show', self.script)
        self.assertNotIn('runuser -u "$MCPSHKA_USER"', self.script)
        self.assertIn('other PIDs are denied', self.script)
        for name in ("release-probe.py", "state-store.py", "rescue.py"):
            self.assertIn(name, self.script.split("RELEASE_INPUTS\n", 1)[0])

    def test_rescue_helper_is_preflighted_and_installed_without_enabling_timer(self):
        self.assertTrue(Path(__file__).with_name("rescue.py").is_file())
        preflight=self.script.split("RELEASE_INPUTS\n",1)[0]
        self.assertIn('"$RESCUE_SOURCE"',preflight)
        self.assertIn('RESCUE_TARGET="/usr/local/libexec/mcpshka-rescue.py"',self.script)
        self.assertIn('install -o root -g root -m 0755 "$RESCUE_SOURCE" "$RESCUE_TARGET"',self.script)
        self.assertNotIn('enable mcpshka-rescue.timer',self.script)
        self.assertNotIn('start mcpshka-rescue.timer',self.script)

    def test_real_inputs_reject_aliases_links_permissions_and_bad_python(self):
        with tempfile.TemporaryDirectory(dir="/var/tmp") as tmp:
            root = Path(tmp)
            source = root / "helper.py"
            source.write_text("pass\n")
            self.verify([str(source)], os.getuid())
            source.chmod(0o666)
            with self.assertRaises(ValueError):
                self.verify([str(source)], os.getuid())
            source.chmod(0o600)
            alias = root / "alias.py"
            alias.symlink_to(source)
            with self.assertRaises(ValueError):
                self.verify([str(alias)], os.getuid())
            alias.unlink()
            os.link(source, alias)
            with self.assertRaises(ValueError):
                self.verify([str(source)], os.getuid())
            alias.unlink()
            root.chmod(0o777)
            with self.assertRaises(ValueError):
                self.verify([str(source)], os.getuid())
            root.chmod(0o700)
            source.write_text("broken python (\n")
            with self.assertRaises(SyntaxError):
                self.verify([str(source)], os.getuid())
            with self.assertRaises(FileNotFoundError):
                self.verify([str(root / "missing")], os.getuid())
            if os.getuid() != 0:
                source.write_text("pass\n")
                with self.assertRaises(ValueError):
                    self.verify([str(source)], 0)

    def test_docker_scopes_are_persistent_exact_and_separate(self):
        code = self.script.split('python3 - "$ENV_FILE" "$config_tmp" <<\'PY\'\n', 1)[1].split('\nPY', 1)[0]
        with tempfile.TemporaryDirectory(dir="/var/tmp") as tmp:
            env = Path(tmp) / "env"
            out = Path(tmp) / "broker.json"
            env.write_text("MCPSHKA_DOCKER_READ_CONTAINERS=homeassistant,torrserver\nMCPSHKA_DOCKER_TERMINAL_CONTAINERS=homeassistant,torrserver\n")
            previous = sys.argv
            try:
                sys.argv = ["fixture", str(env), str(out)]
                exec(compile(code, "installer-config", "exec"), {})
                config = json.loads(out.read_text())
                self.assertEqual(config["docker_read"], ["homeassistant", "torrserver"])
                self.assertEqual(config["docker_terminal"], ["homeassistant", "torrserver"])
                self.assertEqual(config["docker_mutation"], [])
                self.assertEqual(config["docker_restart"], [])
                env.write_text("")
                exec(compile(code, "installer-config", "exec"), {})
                config = json.loads(out.read_text())
                self.assertEqual(config["docker_read"], [])
                self.assertEqual(config["docker_terminal"], [])
            finally:
                sys.argv = previous



class RescueReadinessTests(unittest.TestCase):
    def setUp(self):
        spec = importlib.util.spec_from_file_location("rescue_fixture", Path(__file__).with_name("rescue.py"))
        self.rescue = importlib.util.module_from_spec(spec)
        # Loading the fixture must not open the production state store.
        with mock.patch.object(importlib.util, "spec_from_file_location"), mock.patch.object(sys, "dont_write_bytecode"):
            spec.loader.exec_module(self.rescue)

    def responses(self, tunnel_body, status=200):
        def urlopen(url, timeout):
            response = mock.MagicMock()
            response.__enter__.return_value = response
            response.status = status if url.endswith("/readyz") else 200
            response.read.side_effect = lambda limit: (tunnel_body if url.endswith("/readyz") else b'{}')[:limit]
            return response
        return mock.patch.object(self.rescue.urllib.request, "urlopen", side_effect=urlopen)

    def test_snapshot_rejects_placeholder_and_partial_readiness(self):
        with mock.patch.object(self.rescue, "unit", return_value="active"), mock.patch.object(self.rescue, "oob_paths", return_value=[]):
            for body, status, expected in ((b"ready\n", 200, True), (b"ready (mcp startup probe timed out)", 200, False),
                                           (b"read", 200, False), (b"ready", 503, False), (b"ready" + b" " * 2044, 200, False)):
                with self.subTest(body=body[:40], status=status), self.responses(body, status):
                    result = self.rescue.snapshot()
                    self.assertTrue(result["health"])
                    self.assertEqual(result["ready"], expected)

    def test_watcher_does_not_loop_on_degraded_http_200(self):
        with mock.patch.object(self.rescue, "unit", return_value="active"), mock.patch.object(self.rescue, "oob_paths", return_value=[]), \
                mock.patch.object(self.rescue, "recover") as recover, self.responses(b"ready (mcp startup probe timed out)"):
            self.assertEqual(self.rescue.watch()["state"], "hold_tunnel_reconcile")
            recover.assert_not_called()

    def test_explicit_reconnect_restarts_only_tunnel_then_verifies(self):
        with mock.patch.object(self.rescue, "unit", return_value="active"), mock.patch.object(self.rescue, "oob_paths", return_value=[]), \
                mock.patch.object(self.rescue, "run", return_value=(0, b"")) as run:
            with self.responses(b"ready (mcp startup probe timed out)"):
                before = self.rescue.snapshot()
            with self.responses(b"ready"):
                result = self.rescue.reconnect(before)
            self.assertEqual(result["state"], "verified")
            run.assert_called_once_with(["/usr/bin/systemctl", "restart", self.rescue.TUNNEL], 20)


if __name__ == "__main__":
    unittest.main()
