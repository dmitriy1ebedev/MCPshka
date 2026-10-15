import importlib.util
import base64
import os
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("preflight", Path(__file__).with_name("github_ssh_preflight.py"))
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

class SSHPreflightTests(unittest.TestCase):
    def test_missing_directory_fails(self):
        with tempfile.TemporaryDirectory() as root:
            self.assertTrue(mod.check(Path(root) / "absent"))

    def test_secure_files_pass_without_connection(self):
        with tempfile.TemporaryDirectory() as root:
            p = Path(root) / "ssh"
            p.mkdir(mode=0o700)
            for name, value in (("identity", "not-a-real-key"), ("known_hosts", "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n")):
                f = p / name
                f.write_text(value)
                f.chmod(0o600)
            self.assertEqual(mod.check(p), [])
            (p / "identity").chmod(0o644)
            self.assertTrue(mod.check(p))

    def test_network_rejects_untrusted_repo_and_directory(self):
        with tempfile.TemporaryDirectory() as root:
            self.assertTrue(mod.check(Path(root), connect=True))
        self.assertTrue(mod.check(Path("/var/lib/mcpshka/git-ssh"), connect=True, repo="git@evil.example:repo"))

    def test_wrong_host_key_fails(self):
        with tempfile.TemporaryDirectory() as root:
            p = Path(root) / "ssh"
            p.mkdir(mode=0o700)
            for name in ("identity", "known_hosts"):
                f = p / name
                f.write_text("github.com ssh-ed25519 " + base64.b64encode(b"forged").decode() if name == "known_hosts" else "placeholder")
                f.chmod(0o600)
            self.assertTrue(any("mismatch" in issue for issue in mod.check(p)))

    def test_missing_host_pin_fails(self):
        with tempfile.TemporaryDirectory() as root:
            p = Path(root) / "ssh"
            p.mkdir(mode=0o700)
            for name in ("identity", "known_hosts"):
                f = p / name
                f.write_text("invalid")
                f.chmod(0o600)
            self.assertTrue(any("ED25519" in issue for issue in mod.check(p)))


    def test_genuine_pin_plus_extra_key_fails(self):
        with tempfile.TemporaryDirectory() as root:
            p = Path(root) / "ssh"
            p.mkdir(mode=0o700)
            (p / "identity").write_text("not-a-real-key")
            (p / "identity").chmod(0o600)
            hosts = p / "known_hosts"
            hosts.write_text("github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"
                             "github.com ssh-ed25519 " + base64.b64encode(b"forged").decode() + "\n")
            hosts.chmod(0o600)
            self.assertTrue(mod.check(p))

if __name__ == "__main__":
    unittest.main()
