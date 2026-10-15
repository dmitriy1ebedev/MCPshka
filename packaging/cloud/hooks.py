#!/usr/bin/env python3
"""Read-only lifecycle hook hints; these never launch, approve or deploy."""
import argparse
import json
import re

NEXT = {
    "candidate.created": "publish_pinned_source_after_review",
    "ci.changed": "probe_run_against_authenticated_provider",
    "agent.task.changed": "probe_cloud_agent_task_and_verify_pr_source_identity",
    "agent.handoff.ready": "reconcile_writer_lease_review_and_independent_ci",
    "gates.observed": "verify_independent_attestation_and_artifact_provenance",
    "deploy.completed": "verify_production_hash_smoke_and_rollback",
}

def main():
    p = argparse.ArgumentParser()
    p.add_argument("--event", choices=sorted(NEXT), required=True)
    p.add_argument("--release-id", required=True)
    a = p.parse_args()
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._:-]{0,127}", a.release_id):
        p.error("invalid release ID")
    print(json.dumps({"schema": "mcpshka.cloud-hook/v1",
        "release_id": a.release_id, "event": a.event,
        "next_hint": NEXT[a.event], "effect": "none",
        "trust": "UNTRUSTED", "deploy_authorized": False}, sort_keys=True))

if __name__ == "__main__":
    main()
