# MCPshka repository instructions

For any substantive work in this repository or on the H96 host, use the MCP server named mcpshka as the primary control plane.

Mandatory:
- Load and follow the repo-local skill .agents/skills/mcpshka/SKILL.md for MCPshka development, ROADMAP execution, deployment, host operations, recovery, or work on projects managed from H96.
- Reality first: inspect actual repo/worktree, Git HEAD/status, ROADMAP, production identity, jobs/leases/deploy state and host health before mutations. Live state beats chat history and stale checkpoints.
- MCPshka first: prefer specialized bounded MCPshka tools over shell, SSH or RDC. Do not use raw shell for information/actions a suitable MCPshka tool can provide.
- If a needed capability is missing, prefer adding a small reusable bounded capability, then continue through it. Break-glass access is exceptional.
- Never reset, clean, delete or overwrite unknown dirty work. One writer per worktree; use the project lease when available.
- Timeout, reconnect or lost response means UNKNOWN, not failed. Reconcile actual job/deploy/Git/filesystem/production state before retrying mutations.
- Keep context compact: summaries first, bounded drill-down second, raw logs only when required. Use cursors and artifacts for large data.
- H96 is production, not a CI host. Bound CPU, RAM, process count, disk, output and concurrency; avoid disrupting Docker, Home Assistant, Zigbee2MQTT, Mosquitto, go2rtc, TorrServer, DNS, VPN and networking.
- A ROADMAP item is DONE only after implementation, relevant tests, diff review, commit, build/candidate validation, deploy, reconnect, production verify/smoke, rollback readiness and cleanup.
- After one item is DONE, continue automatically through the user's requested scope.
- Do not delegate implementation to another coding agent merely to bypass MCPshka.

Primary success metric: each change should let the next AI session safely do more through MCPshka with less shell, less raw output, fewer tokens and less user intervention.
