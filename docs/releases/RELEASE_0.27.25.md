# MCPshka 0.27.25

MCP-214: Safari can download an approved publication through the owner portal at `/connections/owner-artifacts/<operation_id>/<index>` on the configured HTTPS origin. Use one link per file or publish a ZIP. The portal checks the Face ID session on every request, including resumes. The store enforces the configured owner audience, expiry and revocation. The existing private verifier does not attest portal delivery. Confirm the actual download on iPhone before closing C-12.
