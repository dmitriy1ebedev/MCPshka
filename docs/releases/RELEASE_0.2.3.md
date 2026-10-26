# MCPshka 0.2.3 — HomeKit Bridge options flow

Date: 2026-10-26.

## Fixed
- Incremental Zigbee2MQTT export to an existing HomeKit Bridge now handles Home Assistant's extra `bridged_device_triggers` options-flow form after the `include` entity selection.
- The existing trigger settings are submitted with their current defaults; other integration options are preserved. Unexpected steps still fail closed.
- No physical Zigbee commands are issued as part of exposure synchronization.

## Validation
- `go test -p 1 ./internal/haconfig` passed on the isolated forge worktree.
- The test fixture now requires the additional HomeKit options-flow step and verifies that existing trigger defaults are retained.
- External immutable-snapshot CI and guarded deployment are required before promotion to production.

## Scope
- `internal/haconfig/flow.go`
- `internal/haconfig/haconfig_test.go`
- `internal/mcpserver/server.go`
- `docs/releases/RELEASE_0.2.3.md`
