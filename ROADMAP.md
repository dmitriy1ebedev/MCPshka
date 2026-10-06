# Remoutka roadmap

No calendar deadlines. Work proceeds in small deployable checkpoints.

## Foundation

- [x] Create independent Go repository.
- [x] Separate MCP adapter from application core.
- [x] Implement persistent-in-process job manager.
- [x] Store stdout/stderr on the controlled host.
- [x] Add cursor-based bounded output.
- [x] Cancel complete process groups.
- [x] Add compact device status.
- [x] Add tests for output caps, cancellation, policy and races.
- [ ] Add JSONL audit log with rotation and redaction.
- [ ] Persist job metadata across daemon restart.
- [ ] Add TTL/reaper for finished jobs and old artifacts.

## Filesystem

- [ ] fs_list with depth/item limits.
- [ ] fs_read with byte/line cursors and tail mode.
- [ ] fs_find using ripgrep when available with a pure-Go fallback.
- [ ] fs_patch with exact-match preconditions and atomic rename.
- [ ] symlink-safe path containment.
- [ ] content hashes / optimistic concurrency for edits.
- [ ] artifact_get for large files without putting bytes into model context.

## Execution policy

- [ ] Replace simple denylist with command classes.
- [ ] read-only / mutating / destructive / privileged classes.
- [ ] role profiles and per-project policy.
- [ ] approval token for destructive operations.
- [ ] minimal environment allowlist plus explicit per-command additions.
- [ ] CPU, memory, process-count, disk and wall-clock limits.
- [ ] optional systemd transient scopes for cgroup containment.
- [ ] dedicated remoutka OS user and narrow sudo broker.

## MCP and transports

- [x] stdio MCP transport.
- [ ] Streamable HTTP bound to loopback only.
- [ ] health and version endpoints.
- [ ] bearer/OAuth-compatible authentication adapter.
- [ ] outbound-only remote relay transport.
- [ ] Tailscale-friendly direct mode.
- [ ] reconnect and resumable job semantics independent of MCP session.
- [ ] multiple controlled devices with stable IDs.

## Project-aware tools

- [ ] git_status / git_diff with bounded output.
- [ ] project_detect.
- [ ] project_test.
- [ ] project_build.
- [ ] project_deploy.
- [ ] project_verify.
- [ ] project lease to prevent two chats editing the same worktree.
- [ ] idempotency keys for retried write operations.
- [ ] reusable project profiles for DIAG and other repositories.

## System integrations

- [ ] Docker status/logs/restart with bounded output.
- [ ] systemd service status/restart.
- [ ] network snapshot: links, routes, DNS, sockets.
- [ ] journal reader with cursor/time/line limits.
- [ ] DIAG integration as an external diagnostic provider, not embedded logic.

## Packaging and quality

- [ ] systemd package and uninstall/rollback.
- [ ] static linux/arm64 and linux/amd64 releases.
- [ ] reproducible build metadata and version hash.
- [ ] unit, integration, race and chaos tests.
- [ ] malformed MCP/fuzz tests.
- [ ] resource budget tests on H96 Max X3.
- [ ] migration tests for configuration and persisted jobs.
