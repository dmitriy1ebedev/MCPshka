# OpenAI Secure MCP Tunnel for MSPshka

This is the supported outbound-only path for connecting the local MSPshka MCP server to OpenAI without exposing port 8765 to the public Internet.

## Local layout

- MSPshka MCP: `http://127.0.0.1:8765/mcp`
- tunnel-client binary: `/usr/local/bin/tunnel-client`
- pinned upstream release: `openai/tunnel-client v0.0.15`
- tunnel profile: `/etc/mspshka/tunnel-client.yaml`
- runtime credentials: `/etc/mspshka/tunnel.env`
- local MCP Authorization header: `/etc/mspshka/mcp-auth-header`
- service: `mspshka-tunnel.service`
- health/admin UI: `127.0.0.1:8768`

The local MCP bearer token is not embedded in YAML. tunnel-client reads the complete Authorization header from a root-only file.

## Provisioning boundary

The local host can be prepared completely without OpenAI credentials.

Two values must then be created in OpenAI Platform:

- `CONTROL_PLANE_TUNNEL_ID=tunnel_...`
- `CONTROL_PLANE_API_KEY=...`

The long-lived runtime key needs Tunnels Read + Use. Do not use an admin key as the daemon runtime key.

Put both values into `/etc/mspshka/tunnel.env`, keep that file mode 0600, and never commit it.

## Activation

Validate first:

    tunnel-client doctor --config /etc/mspshka/tunnel-client.yaml --explain

Then:

    systemctl enable --now mspshka-tunnel.service
    systemctl status mspshka-tunnel.service --no-pager
    curl -fsS http://127.0.0.1:8768/readyz

Only after the tunnel reports ready should the ChatGPT connector be created or verified.

## Security model

MSPshka itself remains bound to loopback. The tunnel-client initiates outbound HTTPS to the OpenAI control plane. It authenticates locally to MSPshka with the same bearer policy as any other HTTP MCP client.

The tunnel service is separately sandboxed by systemd and has no filesystem write access outside its own state directory.

## Final rename

The legacy Remoutka identity is migrated to MSPshka with an explicit production upgrade/rollback test; new installations use only MSPshka names and paths.
