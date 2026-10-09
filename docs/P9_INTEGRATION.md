# P9 DIAG provider — integration contract

The isolated `internal/diagprovider` package is a fail-closed coordinator interface, not a DIAG implementation. It has no shell execution, router access, DNS/VPN/firewall changes, healing, or network mutation.

A DIAG backend must advertise protocol v1 and read-only support. The current DIAG implementation must be probed before an adapter is added: do not claim that a future P55 API exists. Investigations require explicit target, reason, risk, duration (at most 10 min), output (at most 1 MiB), CPU (at most 50%) and memory (at most 256 MiB). Returned reports are UNTRUSTED evidence with source, provenance and timestamp.

**Integration status:** `NewDurable` writes a bounded, atomic, mode-0600 intent ledger before dispatch, binds each idempotency key to a SHA-256 digest of the exact investigation scope, and preserves UNKNOWN across restart. Reuse of a key with changed scope is rejected before DIAG is contacted. Legacy unbound ledger entries remain UNKNOWN rather than being silently replayed; there is no automatic DIAG run reconciliation. The `New` constructor remains ephemeral and must not be used for production investigations.  A restart must reconcile run identity from a durable P7 jobs journal or DIAG's existing supported run identifier before retry; UNKNOWN must never launch a second investigation. An actual adapter, version compatibility matrix, cancellation verification, health wiring, timeout/disconnect canaries, DIAG resource enforcement, and trust-boundary review remain required.

P9 is not ROADMAP DONE. Main and production are not modified by this worktree.

Verified on H96: installed `diag help` exposes `status --json`, `capabilities --json`, `agent --json --budget-bytes`, and session commands. Actual `capabilities --json` schema is `diag.capabilities/v1alpha1`, **not** P9 protocol v1. The existing P9 backend contract must not be advertised as compatible until an explicit adapter translates and validates this real schema.
