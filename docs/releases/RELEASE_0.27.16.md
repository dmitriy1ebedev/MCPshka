# MCPshka 0.27.16 candidate: MCP-214 partial recovery

- Approval cards stop waiting indefinitely for a missing tool result. Recover a known original call with the compact read-only status endpoint; do not replay a mutation.
- Introduce the durable owner-delivery storage, ZIP handling, HTTP range response and the target-pinned HTTPS verification primitives. The new artifact route is not enabled by this release.
- MCP-214 / C-12 / C-14 remain in progress. Native authorization/provisioning, end-to-end tailnet delivery and approval UI on iPhone still need verification. No file delivery, network configuration or physical device change is implied by installing this build.
