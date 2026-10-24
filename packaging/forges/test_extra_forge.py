import io
import json
import unittest
from contextlib import redirect_stdout
from unittest import mock

import extra_forge as ef

C = "a" * 40
T = "b" * 40


def run(fn, *args):
    buf = io.StringIO()
    with redirect_stdout(buf):
        code = fn(*args)
    return code, json.loads(buf.getvalue())


class Verdict(unittest.TestCase):
    def test_report_must_name_commit_and_tree(self):
        good = {"commit": C, "tree": T, "checks": {"race": "success", "amd64": "success"}}
        self.assertEqual(ef.verdict(good, C, T, "sourcecraft")[0], True)
        self.assertIsNone(ef.verdict(dict(good, commit="c" * 40), C, T, "sourcecraft"))
        self.assertIsNone(ef.verdict(dict(good, tree="c" * 40), C, T, "sourcecraft"))
        self.assertEqual(ef.verdict(dict(good, checks={"race": "success"}), C, T, "sourcecraft")[0], False)


class GitFlicStatus(unittest.TestCase):
    def pipelines(self, *items):
        return {"_embedded": {"restPipelineModelList": list(items)}}

    def test_only_the_snapshot_pipeline_of_the_commit_counts(self):
        other = {"commitId": C, "ref": "main", "status": "SUCCESS"}
        mine = {"commitId": C, "ref": "mcpshka-snapshots/" + C, "status": "FAILED", "localId": 3}
        with mock.patch.object(ef, "api_get", return_value=self.pipelines(other, mine)):
            _, out = run(ef.status_gitflic, C, "t")
        self.assertEqual(out["state"], "observed_fail")
        self.assertEqual(out["pipeline"], 3)

    def test_success_and_missing(self):
        mine = {"commitId": C, "ref": "mcpshka-snapshots/" + C, "status": "SUCCESS"}
        with mock.patch.object(ef, "api_get", return_value=self.pipelines(mine)):
            self.assertEqual(run(ef.status_gitflic, C, "t")[1]["state"], "observed_pass")
        with mock.patch.object(ef, "api_get", return_value=self.pipelines()):
            out = run(ef.status_gitflic, C, "t")[1]
        self.assertEqual((out["state"], out["code"]), ("HOLD", "no_pipeline_for_commit"))


class Publish(unittest.TestCase):
    def test_moved_snapshot_ref_is_refused(self):
        ok = mock.Mock(returncode=0)
        with mock.patch.object(ef, "git", return_value=ok), mock.patch.object(ef, "token", return_value="t"), \
                mock.patch.object(ef, "remote_head", return_value="c" * 40):
            code, out = run(ef.publish, "gitflic", C)
        self.assertEqual((code, out["code"]), (2, "snapshot_ref_moved"))

    def test_output_never_contains_token(self):
        ok = mock.Mock(returncode=0)
        with mock.patch.object(ef, "git", return_value=ok), mock.patch.object(ef, "token", return_value="SECRET-T"), \
                mock.patch.object(ef, "remote_head", side_effect=["", C]):
            _, out = run(ef.publish, "sourcecraft", C)
        self.assertNotIn("SECRET-T", json.dumps(out))
        self.assertEqual(out["state"], "PUBLISHED")


if __name__ == "__main__":
    unittest.main()
