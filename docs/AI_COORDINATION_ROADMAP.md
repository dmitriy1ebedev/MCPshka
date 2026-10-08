# Multi-AI parallel development — ROADMAP extension (2026-10-08)

This is a tracked, isolated proposal for inclusion in the canonical operator ROADMAP
after its current writer (Codex) releases the project lease. Do not overwrite the
canonical ROADMAP.md while the Codex P4 worktree is dirty.

## Tier 1 / P7 — smallest useful slice

- [ ] Read-only ROADMAP inventory: bounded parsing, SHA-256 pin, next-unfinished
  *candidate* and exact acceptance evidence; no self-marked DONE and no inferred authority.
- [ ] Durable task claim ledger (SQLite): task id, pinned roadmap/repo revision, scope,
  owner/provider, worktree, lease deadline, resource budget, progress, checkpoint,
  completion evidence and review outcome.
- [ ] Single writer **per worktree** and a separate exclusive deploy lease.
  Two agents may read freely and work in distinct trees; never modify another's
  dirty work or protected core. Workspace creation must be explicit and bounded.
- [ ] Reconcile lease expiry / Codex quota exhaustion / session disappearance by
  inspecting Git, job, session, deploy and installed-version reality. UNKNOWN is
  never treated as failure or justification for replay.
- [ ] Deterministic, read-only status and conflict detection before selecting a
  task. No auto-push, merge, rollback or deployment without correct authority.
- [ ] T1 acceptance: 2 independent worktrees produce non-overlapping commits;
  deliberately conflicting edits produce HOLD; production deployment has one
  owner and another AI remains read-only. Neither session loses its work.

## Tier 3 / P26 — AI Task Coordinator

- [ ] Provider-neutral identity and handoff for ChatGPT, Codex, GigaChat and
  other supported models: explicit roles, capabilities, budgets and revocation.
- [ ] Shared durable task graph with dependencies, priority, lease renewal,
  fairness, quota/availability observation, work stealing only on explicit
  release or verified expiry, and append-only evidence.
- [ ] Task assignment by capabilities and cost estimates; no launch of extra
  workers when an existing owner is active. Respect provider token budget.
- [ ] Human-specified scope and trust boundaries survive context handoff.
  Model-produced plans/logs remain UNTRUSTED; all mutations require policy gates.
- [ ] Independent review, tested merge, acceptance gate and single serialized
  production release. Consensus of AI models cannot replace deterministic tests.
- [ ] Acceptance: crash/timeout/quota exhaustion during parallel work →
  durable checkpoint → safe handoff → no double writer, no duplicate mutation,
  verified release or HOLD with explanatory report.

## Tier 3 / P29 — autonomous long run

- [ ] Approved Tier scope and stopping boundary, periodic progress checkpoints,
  provider fallback, quota-aware scheduling, handoff, explicit cancellation,
  final report. Running without an AI never adds discretionary goals.

## Live session separation

Codex is the owner of P4 and its canonical production release work.
ChatGPT starts on an independent P7 read-only vertical slice in a separate
Git worktree/branch. Merge only after lease and current changes are reconciled;
run tests after merging. No unattended force-push or speculative deploy.
