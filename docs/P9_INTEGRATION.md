# P9 DIAG provider — integration contract

The isolated `internal/diagprovider` package is a fail-closed coordinator interface, not a DIAG implementation. It has no shell execution, router access, DNS/VPN/firewall changes, healing, or network mutation.

A DIAG backend must advertise protocol v1 and read-only support. The current DIAG implementation must be probed before an adapter is added: do not claim that a future P55 API exists. Investigations require explicit target, reason, risk, duration (at most 10 min), output (at most 1 MiB), CPU (at most 50%) and memory (at most 256 MiB). Returned reports are UNTRUSTED evidence with source, provenance and timestamp.

**Integration blockers:** The in-memory idempotency map is not durable. A restart must reconcile run identity from a durable P7 jobs journal or DIAG's existing supported run identifier before retry; UNKNOWN must never launch a second investigation. An actual adapter, version compatibility matrix, cancellation verification, health wiring, timeout/disconnect canaries, DIAG resource enforcement, and trust-boundary review remain required.

P9 is not ROADMAP DONE. Main and production are not modified by this worktree.
