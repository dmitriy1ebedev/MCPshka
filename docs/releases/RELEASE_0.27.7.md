# MCPshka 0.27.7

## MCP-348: GitHub browser jobs run outside the controller

- GitHub browser jobs use an unprivileged transient service in the separate heavy slice. The root broker accepts only a fixed worker command and an immutable, digest-pinned request. No fallback runs Chromium inside the controller.
- The broker admits one active browser job and preserves uncertainty after a lost reply. Cancellation waits for a verified stop and empty cgroup. The terminal receipt remains available after the transient unit disappears.
- Face ID for owner actions and imports remains required. Other browser sites and the sealed Workbench runtime keep their previous routing. The broker fails closed at its bounded receipt cap rather than silently dropping replay fences.
- Production acceptance: run a read-only GitHub page, verify separate cgroup and pinned output, then verify tunnel and controller service. Restore the controller/broker pair together if acceptance fails.
