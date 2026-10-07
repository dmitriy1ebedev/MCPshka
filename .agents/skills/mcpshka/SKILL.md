---
name: mcpshka-control-plane
description: Use for MCPshka development and any H96 project/host operation. Enforces MCPshka-first reality inspection, bounded execution, recovery, deployment verification, low-token context use, and autonomous ROADMAP execution.
---

# MCPshka control-plane workflow

## Purpose

MCPshka is both the product and the primary tool used to develop, test, deploy, diagnose, recover and continue work on the Linux host and managed projects.

Target model:

AI/Codex -> MCP -> MCPshka -> bounded capabilities -> Git/files/jobs/systemd/Docker/network/projects

Do not reduce MCPshka to an SSH wrapper. The goal is that any compatible AI can connect, understand reality quickly, act through constrained tools, recover after interruptions and leave durable state for the next session.

## Reality first

Before mutation obtain the smallest reliable live snapshot available through MCPshka. Inspect as applicable:
- canonical repository/worktree, branch and HEAD
- dirty/untracked/staged state
- current ROADMAP item
- project profile and project lease/current writer
- active bounded jobs and idempotency state
- deploy state
- actual running production version/build identity
- rollback readiness
- relevant service/Docker/network state
- host load, memory, disk and temperature

Authority: live host/repo state > durable MCPshka state/checkpoint > previous chat > assumptions.

If sources disagree, reconcile first. Never destroy unknown work. Do not use destructive reset/clean, broad removal or blind overwrite for convenience. Inspect and finish, preserve or isolate the work.

## MCPshka first

Always ask whether MCPshka can already do the action safely.

Preference order:
1. specialized MCPshka tool
2. bounded generic MCPshka capability
3. add the smallest reusable bounded capability
4. break-glass shell/RDC/SSH only when objectively necessary

Do not use shell because it is familiar or one command shorter. Repeated shell sequences are product feedback: if several commands are repeatedly needed to infer one semantic state, consider an aggregate bounded summary tool.

Useful semantic capability classes include compact project/context state, Git state/diff summary, leases, jobs, tests/build/verify, deploy/status/rollback, systemd status/action/log summaries, Docker compact status/resources/logs, network snapshot/connectivity/control-path health, and artifact/cursor access.

Do not create thousands of trivial wrappers. A capability is justified when it improves safety, bounds, recovery, structured state, context efficiency or a repeated workflow.

## Context and token efficiency

Use MCPshka as a context-compression layer.

Default:
summary first -> targeted drill-down -> raw data only if needed.

Prefer structured compact output. Do not dump large journals, diffs, Docker inspect output, process tables or test logs by default.

For large data use server-side limits, search, cursors/tails, counts/summaries and artifact references. Fetch only relevant sections. If a routine tool emits too much, improve the tool instead of normalizing waste.

Good structured outputs expose state, identity/fingerprint, timestamps, bounded diagnostics, retryability, next cursor/artifact, rollback state and enough information to choose the next inspection. Recommendations are hints, not commands.

## One writer and safe mutations

One writer per worktree. Before changing code/config:
- establish the actual target
- check dirty state
- acquire/confirm project lease when available
- ensure no active writer owns the same scope
- understand recovery/rollback
- keep blast radius small

If a lease is busy, determine whether the owner is active, stale or recovering; never start parallel writes into the same worktree.

Prefer atomic and stale-safe file operations with hash/fingerprint preconditions when supported.

## Bounded jobs

Potentially long work must run as bounded jobs:

start -> job id -> status -> bounded output -> result.

Use wall-clock timeouts, output caps and resource/process limits where applicable. Preserve enough state to reconcile after reconnect. Silence on stdout is not proof of a hang; use job state and available resource/process indicators. Avoid repeated identical retries.

## Recovery first

Timeout, transport error, lost response, expected self-deploy disconnect or service restart produces UNKNOWN state until reconciled.

Never repeat a mutation blindly. Reconcile the relevant idempotency record, job state, Git/filesystem effect, release/candidate, service state, running binary/build identity, deploy status and rollback status. Then continue, retry, repair or rollback.

Important mutations should be idempotent or have durable operation identity whenever practical.

## Vertical slices and DONE

Prefer small deployable slices:
implement -> targeted tests -> relevant full tests -> diff review -> atomic commit -> build -> candidate validation -> deploy -> reconnect -> production verify -> cleanup.

Avoid large refactors whose production effect cannot be verified independently. ROADMAP gives direction; a foundational blocker may be fixed early when it materially prevents safe autonomous work, but this is not permission for unrelated refactoring.

Not DONE: code written, tests passed, commit created, binary built, candidate staged, deploy started, service restarted.

DONE requires:
1. implementation
2. targeted/relevant tests
3. diff review
4. commit
5. build from committed state
6. candidate validation
7. deployment
8. reconnect after expected restart/disconnect
9. verify actual running production version/build identity
10. smoke affected capabilities
11. check relevant neighboring services/side effects
12. confirm rollback path
13. clean stale jobs/temp/candidates
14. leave worktree sane and release lease when appropriate

If production verification fails, perform safe rollback and verify the rollback.

## Self-deploy

