# Broker 109 maintenance tool

`packaging/native/broker109-upgrade.py` is a fixed, independently root-authorized
108-controller / 103-broker to 109-broker migration. It accepts no arguments and
does not expose a shell or a new MCP privilege grant. The installed copy is
`/usr/local/libexec/mcpshka-broker-upgrade-0.1.109.py`.

The tool pins source commit and both binary SHA-256 values, checks ownership,
active grants, available disk, running process identity and protocol version. It
holds deployment and HA resource locks, writes an intent before replacing the
broker, preserves a root-only verified backup and writes durable results under
`/var/lib/mcpshka-executor/broker-upgrade-0.1.109.*`.

Systemd `Requires` propagates broker stops to MCPshka and its tunnel. Maintenance
restores both dependents on success and rollback. Nine isolated tests cover
input rejection, grant exclusion, bounded health waits, replacement failure and
dependency restoration; these tests do not prove physical owner WebAuthn.

The controller must still be 108 during this migration. After frontend 109 is
installed, use production verification and receipts, rather than rerunning the
version-specific migration. A general typed broker-maintenance MCP workflow
remains follow-up work; existing `broker_install` stays protected.

`self-deploy.sh` now waits for matching local HTTP health before starting the
tunnel, including rollback. It retains full tunnel readiness verification and
automatic rollback. This avoids a tunnel startup handshake racing a cold MCP
listener. A stale external MCP session must reconnect; a timeout is never proof
that a deployment did or did not run.
