# MCPshka 0.1.107 — Codex visibility and recovery

This release integrates existing Codex bridge work without starting a second executor.

- Bounded session reads preserve the newest activity after a long initial prompt.
- Command observations include status and safe command identity; arbitrary arguments remain withheld.
- Recovery correlates deterministic request IDs with queue and turn evidence, including linked continuations and bounded pagination.
- Missing queue evidence remains UNKNOWN. Approval/input waits remain owner-controlled. Token usage is never treated as account quota.
- Mutation before/after evidence retains submission identity after a lost reply.

The installed Python bridge must match the release source. A binary-only deployment cannot activate this API safely. Existing authorization gates remain required.

Testing: existing bridge regressions and additional negative boundary checks; targeted Go tests; full fixed-SHA RELEASE gate. Production acceptance and helper rollback receipts are recorded separately after guarded deployment.

Full durable dispatch, automatic owner-approved privileged execution, and cloud runner integration remain separate required work.
