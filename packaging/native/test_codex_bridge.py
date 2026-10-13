#!/usr/bin/env python3
"""Offline guard tests; no Codex daemon or real model turns."""
import importlib.util
import pathlib
import unittest

SCRIPT = pathlib.Path(__file__).with_name("codex-bridge.py")
SPEC = importlib.util.spec_from_file_location("mcpshka_codex_bridge", SCRIPT)
BRIDGE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(BRIDGE)


class FakeRPC:
    def __init__(self, loaded="idle"):
        self.loaded = loaded
        self.calls = []

    def call(self, name, params):
        self.calls.append((name, params))
        if name == "model/list":
            return {"data": [{
                "model": "sample-model",
                "supportedReasoningEfforts": [{"reasoningEffort":"low"},{"reasoningEffort":"high"}],
            }]}
        if name == "thread/read":
            return {"thread": {"status":{"type":self.loaded}}}
        if name == "thread/queue/add":
            return {"queuedSubmission":{"id":"queue_abcdefgh"}}
        if name == "turn/start":
            return {"turn":{"id":"turn_abcdefgh","status":"inProgress"}}
        raise AssertionError("unexpected RPC "+name)


BASE = {
    "session_id":"session_12345",
    "message":"read only",
    "request_id":"a"*32,
}

class BridgePolicyTests(unittest.TestCase):
    def test_existing_owner_queue_still_works(self):
        rpc=FakeRPC()
        out=BRIDGE.task_submit(rpc,dict(BASE,mode="queue"))
        self.assertEqual(out["state"],"queued")
        self.assertEqual([x[0] for x in rpc.calls],["thread/read","thread/queue/add"])

    def test_selected_model_not_silently_discarded(self):
        rpc=FakeRPC()
        with self.assertRaisesRegex(ValueError,"override is not enabled"):
            BRIDGE.task_submit(rpc,dict(BASE,mode="start",model="sample-model",reasoning_effort="high"))
        self.assertEqual([x[0] for x in rpc.calls],["model/list"])
        self.assertFalse(any(name=="turn/start" for name,_ in rpc.calls))

    def test_unsupported_effort_fails_before_turn(self):
        rpc=FakeRPC()
        with self.assertRaisesRegex(ValueError,"effort unsupported"):
            BRIDGE.task_submit(rpc,dict(BASE,mode="start",model="sample-model",reasoning_effort="xhigh"))
        self.assertFalse(any(name=="turn/start" for name,_ in rpc.calls))

    def test_queue_cannot_accept_overrides(self):
        rpc=FakeRPC()
        with self.assertRaises(ValueError):
            BRIDGE.task_submit(rpc,dict(BASE,mode="queue",model="sample-model"))
        self.assertEqual(rpc.calls,[])

    def test_existing_idle_start_remains_read_only(self):
        rpc=FakeRPC()
        out=BRIDGE.task_submit(rpc,dict(BASE,mode="start"))
        self.assertEqual(out["mode"],"read-only")
        self.assertEqual([name for name,_ in rpc.calls],["thread/read","turn/start"])
        self.assertEqual(rpc.calls[-1][1]["sandboxPolicy"],{"type":"readOnly"})

    def test_existing_active_start_rejected(self):
        rpc=FakeRPC(loaded="active")
        with self.assertRaisesRegex(ValueError,"busy"):
            BRIDGE.task_submit(rpc,dict(BASE,mode="start"))
        self.assertEqual([name for name,_ in rpc.calls],["thread/read"])

if __name__ == "__main__":
    unittest.main()
