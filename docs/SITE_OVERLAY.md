# Site overlay

Put installation-specific values in `/etc/mcpshka/site.d/*.env` as `KEY=value`.
Files are read in lexical order, with the last assignment winning.
Keep these files readable by the service and keep secrets in the credential store.

| Key | Purpose | Default |
| --- | --- | --- |
| `MCPSHKA_SITE_HOST` | Short host name | `node` |
| `MCPSHKA_SITE_TAILNET` | MagicDNS suffix | `example.test` |
| `MCPSHKA_SITE_LAN_IP` | LAN address for Face ID and OAuth | `192.0.2.10` |
| `MCPSHKA_SITE_LAN_CIDR` | LAN subnet allowed by the Samba setup script | LAN address subnet with `/24` |
| `MCPSHKA_SITE_TAILSCALE_IP` | Tailnet address | `198.51.100.10` |
| `MCPSHKA_SITE_CADDY_BRIDGE_IP` | Docker bridge address for the tunnel listener | `172.17.0.1` |
| `MCPSHKA_SITE_DRIVE_FOLDER` | ID of the approved backup folder | Empty |
| `MCPSHKA_SITE_GITVERSE_CI_REPO` | GitVerse CI project for provider status, as `owner/repo` | Empty |
| `MCPSHKA_SITE_MOSHUB_CI_PROJECT` | MosHub CI project ID or project path for provider status | Empty |

For the packaged Face ID Caddy snippet, add the following to the Caddy service
drop-in so that startup and reload use the same site values:

```ini
[Service]
EnvironmentFile=-/etc/mcpshka/site.d/*.env
```

Existing Caddy snippets with explicit addresses continue to work. A provider probe
without its project key reports unknown until the site config supplies the value.

For `mcpshka.service`, systemd can load these optional files from `/etc/credstore`:

| Credential ID | Existing configuration |
| --- | --- |
| `mcpshka.http-token` | `MCPSHKA_TOKEN` for installations using a single HTTP bearer token. `MCPSHKA_AUTH_FILE` still takes precedence. |
| `mcpshka.ha-token` | Home Assistant token file |
| `mcpshka.gitverse-token` | GitVerse provider status token file |
| `mcpshka.moshub-token` | MosHub provider status token file |

Put the secret bytes in the file named after its credential ID. Restrict its
permissions to the systemd manager. The service uses the existing configuration
when the credential is absent.
