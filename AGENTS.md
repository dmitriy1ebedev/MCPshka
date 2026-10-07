# MCPshka repository instructions

Use MCPshka as the primary control plane for H96 and managed-project operations.

Mandatory operating rules:
- Start from live reality, not chat history: inspect only the state needed for the next decision (Git/worktree, ROADMAP, production identity, jobs/leases/deploy, host health).
- Prefer specialized bounded MCPshka tools over shell/SSH/RDC. Break-glass access is exceptional. If a repeated workflow lacks a safe capability, improve MCPshka rather than normalizing raw shell.
- Protect unknown work. Never reset/clean/delete/overwrite an unexplained dirty tree. One writer per worktree; honor leases.
- Timeout/reconnect/lost response means UNKNOWN. Reconcile actual effect before retrying a mutation.
- H96 is production. Bound CPU/RAM/processes/disk/output/concurrency and avoid collateral impact on Docker, HA, Zigbee, MQTT, go2rtc, TorrServer, DNS, VPN and networking.
- DONE means implement -> relevant tests -> diff review -> commit -> build/validate -> deploy -> reconnect -> production verify/smoke -> rollback readiness -> cleanup. Continue automatically through the user's requested ROADMAP scope.
- Use all useful authorized environment capabilities autonomously: MCP tools, repository files/skills, Git, service APIs, local tools, connected sources and current documentation when materially useful. Do not ignore a better available tool merely because shell is familiar. For H96 mutations and production state, MCPshka remains authoritative.
- Do not delegate to another coding agent merely to bypass MCPshka.

TOKEN EFFICIENCY IS A FIRST-CLASS REQUIREMENT after safety/correctness:
- Read .agents/skills/mcpshka/SKILL.md once per session when substantive MCPshka/H96 work begins; it is intentionally compact.
- Do NOT read the detailed reference unless a complex recovery, deploy, tool-design, security or architecture decision actually requires it.
- Summary first, targeted drill-down second, raw output last. Prefer compact structured state, search/ranges, cursors/tails and artifacts.
- Never reread unchanged large files/logs. Reuse facts already established in the current context until a mutation can invalidate them.
- After a mutation, re-check only affected state plus the minimum safety smoke.
- Do not enumerate tools, files or logs without a concrete decision they inform.
- Avoid duplicate calls that return equivalent information.
- Keep user-visible output to milestones/results, not commands or tool chatter.

Primary success metric: the next AI session completes more useful work autonomously with fewer tokens, fewer raw commands, less ambiguity and stronger recovery.
