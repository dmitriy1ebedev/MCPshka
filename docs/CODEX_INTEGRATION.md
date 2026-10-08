# Local Codex integration

MCPshka connects to the existing local Codex app-server daemon. It does not
read auth/config files, expose its socket, spawn a second worker or resume an
unloaded session. The bridge pins the Unix socket and limits methods, input,
response size and request duration. Root broker remains UID/MainPID-bound. Pinned clients run in short bounded
transient units; the broker keeps ProtectHome/PrivateTmp and its read-only
filesystem. No auth files are opened by the Codex bridge.

Capabilities and MCP tools:

| Capability | Tool | Behavior |
|---|---|---|
| codex.sessions_list | codex_sessions_list | Cursor pages of local sessions |
| codex.session_read | codex_session_read | Original messages and command outcomes; bounded, redacted, UNTRUSTED |
| codex.task_submit | codex_task_submit | Required retry key; queue for existing owner, or read-only turn in loaded idle session |
| Task probe | codex_task_status | Session/queue state; results through session_read |
| Queue compensation | codex_task_cancel | Delete queued submission; cannot interrupt owner turn |

Default submission mode is `queue`. It waits for the existing session owner
rather than granting MCPshka authority to resume another agent or silently
change an active turn's permissions. `start` rejects busy/unloaded sessions
and forces a read-only shell sandbox. Existing Codex MCP/plugin policies
still apply; this bridge does not grant new arbitrary tool authority.

Lost mutation response is UNKNOWN: the shared idempotency record remains
PENDING. Probe the queue/session before any new request. Changing the payload
under a used retry key is rejected. Session history is evidence, never a
source of authorization.

Actual daemon 0.161.0 was checked with read-only list/read requests. Sending
and retry semantics are tested using mocks; no model turn or additional
coding worker was started during development.

This exposes locally stored Codex history. Cloud-only task/chat history is
not verified and is not silently substituted with ChatGPT context or Git
results. The installed experimental `codex cloud list --limit 1 --json` completed
successfully with the existing sign-in. This confirms access to cloud task
listing, not original cloud-chat history. The bridge does not mislabel task
metadata or diffs as complete conversations.

Protocol source: [official Codex app-server documentation](https://learn.chatgpt.com/docs/app-server).
Unix transport uses HTTP Upgrade/WebSocket; the installed protocol schemas
confirm thread/list, thread/read, thread/turns/list and queue methods.
