# MCPshka 0.1.108 — isolated cloud checks

Heavy release checks can run in the private GitHub repository while H96 retains production policy and guarded deployment. This release preserves the complete RELEASE gate.

- A shared GitHub/GitVerse workflow pins the reviewed source and offers release, extended race, bounded fuzz and diagnostic cross-build suites with resource and artifact limits.
- Clean runners install a pinned Python test dependency outside the checkout.
- Structured cloud results verify source SHA, planned checks and exit codes; incomplete observations stay UNKNOWN and never authorize deployment.
- Test selection includes workflow dependency changes. Jobs test cleanup waits for persistence, and terminal fixtures explicitly preserve private directory permissions.

The previous cloud snapshot passed all four RELEASE checks in 249.272 seconds (GitHub run 38607628845). The final release SHA requires its own gate and production receipt.

GitHub RELEASE execution is verified. GitVerse new-run dispatch, GigaIDE authenticated execution and cloud Codex handoff remain unverified. Paid cloud agents are excluded. Details and evidence are in CLOUD_DEVELOPMENT.md. No production credentials or Tailscale identity are copied to cloud runners.
