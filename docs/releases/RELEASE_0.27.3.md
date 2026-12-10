# MCPshka 0.27.3

Fixes from the 07.12 audit of Claude on the Apple Health Shortcuts task:
the places where an agent lost tries or could stop.

- **project_context** returns `linked_worktrees`: other worktrees of the
  repository with commits that this HEAD lacks, newest first, and a next
  action to continue there (A-1). On 07.12 it showed main at V81 while
  V82/V83 lived in worktrees.
- **tool_resolve**: a lexical (word) match no longer carries «Make this call
  now»; the note asks to check that the tool fits the goal.
- **capabilities_bootstrap**: a blocker outside the work tools (fs, exec,
  job, project, git, code, tool) and missing evidence no longer send the
  agent to capability_selftest; the next step is project_context.
- **memory_recall** accepts `query` as `text`.
- **job_wait** explains a silent job (`waiting`: queue place, ahead, what
  runs now, external runner, quiet process). **job_wait** and
  **project_test** mark exit 0 with skipped tests as
  `test_verdict=PASS_WITH_SKIPS` with the `skipped` count.
- **fs_write** accepts `base64` (the fs_read field) or plain `text` besides
  `content_base64`; no content over an existing file is refused instead of
  truncating it.
- **project_lease_acquire** by the caller that already holds the lease (for
  example taken implicitly by fs_write) returns that lease with
  `already_held=true` instead of LEASE_BUSY.
- **code_run** describes the reply of mcp.mutate.

## Rollback to 0.27.2

```sh
/usr/local/libexec/mcpshka-broker coordinated-upgrade --version 0.27.3 --rollback --expected-previous 0.27.2
```
