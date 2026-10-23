# MCPshka 0.1.175 — P8 blocker observability

`health_snapshot` adds bounded read-only broker, executor and Codex/Claude provider observations. Every non-ok source includes freshness and an executable `next_safe_action`; unknown evidence is never healthy. The aggregate describes sources, not whether the host, tunnel or Docker is offline.

- Broker: an authenticated Unix-socket request returns the version of the running broker image; it must match the controller. Upgrade both binaries together. The controller and broker version literals are checked for equality by a test.
- Executor: at most 64 permit records and 32 loaded `mcpshka-executor-*` units, within a 1.5s broker budget. A pending permit older than 3660s is degraded; units use their own RuntimeMaxSec plus 60s grace. Legacy permits without a creation time and incomplete scans stay unknown. Observations never fence, launch or repeat work.
- Providers: bounded local delegated-task evidence; authorization and quota are independent. A successful turn proves only its authorization observation. Remaining quota has no verified API source and stays unknown; an observed quota failure is degraded. Evidence expires after five minutes, including the reported quota reset. No credentials or task output are returned.
- Existing 15s cache, 2s per-probe deadline, 16s collection deadline and 16KiB output cap remain. Freshness is recalculated on cached reads without repeating probes. LANE/index/provider degradation leaves individual tunnel and Docker observations unchanged; disabled laned remains intentional.

Scope: source changes and focused package tests only. Production installation and acceptance are separate. Mission progress/heartbeat observability and the rest of P8 remain open.
