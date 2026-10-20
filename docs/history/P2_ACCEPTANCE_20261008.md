# P2 production acceptance — 2026-10-08

P2 is DONE. Source commit: `880b71a4e5f4e510625c93a926f72e469b417b14` (contains the P2 integration commit `2d9715b`).

Live inspection found production 0.1.a.52, rollback 0.1.a.51, five later source commits and an unrelated README edit. The user explicitly selected continuation from current HEAD instead of downgrading to 0.1.a.50. The README edit was preserved and excluded from the committed-source build. No active jobs or leases existed at inspection; this session acquired a single-writer lease.

## Build and tests

- Bounded MCPshka `go test ./...` and `go vet -p 1 ./...`: exit 0.
- All 77 Go/dependency source files matched an isolated `git archive HEAD` snapshot.
- Built that snapshot using `go build -p 1 -trimpath -buildvcs=false`.
- Candidate and installed version: 0.1.a.54.
- Candidate and installed SHA-256: `e504ccb15994be2499432d63f049c221b8013951e1732c2dd22b611ba0ec1ca2`.
- Unprivileged isolated MCP smoke, repeated with the installed binary: read-only SAFE; sole tunnel FORBIDDEN; unanswered approval after TTL HOLD; destructive exec rejected; target unchanged; zero new jobs.

## Guarded deployment and production verification

Deployment `1791426790536-0c0ef09daab1` reached `succeeded` at 2026-10-08T02:33:23Z through the normal deploy-self helper. No broker/auth/NoNewPrivileges changes were made.

Installed version/hash matched the committed-source candidate. MCP and tunnel services active; healthz HTTP 200 with version 0.1.a.54; tunnel readyz HTTP 200, body ready; DNS and outbound HTTPS passed. The tunnel initialized a new MCP session. One connector read returned HTTP 504; runtime state was reconciled without repeating deployment, and a subsequent real connector MCP call succeeded.

Rollback is the prior production 0.1.a.52, SHA-256 `b30a47da4e83c85c754d19cd6b80bff33364fe3413a248bf2f224ffffaa5fded`, matching its candidate. It is executable and version-validated. No production rollback was needed. All 11 previously running containers remained present and none became unhealthy or restarting. NoNewPrivileges remained yes.

The generic verifier reports `ok=false` solely for the pre-existing workspace issue: root Git ownership checking, or the preserved README edit when run as the repository owner. Every runtime check passes. Acceptance uses the clean committed-source snapshot and verified installed hash; it does not treat unrelated user documentation as a production regression.

P0 VPS acceptance remains deferred. P3 is the next unfinished phase.
