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
- [x] Add JSONL audit log with rotation and redaction.
- [x] Persist job metadata across daemon restart.
- [x] Add TTL/reaper for finished jobs and old artifacts.
- [x] Graceful agent shutdown terminates active process groups and rejects new starts.

## Filesystem

- [x] fs_list with depth/item limits.
- [x] fs_read with byte cursors, bounded tail mode and binary-safe base64 fallback.
- [x] fs_find bounded pure-Go name/content search.
- [x] optional ripgrep fast path with bounded JSON parsing and pure-Go fallback.
- [x] fs_patch with exact-match preconditions and atomic rename.
- [x] symlink-safe path containment.
- [x] content hashes / optimistic concurrency for edits.
- [x] artifact_get with short-lived authenticated streaming tickets and HTTP Range support.

## Execution policy

- [x] Replace denylist-only execution gating with command-class policy plus explicit denylist defense.
- [x] read-only / mutating / destructive / privileged classes with exec_classify preflight.
- [ ] role profiles and per-project policy.
- [ ] approval token for destructive operations.
- [ ] minimal environment allowlist plus explicit per-command additions.
- [x] concurrent-job, output-disk and wall-clock limits.
- [ ] CPU/memory/cgroup and descendant process-count limits.
- [x] service-level cgroup limits and KillMode containment via systemd.
- [ ] optional per-job systemd transient scopes.
- [ ] dedicated remoutka OS user and narrow sudo broker.

## MCP and transports

- [x] stdio MCP transport.
- [x] Streamable HTTP bound to loopback only.
- [x] health and version endpoints.
- [x] bearer-token authentication for local HTTP.
- [ ] OAuth-compatible authentication adapter.
- [x] package and locally validate the official OpenAI Secure MCP Tunnel client with pinned checksums and systemd hardening.
- [ ] provision real OpenAI tunnel ID/runtime key and establish the first live outbound-only remote tunnel.
- [ ] ChatGPT end-to-end remote connector smoke test.
- [ ] Claude Free end-to-end remote connector smoke test.
- [ ] Tailscale-friendly direct mode.
- [ ] reconnect and resumable job semantics independent of MCP session.
- [ ] multiple controlled devices with stable IDs.

## Project-aware tools

- [x] git_status / git_diff with bounded output.
- [x] project_detect.
- [x] project_test with marker-based argv planning and bounded job execution.
- [x] project_build with marker-based Make/Node/Go/Rust argv planning and bounded job execution.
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

## Final rename

- [ ] After all battle/production tests pass, rename the project end-to-end from Remoutka to MSPshka.
- [ ] Rename binary/CLI, MCP server identity, repository/module references where applicable, systemd unit, install paths, state/config paths, environment variables, packaging scripts, rollback/uninstall flows, health/version output, tunnel profile, README/docs/tests and all remaining user-visible/internal strings.
- [ ] Preserve upgrade/rollback compatibility from the last Remoutka release to the first MSPshka release and verify there are no stale Remoutka services, paths, processes or config references left behind.

## Packaging and quality

- [x] systemd package and uninstall/rollback.
- [ ] static linux/arm64 and linux/amd64 releases.
- [ ] reproducible build metadata and version hash.
- [ ] unit, integration, race and chaos tests.
- [ ] malformed MCP/fuzz tests.
- [ ] resource budget tests on H96 Max X3.
- [ ] migration tests for configuration and persisted jobs.
