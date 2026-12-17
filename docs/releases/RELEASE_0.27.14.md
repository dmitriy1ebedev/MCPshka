# MCPshka 0.27.14

The release identity now comes from compiled Go source instead of the standalone root version file. A one-upgrade controller literal keeps existing 0.27.13 brokers compatible; the next version bump removes it automatically.

## MCP-355 — distributed CI acceptance

Recognize complete distributed CI evidence for external-only projects in OffBoxTest. Independently observe configured providers and verify the committed plan, source commit/tree, snapshot, plan hash, unique shard identities and full package coverage before accepting sealed test evidence. Partial, mismatched and failed observations do not pass. No local build or CI dispatch is triggered by the read-only check.

Regression: exact full pass, missing/duplicate shards, mismatched commit/tree/snapshot/plan/packages, failure, queued and missing evidence. Live Lane phase acceptance remains subject to its own checkpoint and all other gates.
