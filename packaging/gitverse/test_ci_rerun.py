import contextlib
import importlib.util
import io
from pathlib import Path
import unittest
from unittest.mock import patch, Mock

spec = importlib.util.spec_from_file_location("rerun", Path(__file__).with_name("ci_rerun.py"))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class TestDispatch(unittest.TestCase):
    def test_workflow_dispatch_is_snapshot_only(self):
        workflow = Path(__file__).resolve().parents[2] / ".gitverse/workflows/snapshot-contracts.yml"
        text = workflow.read_text()
        self.assertIn("  workflow_dispatch:", text)
        # Every job (the shards and the release-suite gate) runs only on snapshot branches.
        jobs = [l for l in text.split("\njobs:\n", 1)[1].splitlines() if l.startswith("  ") and not l.startswith("   ") and l.rstrip().endswith(":")]
        self.assertGreaterEqual(len(jobs), 2)
        self.assertEqual(text.count("if: startsWith(gitverse.ref, 'refs/heads/mcpshka-snapshots/')"), len(jobs))

    def test_fixed_branch_api_and_private_token(self):
        response = Mock(status=204)
        opener = Mock()
        opener.open.return_value.__enter__ = Mock(return_value=response)
        opener.open.return_value.__exit__ = Mock(return_value=False)
        with patch.dict(m.status, token_bytes=lambda: "secret"), patch.object(m.urllib.request, "build_opener", return_value=opener):
            out = m.dispatch("a" * 40)
        request = opener.open.call_args.args[0]
        self.assertEqual(request.method, "POST")
        self.assertEqual(request.data, b"{}")
        self.assertTrue(request.full_url.endswith("/snapshot-contracts.yml/dispatches?branch=mcpshka-snapshots%2F" + "a" * 40))
        self.assertEqual(request.get_header("Authorization"), "Bearer secret")
        self.assertNotIn("secret", str(out))
        self.assertEqual(out["state"], "accepted")

    def test_invalid_sha_never_reads_token(self):
        with patch.dict(m.status, token_bytes=Mock(side_effect=AssertionError)):
            for sha in ("HEAD", "A" * 40, "a" * 39, "a" * 40 + " --force"):
                with self.assertRaises(ValueError):
                    m.dispatch(sha)

    def test_lost_reply_is_unknown_without_retry_or_secret(self):
        output = io.StringIO()
        with patch.object(m.sys, "argv", ["rerun", "--commit", "a" * 40]), patch.object(m, "dispatch", side_effect=OSError("secret")) as call, contextlib.redirect_stdout(output):
            self.assertEqual(m.main(), 2)
        self.assertEqual(call.call_count, 1)
        self.assertIn("UNKNOWN", output.getvalue())
        self.assertNotIn("secret", output.getvalue())
