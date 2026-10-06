# OpenAI Secure MCP Tunnel for Remoutka

This is the supported outbound-only path for connecting the local Remoutka MCP server to OpenAI without exposing port 8765 to the public Internet.

## Local layout

- Remoutka MCP: `http://127.0.0.1:8765/mcp`
- tunnel-client binary: `/usr/local/bin/tunnel-client`
- pinned upstream release: `openai/tunnel-client v0.0.15`
- tunnel profile: `/etc/remoutka/tunnel-client.yaml`
- runtime credentials: `/etc/remoutka/tunnel.env`
- local MCP Authorization header: `/etc/remoutka/mcp-auth-header`
- service: `remoutka-tunnel.service`
- health/admin UI: `127.0.0.1:8768`

The local MCP bearer token is not embedded in YAML. tunnel-client reads the complete Authorization header from a root-only file.

## Provisioning boundary

The local host can be prepared completely without OpenAI credentials.

Two values must then be created in OpenAI Platform:

- `CONTROL_PLANE_TUNNEL_ID=tunnel_...`
- `CONTROL_PLANE_API_KEY=...`

The long-lived runtime key needs Tunnels Read + Use. Do not use an admin key as the daemon runtime key.

Put both values into `/etc/remoutka/tunnel.env`, keep that file mode 0600, and never commit it.

## Activation

Validate first:

    tunnel-client doctor --config /etc/remoutka/tunnel-client.yaml --explain

Then:

    systemctl enable --now remoutka-tunnel.service
    systemctl status remoutka-tunnel.service --no-pager
    curl -fsS http://127.0.0.1:8768/readyz

Only after the tunnel reports ready should the ChatGPT connector be created or verified.

## Security model

Remoutka itself remains bound to loopback. The tunnel-client initiates outbound HTTPS to the OpenAI control plane. It authenticates locally to Remoutka with the same bearer policy as any other HTTP MCP client.

The tunnel service is separately sandboxed by systemd and has no filesystem write access outside its own state directory.

## Final rename

After battle testing is complete, all Remoutka names and paths in this document and packaging will be migrated to MSPshka with an explicit upgrade/rollback test.
