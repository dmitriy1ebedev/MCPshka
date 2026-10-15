#!/usr/bin/env python3
"""Normalize bounded Codex Cloud / Copilot task observations. Read-only, UNTRUSTED."""
import argparse
import json
import os
from pathlib import Path
import re
import stat
import sys

SCHEMA = "mcpshka.cloud-agent-observation/v1"
ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9._:-]{0,127}\Z")
LIMIT = 65536
MAX_TASKS = 20
PROVIDERS = frozenset({"codex_cloud", "copilot_cloud"})
TERMINAL_SUCCESS = frozenset({"completed"})
TERMINAL_FAILURE = frozenset({"failed", "cancelled", "timed_out"})
IN_PROGRESS = frozenset({"queued", "in_progress", "running", "idle", "waiting_for_user", "pending"})


class BadObservation(ValueError):
    pass


def unique_fields(pairs):
    obj = {}
    for key, value in pairs:
        if key in obj:
            raise BadObservation("duplicate JSON key")
        obj[key] = value
    return obj


def reject_constant(value):
    raise BadObservation("non-finite JSON token")


def read_observation(path):
    # O_NOFOLLOW prevents switching a validated path to a symlink before open.
    fd = os.open(str(path), os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    try:
        with os.fdopen(fd, "rb") as stream:
            data_stat = os.fstat(stream.fileno())
            if not stat.S_ISREG(data_stat.st_mode) or data_stat.st_size > LIMIT:
                raise BadObservation("expected bounded regular JSON file")
            payload = stream.read(LIMIT + 1)
    except Exception:
        # fdopen owns fd after it has successfully constructed the stream.
        raise
    if len(payload) > LIMIT:
        raise BadObservation("oversized JSON data")
    try:
        return json.loads(payload, object_pairs_hook=unique_fields, parse_constant=reject_constant)
    except (UnicodeDecodeError, json.JSONDecodeError) as err:
        raise BadObservation("invalid JSON") from err


def summarize(provider, task_id, payload):
    if provider not in PROVIDERS or not isinstance(task_id, str) or not ID.fullmatch(task_id):
        raise BadObservation("invalid provider or task ID")
    if not isinstance(payload, dict) or not isinstance(payload.get("tasks"), list):
        raise BadObservation("invalid provider task list")
    tasks = payload["tasks"]
    if len(tasks) > MAX_TASKS:
        raise BadObservation("task page exceeds limit")
    seen = set()
    selected = None
    for task in tasks:
        if not isinstance(task, dict):
            raise BadObservation("malformed task")
        current_id = task.get("id")
        if not isinstance(current_id, str) or not ID.fullmatch(current_id) or current_id in seen:
            raise BadObservation("invalid or duplicated task ID")
        seen.add(current_id)
        if current_id == task_id:
            selected = task
    state = "hold"
    raw_state = "not_observed"
    if selected is not None:
        field = "status" if provider == "codex_cloud" else "state"
        value = selected.get(field)
        if isinstance(value, str) and len(value) <= 50:
            normalized = value.lower()
            if normalized in TERMINAL_SUCCESS | TERMINAL_FAILURE | IN_PROGRESS:
                raw_state = normalized
            else:
                raw_state = "unknown"
        else:
            raw_state = "unknown"
        if raw_state in TERMINAL_SUCCESS:
            state = "observed_completed"
        elif raw_state in TERMINAL_FAILURE:
            state = "observed_failed"
    return {
        "schema": SCHEMA,
        "provider": provider,
        "task_id": task_id,
        "state": state,
        "provider_state": raw_state,
        "trust": "UNTRUSTED",
        "source_verified": False,
        "artifact_verified": False,
        "deploy_authorized": False,
        "next": "authenticate_provider_and_pin_source_run_artifact_before_any_release_promotion",
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--provider", required=True, choices=sorted(PROVIDERS))
    parser.add_argument("--task-id", required=True)
    parser.add_argument("--input", required=True)
    args = parser.parse_args()
    try:
        output = summarize(args.provider, args.task_id, read_observation(Path(args.input)))
    except (BadObservation, OSError) as err:
        print(json.dumps({"schema": SCHEMA, "state": "hold", "trust": "UNTRUSTED",
                          "deploy_authorized": False, "error": str(err)[:120]}))
        return 2
    print(json.dumps(output, sort_keys=True))
    return 0 if output["state"] == "observed_completed" else 1


if __name__ == "__main__":
    sys.exit(main())
