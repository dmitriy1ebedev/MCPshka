import os
from pathlib import Path
import tempfile
import unittest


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
        for name in ("release-probe.py", "state-store.py", "state-backup.py", "codex-bridge.py"):
            self.assertIn(name, self.script.split("RELEASE_INPUTS\n", 1)[0])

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


if __name__ == "__main__":
    unittest.main()
