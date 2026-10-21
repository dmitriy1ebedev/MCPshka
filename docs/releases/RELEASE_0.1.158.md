# MCPshka 0.1.158

Broker unit fix on top of 0.1.157. The fourth live integration run passed the
whole-module test and received its approval, then stopped at
`integration_worker_launch` (BUG-20261021-12).

## Fix

- **The broker sees the protected integration store.** `mcpshka-broker.service`
  had `ProtectHome=true`, so the in-broker integration actions
  (approval status, worker launch/status/fence) could not reach
  `/root/repos/mcpshka-controlled` and held. Approval issuance worked only
  because it runs in its own root unit. The unit now uses `ProtectHome=tmpfs`
  with `BindReadOnlyPaths=-/root/repos/mcpshka-controlled`: the rest of `/root`
  stays hidden and the store is read-only to the broker; integration workers
  keep their own read-write unit. A packaging test pins both lines and forbids
  `ProtectHome=true`, `BindPaths=` and `ReadWritePaths=/root`.

Verified live before release: under the old sandbox `integration-status`
holds; under the new one it returns the approval.
