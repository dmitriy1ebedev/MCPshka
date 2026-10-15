# Signed release admission

`packaging/native/release-gate.py` provides a fixed, root-only bootstrap path for an explicitly human-authorized MCPshka release. It is not an MCP approval-grant endpoint, a WebAuthn identity, or cloud build attestation.

The release plan pins the candidate and currently installed SHA-256, both versions, the Git source tree and canonical source digest, authenticated CI run identity, the exact CI receipt bytes and reviewed deploy-helper bytes. Provider observations must be independently authenticated and checked before a trusted launcher supplies `--approved-plan-sha256`. A hash, CI receipt, hook or chat log is never authority by itself.

A root launcher, separately authorized by the human, must execute only reviewed, hash-pinned gate code. The unprivileged MCP service cannot sign or launch through this path. The gate seals an Ed25519-signed approval, public verification key, candidate, helper and CI receipt under a private root-owned directory. The ephemeral signing secret is removed. The signature authenticates the local root approval record and its exact plan; it does not prove an independent cloud signer or user biometric.

The plan directory is exclusive and stable by plan SHA. Repeating an accepted, failed or UNKNOWN launch cannot mint another approval for the same plan. A 10-minute approval expires to HOLD. The durable consumed marker is fsynced before launch; a lost launch response requires deployment-status reconciliation, never replay.

Only the sealed reviewed helper is started, through a bounded detached systemd unit. The helper receives both binary SHA pins, checks the installed hash under its deployment lock, and checks the root-staged candidate hash before executing it or replacing rollback. The sealed candidate copy is retained evidence; the existing helper stages from the fixed mutable inbox and rejects a changed SHA before execution. Inbox replacement can cause HOLD, never different-code execution. Existing MCP deployment's legacy six-argument helper interface remains compatible; the signed admission path always supplies both SHA pins.

The helper preserves current production as rollback, restarts only MCPshka and its tunnel as needed, verifies health/tunnel/DNS/HTTPS, and rolls back on failed local acceptance. Deployment acceptance still requires reconnect, independent native verification and rollback checks.

```text
python3 -I -S release-gate.py check-plan --plan PLAN.json
# Trusted root launcher only, after independent evidence and human authorization:
python3 -I -S release-gate.py approve-deploy --plan PLAN.json --ci-receipt CI.json --approved-plan-sha256 EXACT_PLAN_SHA256
```

No unattended root grant, persistent signing key, broker privilege expansion, installed helper replacement, or new network service is introduced. A future broker/API integration needs its own reviewed protected activation.
