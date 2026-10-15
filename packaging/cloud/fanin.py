#!/usr/bin/env python3
"""Read-only, fail-closed fan-in of untrusted distributed CI observations."""
import argparse
import json
from pathlib import Path
import re
import sys

SCHEMA = "mcpshka.cloud-observation/v1"
PROVIDERS = {"github", "gitverse", "moshub"}
HEXDIGEST = re.compile(r"[0-9a-f]{64}\Z")
IDENT = re.compile(r"[A-Za-z0-9][A-Za-z0-9._:-]{0,127}\Z")


class BadEvidence(ValueError):
    pass


def pairs_unique(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise BadEvidence("duplicate JSON key")
        result[key] = value
    return result


def read_json(path):
    path = Path(path)
    if path.is_symlink() or not path.is_file():
        raise BadEvidence("not a regular evidence file")
    with path.open("rb") as f:
        raw = f.read(65537)
    if len(raw) > 65536:
        raise BadEvidence("evidence file exceeds 64 KiB")
    try:
        return json.loads(raw, object_pairs_hook=pairs_unique,
                          parse_constant=lambda _: (_ for _ in ()).throw(BadEvidence("nonfinite number")))
    except (UnicodeDecodeError, json.JSONDecodeError) as e:
        raise BadEvidence("invalid JSON") from e


def check_ident(value):
    return isinstance(value, str) and IDENT.fullmatch(value) is not None


def check_digest(value):
    return isinstance(value, str) and HEXDIGEST.fullmatch(value) is not None


def evaluate(plan, observations):
    if not isinstance(plan, dict) or plan.get("schema") != "mcpshka.cloud-plan/v1":
        raise BadEvidence("invalid plan schema")
    if not check_ident(plan.get("release_id")) or not check_digest(plan.get("source_digest")):
        raise BadEvidence("invalid release identity")
    requirements = plan.get("required")
    if not isinstance(requirements, dict) or not requirements:
        raise BadEvidence("missing requirements")
    expected = set()
    for provider, suites in requirements.items():
        if provider not in PROVIDERS or not isinstance(suites, list) or not suites:
            raise BadEvidence("invalid provider")
        if any(not check_ident(s) for s in suites) or len(suites) != len(set(suites)):
            raise BadEvidence("invalid suite")
        expected.update((provider, suite) for suite in suites)
    observed = {}
    for receipt in observations:
        if not isinstance(receipt, dict) or receipt.get("schema") != SCHEMA:
            raise BadEvidence("invalid observation schema")
        provider, suite = receipt.get("provider"), receipt.get("suite")
        if not check_ident(provider) or not check_ident(suite):
            raise BadEvidence("malformed provider or suite")
        key = (provider, suite)
        if key not in expected or key in observed:
            raise BadEvidence("unexpected or repeated observation")
        if receipt.get("source_digest") != plan["source_digest"] or receipt.get("release_id") != plan["release_id"]:
            raise BadEvidence("release or source mismatch")
        if not check_ident(receipt.get("run_id")) or receipt.get("status") not in ("success", "failure", "cancelled", "unknown"):
            raise BadEvidence("invalid run status")
        if "artifact_sha256" in receipt and not check_digest(receipt["artifact_sha256"]):
            raise BadEvidence("invalid artifact digest")
        if receipt.get("deploy_authorized") is True:
            raise BadEvidence("CI observation claims deployment authority")
        observed[key] = receipt
    missing = expected - observed.keys()
    failed = {k for k, v in observed.items() if v["status"] in ("failure", "cancelled")}
    unknown = {k for k, v in observed.items() if v["status"] == "unknown"}
    return {
        "schema": "mcpshka.cloud-fanin/v1",
        "release_id": plan["release_id"], "source_digest": plan["source_digest"],
        "trust": "UNTRUSTED", "deploy_authorized": False,
        "state": "failed" if failed else "hold" if missing or unknown else "observed_pass",
        "required": len(expected), "observed": len(observed),
        "missing": ["/".join(k) for k in sorted(missing)],
        "failed": ["/".join(k) for k in sorted(failed)],
        "unknown": ["/".join(k) for k in sorted(unknown)],
        "runs": [{"provider": p, "suite": s, "run_id": observed[p, s]["run_id"],
                  "status": observed[p, s]["status"],
                  **({"artifact_sha256": observed[p, s]["artifact_sha256"]}
                     if "artifact_sha256" in observed[p, s] else {})}
                 for p, s in sorted(observed)],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--plan", required=True)
    parser.add_argument("--receipts-dir", required=True)
    a = parser.parse_args()
    try:
        folder = Path(a.receipts_dir)
        if folder.is_symlink() or not folder.is_dir():
            raise BadEvidence("invalid receipts directory")
        paths = sorted(folder.iterdir())
        if len(paths) > 64:
            raise BadEvidence("too many observations")
        result = evaluate(read_json(a.plan), [read_json(p) for p in paths])
    except (BadEvidence, OSError) as e:
        print(json.dumps({"schema": "mcpshka.cloud-fanin/v1", "state": "hold",
                          "trust": "UNTRUSTED", "deploy_authorized": False,
                          "error": str(e)[:160]}))
        return 2
    print(json.dumps(result, sort_keys=True))
    return 0 if result["state"] == "observed_pass" else 1


if __name__ == "__main__":
    sys.exit(main())
