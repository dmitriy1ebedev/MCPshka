# MCPshka code audit — 2026-10-15

## Scope and evidence

Inspected the current isolated cloud-task-journal HEAD, the working ROADMAP, Go
module/dependencies, large module boundaries, source-identity algorithm, local
tests, GitHub release PR topology and current production verification. This is
a **targeted maintainability and resource audit**, not a claim that every
function has undergone line-by-line security review.

| Observed characteristic | Value / judgement |
|---|---|
| Tracked files | 475 |
| Production Go source | 163 files, 36,736 lines |
| Go test files | 175 |
| Go language baseline | 1.26.0 |
| Largest source files | `internal/mcpserver/server.go` 2,551 lines; `internal/jobs/jobs.go` 1,428 lines |
| Durable orchestration | SQLite WAL, idempotency, worktree/lease and recovery contracts |
| Cloud worker safety | Observations UNTRUSTED; not admission/deployment authority |
| Production | 0.1.109 at audit; rollback 0.1.108; primary tunnel verified |
| Git integration debt | GitHub main behind local production; PRs #4/#7/#8 stacked, #5/#6 independent; local main dirty |

## Conclusions

The control-plane architecture is intentionally decomposed by domain with
explicit trust boundaries, bounded work, staged operations and acceptance.
The code is **functional and reasonably modern**, but cannot be certified
fully optimized or release-ready from file counts or targeted tests alone.

1. **High maintenance concentration:** `mcpserver/server.go` mixes tool
   registration and runtime setup (2.5k lines); `jobs/jobs.go` combines
   significant lifecycle logic (1.4k lines). Future refactors should separate
   registration by subsystem using behavior-preserving tests and exact
   contracts, not simultaneously change protected authorization.
2. **Source identity resource use:** the Git archive SHA path previously read
   each allowed file whole into memory (up to 16 MiB). It now hashes
   in <=64 KiB slices, rejecting truncated streams and oversize entries.
   Algorithm, source scope, schema and resulting SHA-256 are unchanged.
   Interrupted archive iteration now reaps its subprocess.
3. **Distributed integration is unfinished:** GitHub full CI is working;
   GitVerse write/Mos.Hub API and Codex Cloud/Copilot user-token dispatch
   remain external BLOCKED. Successful AI task status is not release approval.
4. **Do not merge everything blindly:** PR #6 includes privileged root/WebAuthn
   core changes. Require protected-core human activation approval and
   independent security/release review. GitHub main and H96 production differ;
   reconcile exact source trees and outstanding dirty main changes, do not
   force-push or silently discard work.
5. **Test cost discipline:** run cheap unit/contract checks locally, full Go
   RELEASE and Linux ARM64 CGO builds remotely. Distinguish compiling from
   executing a real H96 smoke test. Pin all results to the same source tree
   and binary hash; no test pass alone can authorize guarded deploy.

## Changes accepted in this audit slice

- `packaging/cloud/source_digest.py`: incremental SHA-256 with a 64 KiB bound
  and child process cleanup after early rejection.
- `packaging/cloud/test_source_digest.py`: independent large-file SHA
  reference, bounded-read and truncation tests.
- Cloud Python suite: 20/20 PASS after modification.
- Pending: full remote RELEASE on the exact published commit, protected branch
  review and production acceptance. Do **not** mark ROADMAP DONE for this slice
  without those results.

## Integration order for Codex

1. Reconcile live Codex sessions, leases, jobs, main dirty paths and true
   production/rollback version before any mutation.
2. Inventory **all** project worktrees and GitHub PRs (#4 cloud CI, #5 Tier1 P8,
   #6 0.1.110 protected release, #7 cloud agent, #8 durable journal, plus this
   audit branch), GitVerse snapshot and other branches; capture immutable trees.
3. Integrate independent reviewed changes in dependency order, preserving
   source identity and the single-writer lease. Resolve GitVerse and Mos.Hub
   availability honestly (do not invent green gates).
4. Full remote RELEASE, real ARM64 CGO candidate and provenance verification,
   guarded deploy only if the existing security policy allows it.
5. Protected core requires separate explicit human activation approval. When
   blocked, leave reviewed candidate and durable checkpoint rather than
   bypassing admission. Always verify production hash/tunnel, smoke, rollback,
   cleanup and ROADMAP acceptance before reporting DONE.
