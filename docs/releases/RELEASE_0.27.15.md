# MCPshka 0.27.15

- MCP-360: expose BE900 capabilities, snapshots, confirmed rollback, and
  device-specific router evidence. Router write operations retain Face ID,
  the Lane writer, and verification. No socket access is broadened.
- Finish the one-time controller alias migration; compiled controller and
  broker now share the version declaration, with no root VERSION file.
- Installation does not run a snapshot, apply a settings change, or
  restore a configuration on a live router.
