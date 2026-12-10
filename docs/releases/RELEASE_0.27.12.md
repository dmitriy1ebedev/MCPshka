# MCPshka 0.27.12

## Fixed

- MCP-354: `ha_exposure_sync` can replace one existing exported entity with another in explicitly selected Home Assistant HomeKit or Yaha Cloud entries, without creating an extra card in the allowlist. It requires the reviewed plan digest and existing admin approval, backs up the original lists, and verifies readback.
- Replacement refuses unexpected list changes rather than overwriting them. A backup restores Home Assistant export lists, not Apple Home or Alice scenes linked to an external accessory ID. The default add-only mode is unchanged.
