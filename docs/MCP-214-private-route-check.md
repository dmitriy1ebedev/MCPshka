# H96 private artifact compatibility check (MCP-214)

Status: reviewable, not executed or provisioned. The existing port 8448 and UG2 routes must be preserved. Observed through the supported endpoint probe: TLS verified on the existing tailnet endpoint and the root route replied 404. This proves only reachability and certificate validation, not the presence of the artifact route, owner ACL or absence of Funnel.

## Protected read-only diagnostic

Request one plan-bound Face ID approval only when no relevant approval is still active. Current version-only approval is not required for source work and must not be duplicated. The recipe is narrowly allowlisted, uses the installed Tailscale CLI against the existing local daemon, has bounded output and a short timeout, and performs only these two observations:

- Read local daemon status in JSON (including running daemon Version, local backend state, and only the self identity and tag classification required to decide whether H96 can act as the verifying owner). Prefer no peer list if supported; never return it.
- Read existing Serve configuration in JSON. Examine only the registered H96 host and port 8448 across active and foreground configuration: HTTPS versus TCP, existing mount count, exact intended `/owner-artifacts/` conflict, and AllowFunnel. Do not output proxies, sink paths, tokens, private keys or profiles. Derive a stable fingerprint of the exact route subset for a later plan. Unrecognized or missing fields that prevent interpretation are UNKNOWN, not a green result.

Return only version (normalized and security-minimum result), whether the daemon is running, whether the node is untagged and can be verified as the mapped owner by an independent authorized check, HTTPS and Funnel state for port 8448, route-conflict state, and the route fingerprint. Most importantly, do not claim the tailnet ACL from the local Serve config. Review authoritative tailnet permissions only through an authorized owner route, then verify positive owner HTTPS access and negative non-owner and public/anonymous access with a synthetic artifact before any real file.

No writes to local state, no Serve or Funnel configure/reset, no restart, no root shell, no OTA, no interaction with unrelated services. Missing proof means HOLD. The eventual approved provisioning is a distinct action; its reviewed plan must include preserving the UG2 route, isolated Unix socket trust, rollback, and the acceptance matrix in the parent document.
