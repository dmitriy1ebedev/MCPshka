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

## Production acceptance 0.1.64

Source: `0fb0961b2c8033ed21692fd3f388f129c19897fe`; build used `-trimpath -buildvcs=false -p 1`. Full tests `muzjvdfq-4`, vet `muzk0bqb-5`, build `muzk30x8-6` passed.

Guarded deployment `1791465362871-555c553c7077` succeeded at 2026-10-08T13:16:15Z. Installed SHA-256 `8a93c472416f7e02f8be629c4425fb48d861ea9ffdd8b97b365b8fdf18939821`, version 0.1.64. Rollback 0.1.63 SHA-256 `c67bfdb5c2b87a8ddaaf0acde911d6a7761badbc243915d9c22ea8a1b913b333`, executable verified. Health, ready, broker and tunnel active; DNS resolved api.openai.com and HTTPS completed with valid transport (HTTP 421).

Actual authenticated production MCP smoke on a separate owned fixture: `workflow-85ea7542f542a0f3cb4fd48c5e0dd63c` started with its managed lease, second writer rejected, exit 0, maintenance automatically released lease, exact retry returned same job without reacquisition. Fixture profile corrections preceded the successful run; rejected preparations started no jobs.

RootLedger health remains 0.3.a.10; zero RootLedger zombies, one pre-existing Codex zombie PID 3562230 under live parent 2459 remains HOLD. No parent restart or unrelated service changes. Manual/legacy leases require verifiable ownership or explicit token-bound administrative release; no expiry deletion. Main dirty README.md/error.log remain untouched.
