# MCPshka 0.27.26

MCP-375: distributed CI for a separately leased worktree now runs inside that worktree and routes shards by the canonical repository path (`/root/repos/lane`), removing the four HTTP 404 responses and the false main holder-guard HOLD. The worktree still needs its own holder token, exact HEAD and a clean tree; the canonical main is not modified. Cancelling a job still does not release an implicit principal lease: it expires after the quiet period.
