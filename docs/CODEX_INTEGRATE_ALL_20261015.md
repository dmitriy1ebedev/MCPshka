# MCPshka — full Codex handoff: reconcile ALL work, integrate, release safely

Date: 2026-10-15. Task from product owner: **take over all outstanding work left by Codex; recover and integrate all relevant commits, cloud technologies, MCP tools, skills/hooks, automation, and remaining ROADMAP tasks into coherent main, then build and guarded-deploy an approved release.** This is a durable task handoff, not a confirmation that delivery succeeded.

## First: reconcile the previous attempted dispatch (MANDATORY)

Codex session ID: `01a13ea2-027e-7903-a86f-92b25be02256` (a second session `01a13d9a-e8a5-73c2-9bd5-aa780d6ef3af` may relate). Both were observed as `notLoaded`. Last `codex_task_submit` used idempotency key `mcpshka-20261015-merge-everything-main-guarded-deploy-audit-cfe8d35e-v1`; `mutation_probe` returned `UNKNOWN/PENDING`, `retry_allowed=false`; the read-only queue showed zero jobs. This is **NOT** evidence that submission completed, failed, or was lost. Reconcile the original receipt/session/queue first; do not resubmit with a new key or assume the task is running. If session is not loaded and authority to start is not available, preserve this document as pending handoff and continue safe independent work.

## Scope discovery (do NOT restrict to PR list)

Inspect actual ROADMAP, all local Git branches, worktrees, stash, untracked/dirty files, Git log and reflog, remotes, GitHub branches/PRs, GitVerse mirror/snapshot, release artifacts, Codex session history and checkpoints. Determine the *actual* unfinished task from its original instructions where available. List every not-yet-integrated commit/worktree, compare base and tip trees, find overlapping edits/duplicate changes, and capture immutable source hashes. Treat unknown Codex execution steps as UNKNOWN until independently verified. Preserve all foreign leases and dirty changes; never discard them to make the repository look clean.

Known work as of handoff (only a starting inventory; enumerate the rest):
- GitHub PR #4, distributed cloud CI/fan-in and remote Linux ARM64 CGO build.
- GitHub PR #7, Codex Cloud / Copilot Cloud Agent read-only task status, hook hints, new skill (stacked on #4).
- GitHub PR #8, durable SQLite WAL cloud task journal and read-only tools (stacked on #7). Remote PR #8 minimally backports `statestore.PutIfAbsentBounded` due to old GitHub main.
- GitHub PR #5, independent Tier 1 P8 fail-closed Health Layer rollup.
- GitHub PR #6, 0.1.109/0.1.110 WebAuthn, root broker and mutation receipt changes; protected authorization scope.
- Local `audit/source-digest-stream-20261015`, commit `cfe8d35ef28b5251d9b3c685068961ad61c94355`: 64-KiB buffered source-digest hashing, child-process cleanup and audit report, 20 Python cloud tests passed. Do not lose it even if the branch cannot be pushed.
- Local `release110-20261015`, `cloud-fanin-20261015`, `cloud-agents-20261015`, `cloud-task-journal-20261015`, `t1-p8-rollup-20261015`, `r3-dispatch-recovery-20261015`, `r3-intents-20261013`, `r3-readonly`, `release-tests-20261014`, and ANY other worktrees/branches discovered. Examine independent commits not yet represented by PR.
- Local main last observed `3c8dd64acb739b6ca56bf41f50bdbc4a0a2cdbc2` with two **foreign dirty changes** `internal/mcpserver/contracts.go` and `internal/mcpserver/idempotency_unknown_test.go`; remote GitHub main was behind local production. Both facts require fresh verification.

## Required project capabilities/unfinished acceptance

Finish durable workflow executor, queue/admission/recovery, Codex session/task handoff, idempotent dispatch and safe resume, AI-to-AI coordination, independent remote gates and ARM64 builds, GitHub/GitVerse/Mos.Hub adapters where authorized, Codex Cloud and Copilot Cloud Agent connections where provider permissions/entitlements exist, hooks/skills/MCP tools, authentic provenance/signatures, approval gate and guarded artifact deployment. Cover Tier 1 ROADMAP priorities before opportunistic scope. Avoid claiming cloud provider access or successful AI dispatch from static configuration or untrusted receipts. Record missing rights/quota/runner/API as external BLOCKED and proceed to independent safe tasks.

## Execute continuously to actual acceptance

1. Inspect/reconcile exact current repo, version, Git branches/history, ROADMAP/checkpoints, active bounded jobs, writer leases, Codex sessions, deploy state, backups and rollback. Never repeat unknown mutations.
2. Select available safe single-writer worktree. Inventory all changes, deduplicate conflicting implementations, resolve upstream-old-vs-local-new source drift (including state-store), review security and build unified integration branch from pinned source trees. Do NOT blindly merge or force-push. Preserve proof of every covered commit or explicit rejected/deferred reason.
3. Targeted tests, full remote RELEASE, race/fuzz where feasible and justified, security review, Go ARM64 CGO candidate. Verify *exact same source tree*, binary SHA-256 and provenance across gates; cloud AI completion and CI PASS alone never authorize deploy. Repair failures and repeat required acceptance. Review and create clean, auditable commits.
4. Integrate reviewed authorized changes in dependency order (#4 → #7 → #8, #5 independently, protected #6 separately, audit and other worktrees after review). Avoid racing a foreign writer or overwriting dirty main.
5. Apply existing security policy and approval checks. 0.1.110 root/WebAuthn/updater/rescue/policy changes are **PROTECTED CORE** and require separate authorized human approval before production activation; user desire for an overall merge/deploy does not bypass that gate. For risky networking, verify independently usable OOB paths; LANE owns network, DIAG owns diagnostics. Guard MCP tunnel, DNS, VPN, Docker, HA, MQTT, Zigbee2MQTT. Keep a known-good rollback/reconnect plan. If approval missing, retain safe integrable code and precise BLOCKED checkpoint; do not deploy protected changes.
6. On permitted release: build and verify signed/hash-pinned ARM64 binary, guarded deploy, reconnect, independently confirm production version/hash, full smoke, rollback readiness/hash, cleanup, checkpoint and ROADMAP update. Deploy is not done until all pass. On external BLOCKED, move to next independent safe ROADMAP item, do not claim global DONE.
7. Keep the product owner informed at material progress. Do not stop merely on jobs, commits, tests, build or PR. Ask only for genuine new credentials, protected activation approval, physical intervention or material product choices.

## Completion report

Return: full branch/commit inventory and disposition for EACH source; review/test receipts; exact merged main SHA; cloud gates and ARM64 binary provenance; production version+hash, smoke and rollback evidence; remaining blockers; final ROADMAP/checkpoint state. If missing required security authority, be explicit that deployment is BLOCKED rather than DONE.

This file is a durable **handoff artifact**, not proof that Codex received or executed it.