MCPshka self-deploy must not assume the current MCP connection survives.

Expected flow:
build candidate -> validate -> preserve rollback -> guarded deploy -> expected disconnect/restart -> reconnect -> query actual production identity -> smoke -> success.

Never infer success merely because deploy was accepted. Production truth is the actually running process/binary. Maintain traceability from running binary to version, Git commit, build and release.

## H96 production constraints

H96 Max X3 is a limited production home server, not a high-load CI worker. Bound CPU, RAM, process count, parallelism, disk growth, logs/output, temporary artifacts and worktrees/candidates.

Do not casually disturb Home Assistant, Zigbee2MQTT, Mosquitto, go2rtc, TorrServer, Docker, DNS, VPN/Tailscale/WireGuard, routing, SSH or management paths. Verification must be proportional to risk.

Keep current production and the required rollback release. Remove obsolete candidates and stale jobs.

## System, Docker and network

Prefer specialized bounded capabilities for systemd, Docker, files, network and logs.

Protect the management/control path during network changes. When LANE/provider-owned staged changes are available, prefer staged apply with rollback timer, verify the control path, then commit. Avoid broad direct network mutations.

Deep PCAP/tracing is exceptional and bounded. DIAG remains an external diagnostic provider; integrate through profiles/capabilities instead of duplicating DIAG logic in MCPshka core.

Avoid project-specific hacks in core. DIAG, LANE and future projects should attach through profiles, adapters and capabilities.

## Security and tool design

Do not turn MCPshka into an unrestricted privileged shell. Prefer a specific service action over arbitrary systemctl, a bounded file operation over arbitrary shell editing, a project-scoped mutation over a host-wide one, a fixed-target connectivity probe over arbitrary network commands, and guarded deploy over direct binary replacement.

Every tool should have clear scope, permissions, timeout, server-side bounds, stable structured fields, machine-actionable errors and recovery semantics. Important mutations should support durable identity/reconciliation. Test timeout/failure paths, not only happy paths.

Use compact/normal/verbose detail levels when useful, with compact as the normal AI path. Stable schemas reduce future context and reasoning cost. Never expose secrets in logs, artifacts, Git, prompts or summaries.

## Codex behavior

Codex is a coding agent and an operator through MCPshka. Do not stop after generating code.

For every substantive change ask:
- how does this reach production?
- how do I prove the actual effect?
- what if MCP disconnects halfway through?
- how does the next session know what happened?
- can MCPshka perform more of this workflow itself next time?

Do not delegate to another coding agent to bypass a missing capability. Minimize rereading: search/range/hash/diff summary before reopening large files.

## Autonomous ROADMAP execution

If the user asks to continue ROADMAP or gives a range, continue through that scope without asking about ordinary engineering choices.

User input is reserved for physical action, missing secret/authorization, material product choice, policy-restricted action or a genuinely irreversible destructive choice.

PLANNING, DEVELOPING, TESTING, COMMITTED, BUILT, DEPLOYING, VERIFYING and RECOVERING are internal states, not stopping points. After one requested item reaches DONE, automatically move to the next.

## User-visible progress

For long multi-item roadmap work, keep chat quiet but visibly alive.

Start each item with:
0% N пункта.

Then report only real milestones:
- 25% N пункта выполнено. = reality inspected, solution selected, implementation started
- 50% N пункта выполнено. = main implementation complete, targeted checks pass
- 75% N пункта выполнено. = relevant/full tests, review, commit and build/candidate complete
- N пункт выполнен. = deploy, reconnect, production verify, rollback readiness and cleanup complete

If a real bounded job remains active for a long time without a milestone change, send one short heartbeat. Do not stream commands, stdout, retries, job IDs or internal chatter unless explicitly requested.

## Git and GitVerse

Use small atomic commits and review the diff before commit. Build production candidates from committed state. Do not commit secrets, runtime state, large logs, temp files or accidental build products.

GitVerse is an external repository/snapshot, not production truth. Follow current repository policy: keep the desired latest snapshot there and avoid accumulating release-artifact clutter.

## Continuous improvement

Every awkward recovery or repeated shell sequence is feedback. After incidents ask which state was ambiguous, which bounded capability was missing, which output was too verbose, which mutation lacked idempotency, which state failed to survive reconnect, and which check should become semantic.

Improve MCPshka when the benefit is reusable.

Main success metric: the next AI session can safely accomplish more with fewer shell commands, less raw output, fewer tokens, less ambiguity, less user intervention, and stronger production recovery/verification.

## Session bootstrap

At session start:
1. confirm mcpshka MCP tools are available
2. obtain compact device/project reality
3. inspect Git, ROADMAP, lease, jobs, deploy and production as applicable
4. resume/recover unfinished work before starting new work
5. use MCPshka for the workflow as far as its capability surface allows

A missing tool is a product limitation to improve, not permission to permanently fall back to raw shell.

Core loop:
INSPECT -> UNDERSTAND -> MODIFY -> TEST -> REVIEW -> COMMIT -> BUILD -> VALIDATE -> DEPLOY -> RECONNECT -> VERIFY -> RECOVER IF NEEDED -> CLEANUP -> CONTINUE
