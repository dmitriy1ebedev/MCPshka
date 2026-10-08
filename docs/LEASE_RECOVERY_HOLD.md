# Lease recovery: required evidence before activation

2026-10-08: production 0.1.62 provides tracked execution IDs, token-bound
heartbeats and SQLite compare-and-swap. It does not attest owner death.
Main and DIAG legacy leases report unverified owners and missing heartbeat.
Their age cannot authorize recovery. Execution ID is not an OS PID identity.

The recovery capability must use server-verified evidence, never accept
caller assertions that an owner is dead. Enrollment must bind owner session,
execution ID, host boot ID, PID and /proc start-time. Remote owners additionally
need authoritative session liveness; a disconnected transport is insufficient.

Bounded read-only recovery_probe must snapshot the exact lease fingerprint,
heartbeat and bounded owner/job journal; verify PID start-time and owner session;
reject inaccessible evidence, unknown/running owner jobs and active deployments.
Legacy leases without enrollment remain HOLD, requiring owner handoff or an
independently verified recovery procedure. Do not retroactively bind an old
lease to a convenient PID or use an empty jobs list as proof of owner death.

Recovery apply must reverify evidence under serialization and compare-and-swap
the entire previous lease into a new lease with a new secret token. Record a
durable sanitized recovery journal. A concurrent heartbeat, release, new job
or PID reuse invalidates the probe; failed CAS changes nothing. Do not delete
rows manually, infer death from timeout, or weaken broker/auth policy.

Required regression gates: live owner; PID reuse; boot change; inaccessible
/proc; remote owner unknown; running/UNKNOWN job; deployment active; heartbeat
race; CAS conflict; restart before/after apply; duplicate idempotency request;
legacy untracked lease. Activation is HOLD until this enrollment/verifier path
is implemented and tested. No recovery mutation was attempted in this audit.
