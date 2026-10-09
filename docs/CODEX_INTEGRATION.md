# Local Codex integration

MCPshka connects to the existing local Codex app-server daemon. It does not
read auth/config files, expose its socket, spawn a second worker or resume an
unloaded session. The bridge pins the Unix socket and limits methods, input,
response size and request duration. Root broker remains UID/MainPID-bound. Pinned clients run in short bounded
transient units; the broker keeps ProtectHome/PrivateTmp and its read-only
filesystem. No auth files are opened by the Codex bridge.

## Codex token exhaustion and writer handoff policy (draft, 2026-10-09)

MCPshka must **not** claim to know Codex account quotas or remaining tokens
unless the Codex daemon exposes an authenticated, documented usage source.
The existing bridge does not provide such a quota API. The reliable safety
signals are session/turn state, queue state, durable jobs, owner heartbeat and
writer identity. Usage telemetry, when available, must distinguish per-turn
token consumption from account-wide remaining quota and reset time; missing
data is `unknown`, never `unlimited`.

Proposed `codex_capacity_status` is read-only and bounded. It should return
`source`, `observed_at`, `session_id`, `turn_state`, `usage_tokens`
(optional), `quota_remaining` (optional), `reset_at` (optional),
`confidence` and `handoff_required`. It must never parse Codex auth tokens
or transmit private credentials. Do not infer quotas from a rolling token
counter or a chat transcript. If no reliable quota API is present, return
`quota_remaining: null` and use a conservative, configurable heartbeat/turn
stall threshold only as a *handoff warning*, not proof of exhaustion.

Before a long mutation, persist a concise durable checkpoint: repository and
branch, owner execution identity, active jobs, current step, expected commit,
deployment state, rollback plan, and next safe operation. Keep the lease while
the owner is active; on quota exhaustion, pause **new writes**, allow already
started bounded jobs to complete, and mark the owner `handoff_required`.
A timeout or token exhaustion never automatically releases a writer lease.
Reclaim requires independent process/job/deploy reconciliation and a locally
authorized, audited administrative transfer. If the owner resumes, it must
reconcile the checkpoint before writing; stale execution IDs fail closed.

This is a design checkpoint, **not** a shipped capacity monitor or automatic
takeover. The existing `codex_task_status`, `project_lease_status`,
`project_context` and workflow checkpoints provide partial evidence.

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

Production acceptance (2026-10-08): release `0.1.57`, source
`7677be7f0a90a6bdc3f85aa13cfd4523137ba942`, installed SHA-256
`1bc71e484441d97030c2c9295e6f72df2dc86c8102078ec2cfb26c05b6596181`.
Authenticated production MCP calls returned two local sessions and a bounded
page of original history. Broker retained ProtectHome, PrivateTmp and
NoNewPrivileges; main retained NoNewPrivileges. Health, tunnel ready, DNS,
HTTPS and all eleven neighboring containers passed. Rollback binary
`0.1.55` remains available, SHA-256
`8e092ad1423a6c47770cbeae73f2a69bc14f58d4d325e4636890b37b146e3473`.
Unknown README changes were preserved; repository cleanliness was assessed
separately under its owner, rather than bypassing Git ownership protection.
Task submission/replay/compensation were tested against protocol mocks; a real
model turn was deliberately not started under the no-second-worker constraint.

ChatGPT discovery is separate from deployment. Existing app connections can
retain a frozen action snapshot. Refresh MCPshka in ChatGPT app/workspace
settings, review changed definitions, and enable new actions (disabled by
default). Starting a new chat alone is not a confirmed refresh mechanism.
The agent cannot change ChatGPT workspace settings through this server.
See [OpenAI app management documentation](https://help.openai.com/en/articles/12584461-developer-mode-and-full-mcp-connectors-in-chatgpt).
