# MCPshka 0.27.17 candidate: tunnel readiness (MCP-368)

- Before stopping any writers, the installer verifies the readiness of the running rollback baseline. An unhealthy baseline leaves services and configuration unchanged.
- The rescue check accepts only the exact `ready` response, not an HTTP 200 carrying a startup-probe error. Explicit recovery restarts only a degraded tunnel and verifies its response; passive checks do not restart it.
- The 0.27.16 attempt is not replayed. This candidate includes the partial MCP-214 work already in source; it does not enable native Tailscale artifact delivery or close MCP-214.
