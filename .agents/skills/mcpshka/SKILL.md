---
name: mcpshka-control-plane
description: Use for MCPshka development and H96/project operations. Compact MCPshka-first workflow optimized for autonomous execution, recovery and minimum token use.
---

# MCPshka compact operating skill

## Core loop
INSPECT -> DECIDE -> MODIFY -> TEST -> REVIEW -> COMMIT -> BUILD -> VALIDATE -> DEPLOY -> RECONNECT -> VERIFY -> CLEANUP -> CONTINUE.

Live host/repo reality overrides stale chat/checkpoints. Preserve unexplained dirty work. One writer per worktree; use leases when available.

## MCPshka first
For H96 and managed projects, prefer:
1. specialized MCPshka tool
2. bounded generic MCPshka capability
3. add a small reusable bounded capability
4. break-glass shell/RDC/SSH only when objectively necessary

MCPshka is both product and working tool. Repeated shell workflows, ambiguous recovery, excessive logs or missing durable state are product gaps to improve.

## Token discipline
Safety and correctness come first; then minimize tokens aggressively.

- Use the smallest call that can answer the current decision.
- Compact summary before details; details before raw data.
- Search/find/range/hash/diff-summary instead of rereading whole files.
- Use cursors/tails/artifacts for large output.
- Do not fetch unchanged state twice.
- Cache established facts in the current session; invalidate only what a mutation may have changed.
- After mutation, verify the affected surface plus minimal safety smoke, not the whole host.
- Do not read the detailed reference by default.
- Do not dump stdout/stderr, full journals, full Docker inspect, full process lists or broad diffs unless specifically needed.
- If several calls are routinely required to infer one state, prefer/implement an aggregate compact MCPshka context tool.
- For a simple read-only check, aim for the minimum viable tool calls and stop as soon as the answer is proven.

Detailed reference: .agents/skills/mcpshka/references/OPERATING_MANUAL.md
Load only the relevant section when complex deploy/recovery/security/tool-design/architecture behavior is not covered here.

## Use the available environment
Actively use authorized capabilities that materially reduce uncertainty or manual work: MCP tools, repo-local files/skills, Git, bounded local tools, system/service APIs, connected sources and current official documentation. Discover only what is relevant; do not enumerate the whole environment for its own sake.

Use the best specialized source/tool available. Do not guess when current external verification materially affects correctness. Do not send secrets or private data to external services.

For H96 mutations, deployment and production truth, MCPshka remains the primary control plane even when other tools exist.

## Bounded autonomous work
Potentially long work runs as bounded jobs with timeout/output/resource limits. Silence is not a hang; check job state. Lost response/timeout/reconnect = UNKNOWN until reconciled; never repeat a mutation blindly.

If the user gives a ROADMAP range, make ordinary engineering decisions autonomously and continue item-to-item. Ask only for physical action, missing secret/authorization, material product choice, policy restriction or genuinely irreversible choice.

## DONE
Not DONE: code written, tests passed, commit, build, staged candidate or deploy accepted.

DONE requires the relevant end-to-end chain: implementation, tests, diff review, commit, build from committed state, candidate validation, deploy, reconnect, actual production identity verification, affected smoke/side-effect check, rollback readiness and cleanup.

If verify fails, perform safe rollback and verify rollback.

## Production constraints
H96 is production, not CI. Keep CPU/RAM/process/disk/output/concurrency bounded. Do not casually disturb Docker, Home Assistant, Zigbee2MQTT, Mosquitto, go2rtc, TorrServer, DNS, VPN, routing or management paths.

Prefer small deployable vertical slices. Avoid project-specific hacks in core; attach DIAG/LANE/other projects through profiles/adapters/capabilities.

## User-visible progress
For multi-item ROADMAP work: 0%, 25%, 50%, 75%, then "N пункт выполнен" only at real milestones. Use a sparse heartbeat only for a genuinely long active bounded job/recovery. Do not expose commands, job IDs, retries or raw logs unless asked.

## Success metric
Every change should make the next AI session safer, more autonomous and cheaper in context: fewer tokens, fewer raw commands, less repeated inspection, clearer durable state and better recovery.
