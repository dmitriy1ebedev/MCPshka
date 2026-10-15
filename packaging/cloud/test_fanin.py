import tempfile
import unittest
from pathlib import Path
import importlib.util

_spec = importlib.util.spec_from_file_location("fanin", Path(__file__).with_name("fanin.py"))
_module = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(_module)
BadEvidence, evaluate, read_json = _module.BadEvidence, _module.evaluate, _module.read_json

H = "a" * 64

class FanInTests(unittest.TestCase):
    def setUp(self):
        self.plan = {"schema": "mcpshka.cloud-plan/v1", "release_id": "r1",
                     "source_digest": H,
                     "required": {"github": ["release", "race"],
                                  "gitverse": ["arm64"], "moshub": ["sast"]}}
    def obs(self, p, s):
        return {"schema": "mcpshka.cloud-observation/v1", "release_id": "r1",
                "source_digest": H, "provider": p, "suite": s, "run_id": "42",
                "status": "success"}
    def all(self):
        return [self.obs(p, s) for p, suites in self.plan["required"].items() for s in suites]
    def test_success_is_untrusted_and_never_authorizes_deploy(self):
        r = evaluate(self.plan, self.all())
        self.assertEqual(r["state"], "observed_pass")
        self.assertEqual(r["trust"], "UNTRUSTED")
        self.assertFalse(r["deploy_authorized"])
    def test_missing_unknown_and_failure(self):
        self.assertEqual(evaluate(self.plan, self.all()[:-1])["state"], "hold")
        obs = self.all()
        obs[0]["status"] = "unknown"
        self.assertEqual(evaluate(self.plan, obs)["state"], "hold")
        obs[0]["status"] = "failure"
        self.assertEqual(evaluate(self.plan, obs)["state"], "failed")
    def test_duplicate_wrong_source_unexpected_or_fake_authority(self):
        for wrong in ("duplicate", "source", "suite", "authority"):
            obs = self.all()
            if wrong == "duplicate": obs += [obs[0]]
            if wrong == "source": obs[0]["source_digest"] = "b" * 64
            if wrong == "suite": obs[0]["suite"] = "notrequired"
            if wrong == "authority": obs[0]["deploy_authorized"] = True
            with self.subTest(wrong=wrong), self.assertRaises(BadEvidence):
                evaluate(self.plan, obs)
    def test_bad_plan(self):
        for required in ({"unknown": ["one"]}, {"github": ["one", "one"]}, {}):
            with self.assertRaises(BadEvidence):
                evaluate({**self.plan, "required": required}, [])
    def test_duplicate_json_fields_symlink_and_oversize(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "x.json"
            p.write_text('{"a":1,"a":2}')
            with self.assertRaises(BadEvidence): read_json(p)
            symlink = Path(d) / "link.json"
            symlink.symlink_to(p)
            with self.assertRaises(BadEvidence): read_json(symlink)
            p.write_bytes(b" " * 65537)
            with self.assertRaises(BadEvidence): read_json(p)

if __name__ == "__main__":
    unittest.main()
