# Autonomy recovery evidence — 2026-10-08

## RootLedger production acceptance

Pinned root-only helper SHA-256: `119506b6a2c8065c9431906986e45ee2ebbe8b70bed3b800a2c236bc161c73ac`.
Actual isolated Docker orphan/reap smoke operation `2026100800000063` succeeded.
Apply operation `2026100800000064` succeeded: original 42 zombies under PID 3856 disappeared; replacement application PID 26187 has zero zombies. HTTP `/api/health` on port 8766 reports healthy version 0.3.a.10. Same pinned image was preserved; rollback proof is available in root-only `/var/lib/mcpshka-rootledger-reap/2026100800000064`.
Persistent VPN compose now uses `init: true` and direct exec healthcheck. No neighboring container was recreated by the operation.
One pre-existing Codex zombie PID 3562230 remains under live parent 2459; no signal/restart was applied to active Codex sessions.

## Explicit administrative lease revocation

The user explicitly authorized revocation of exactly these blocking leases:
- `/root/repos/mcpshka` — `chatgpt-tier1-p5-inspect-20261008-0918`.
- `/root/repos/diag` — `diag-tier1-p01-20261008-0853`.
- `/root/repos/mcpshka/bin/p7-lease-freshness-wt` — `chatgpt-tier1-p7-freshness-20261008-1024`.

No active jobs/deployments were observed immediately before revocation. Root administration used each current secret holder token through the existing token-bound, CAS-backed `project_lease_release`; there were no SQL writes/deletions and no age-based takeover. All three subsequent MCP status checks report `held: false`. Other leases/worktrees and unknown main README.md/error.log were preserved. This explicit administrative decision does not prove old owner sessions dead and does not implement automatic legacy recovery.

## Release scope

The prepared 0.1.63 source retains uncertain execution outcomes as UNKNOWN, verifies process identity before releasing resource reservations, exposes bounded recovery via existing exec_start, and rejects stale cached lease acquisition receipts after release/replacement. RootLedger operation capability remains pinned and authenticated through the existing PID-bound broker.
Production remains 0.1.62 until a separately recorded guarded deployment and acceptance; a commit/candidate is not DONE.
