"""Shared offline contracts, exercised beside each provider's wake script."""
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import MagicMock as Mock, patch

ROOT = Path(__file__).resolve().parents[2]


def need_full_tree(case, rel):
    """The sealed module snapshot carries only cmd/, internal/, packaging/ and
    docs (snapshotfiles.ModulePath); site CI configs are checked on the full
    tree by that site's own CI run."""
    if not (ROOT / rel).exists():
        case.skipTest(rel + " is outside the sealed module snapshot")


class WakeChecks(unittest.TestCase):
    site = None

    def load(self):
        spec = importlib.util.spec_from_file_location("wake_under_test", ROOT / "packaging/forges/runner_wake.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    def test_single_post_body_and_secret_redaction(self):
        m = self.load()
        provider = "provider-secret"
        auth = ("https://api.github.com/repos/test/repo" if self.site == "github"
                else "https://api.gitverse.ru/repos/test/repo/actions/runs")
        # Exercise credential helpers too, without opening any credential files.
        def fixture(path):
            if path.endswith("extra_forge.py"):
                return {"SITES": {"github": {"api": auth}}, "token": lambda _: provider}
            if path.endswith("ci_status.py"):
                return {"URL": auth, "token_bytes": lambda: provider}
            return {"TOKEN": "fake", "private_file": lambda *_: provider.encode()}
        token = "mrt_" + "a" * 64
        for reply in ([200, 204] if self.site == "github" else [204] if self.site == "gitverse" else [201]):
            opener = Mock()
            opener.open.return_value.__enter__.return_value = Mock(status=reply)
            output = io.StringIO()
            with patch.dict(os.environ, MCPSHKA_RUNNER_URL="https://runner.example", MCPSHKA_RUNNER_TOKEN=token), patch.object(m.runpy, "run_path", side_effect=fixture), patch.object(m.urllib.request, "build_opener", return_value=opener), contextlib.redirect_stdout(output):
                self.assertEqual(m.main(self.site), 0)
            opener.open.assert_called_once()
            req = opener.open.call_args.args[0]
            self.assertEqual(req.method, "POST")
            body = json.loads(req.data)
            if self.site == "moshub":
                self.assertEqual(req.full_url, "https://hub.mos.ru/api/v4/projects/87912/pipeline")
                self.assertEqual(body["ref"], "main")
                self.assertEqual(body["variables"], [{"key": "MCPSHKA_RUNNER_URL", "value": "https://runner.example"}, {"key": "MCPSHKA_RUNNER_TOKEN", "value": token}])
            else:
                self.assertIn("/workflows/runner.yml/dispatches", req.full_url)
                inputs = body["inputs"] if self.site == "github" else body
                self.assertEqual(inputs, {"url": "https://runner.example", "token": token})
                if self.site == "gitverse":
                    self.assertTrue(req.full_url.endswith("?branch=main"))
                else:
                    self.assertEqual(body["ref"], "main")
            self.assertNotIn(token, req.full_url)
            self.assertNotIn(token, output.getvalue())
            self.assertNotIn(provider, output.getvalue())
            self.assertEqual(json.loads(output.getvalue())["state"], "accepted")

    def test_ambiguous_post_is_not_retried(self):
        m = self.load()
        opener = Mock()
        opener.open.side_effect = TimeoutError("secret")
        out = io.StringIO()
        with patch.dict(os.environ, MCPSHKA_RUNNER_URL="https://runner.example", MCPSHKA_RUNNER_TOKEN="mrt_"+"a"*64), patch.object(m,"credentials",return_value=("https://api.example/dispatch",{},(204,))), patch.object(m.urllib.request,"build_opener",return_value=opener), contextlib.redirect_stdout(out):
            self.assertEqual(m.main(self.site),2)
        opener.open.assert_called_once()
        self.assertIn("DO_NOT_REPLAY",out.getvalue())
        self.assertNotIn("secret",out.getvalue())
        with self.assertRaises(ValueError):
            m.NoRedirect().redirect_request(None,None,None,None,None,None,None)

    def test_bad_credentials_never_dispatch(self):
        m = self.load()
        for origin,token in [("http://runner.example","mrt_"+"a"*64),("https://runner.example/path","mrt_"+"a"*64),("https://runner.example","bad")]:
            with patch.dict(os.environ,MCPSHKA_RUNNER_URL=origin,MCPSHKA_RUNNER_TOKEN=token),patch.object(m,"credentials",side_effect=AssertionError):
                with self.assertRaises(ValueError):
                    m.dispatch(self.site)

    def test_workflow_yaml_and_isolation(self):
        import yaml
        need_full_tree(self, ".gitlab-ci.yml" if self.site == "moshub" else "."+self.site+"/workflows/runner.yml")
        if self.site == "moshub":
            data = yaml.safe_load((ROOT / ".gitlab-ci.yml").read_text())
            job = data["runner"]
            self.assertEqual(job["timeout"],"45m")
            self.assertEqual(job["resource_group"],"mcpshka-pull-runner")
            self.assertEqual(job["before_script"], data["moshub-test-build"]["before_script"])
            self.assertIn("runuser -u moshub -- python3", "\n".join(job["script"]))
            self.assertIn("MCPSHKA_RUNNER_TOKEN",data["workflow"]["rules"][0]["if"])
            self.assertEqual(data["moshub-test-build"]["rules"][0]["when"],"never")
            self.assertEqual(data["moshub-test-build"]["rules"][1], data["workflow"]["rules"][1])
            script = "\n".join(job["script"])
        else:
            data = yaml.safe_load((ROOT / ("."+self.site) / "workflows/runner.yml").read_text())
            trigger = data.get("on",data.get(True))
            self.assertEqual(set(trigger["workflow_dispatch"]["inputs"]),{"url","token"})
            self.assertFalse(data["concurrency"]["cancel-in-progress"])
            job = data["jobs"]["runner"]
            self.assertEqual(job["timeout-minutes"],45)
            script = job["steps"][-1]["run"]
            self.assertIn("::add-mask::",script)
        self.assertIn("--idle-exit 3",script)
        self.assertIn('$RUNNER_TEMP/k.json',script)
        self.assertNotIn("--token",script)

    def test_agent_idle_exit_and_temp_conf_without_token_log(self):
        agent = runpy.run_path(str(ROOT / "internal/runnerhub/agent.py"))
        main = agent["main"]
        g = main.__globals__
        token = "mrt_"+"b"*64
        with tempfile.TemporaryDirectory() as directory:
            conf = str(Path(directory)/"k.json")
            out = io.StringIO()
            api = Mock(return_value={"id":"r-fake","key":"mrk_test"})
            with patch.dict(os.environ,MCPSHKA_RUNNER_TOKEN=token), patch("sys.argv",["agent","--url","https://runner.example","--conf",conf,"--idle-exit","3"]), patch.dict(g,api=api,ensure_tools=lambda:None,set_home=lambda _:None,caps=lambda:{}), patch.object(g["time"],"monotonic",side_effect=[0,181]),contextlib.redirect_stdout(out):
                main()
            api.assert_called_once()
            self.assertEqual(json.loads(Path(conf).read_text())["id"],"r-fake")
            self.assertEqual(Path(conf).stat().st_mode & 0o777,0o600)
            self.assertNotIn(token,out.getvalue())

    def test_keeper_autostart_configuration(self):
        import subprocess
        setup = (ROOT / "internal/runnerhub/setup.sh").read_text()
        script = setup.split("python3 - \"$D\" <<'PY'\n", 1)[1].split("\nPY\n", 1)[0]
        with tempfile.TemporaryDirectory() as d:
            subprocess.run(["python3", "-", d], input=script.encode(), check=True)
            data = json.loads((Path(d)/"keeper.code-workspace").read_text())
            task = data["tasks"]["tasks"][0]
            self.assertEqual(task["runOptions"]["runOn"], "folderOpen")
            self.assertEqual(task["args"], [str(Path(d)/"start")])
            self.assertEqual(data["settings"]["task.allowAutomaticTasks"], "on")
        need_full_tree(self, ".vscode/tasks.json")
        data = json.loads((ROOT / ".vscode/tasks.json").read_text())
        self.assertEqual(data["tasks"][0]["runOptions"]["runOn"], "folderOpen")
        self.assertIn(".mcpshka-runner/start", data["tasks"][0]["command"])
