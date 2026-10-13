# MCPshka 0.1.104 — R3 Codex task coordination foundation

Release source: R3 commit `30c152d7aa63929c1744142deaab0aacada83a93` plus the 0.1.104 version increment.
Status: CANDIDATE ONLY; full R3 and production enablement are NOT DONE.

## Scope and guarantees
- Durable SQLite task queue and CAS revisions with per-task model/reasoning intent, pinned worktree, ROADMAP digest and session identity.
- A task reservation is persisted before any possible dispatch. Independent claims protect the session and hashed worktree; repeated identities reconcile without a second dispatch.
- A lost response or partial two-claim record remains HOLD. No timeout-based takeover, false DONE, branch deletion, or unverified lease release.
- Queued model and reasoning can be reconfigured by CAS. A reserved or live turn cannot be silently reconfigured.
- Read-only Codex bridge retains existing queue and idle-turn behavior. Explicit model overrides are fail-closed pending verified live protocol/ownership acceptance.
- No Codex worker was started and no Codex runtime/model used for acceptance in this release.
- Face ID/passkey/Tailscale, broker installation, VPN, DNS, LANE, HA and other protected services remain outside scope.

## Acceptance and deferred gates
- Three independent model-configured tasks and restart/replay behavior in isolated SQLite fixtures; conflicts and reserved HOLD tested, no false DONE.
- Targeted Go/race, complete Go suite and go vet; offline Python bridge and Git diff review.
- Missing before production R3 DONE: trusted live model catalog, real per-task dispatch and worker receipt, owner-bound turn handoff and live switch verification, 3 real scoped tasks, failure recovery against real Codex, tests after integration, trusted broker/helper activation gate.
- Candidate build does not authorize self-deploy. Protected root broker changes require separate human approval.
- Pending Face ID iPhone/WebAuthn acceptance remains unrelated and must not be modified.

## Next safe action
Inspect live Git/jobs/leases and candidate/prod version, verify source provenance and build checksum, then finish isolated task dispatcher and authorized model/turn protocol. Keep production 0.1.103 and rollback 0.1.102 until all release gates permit a guarded deploy.
