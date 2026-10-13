# Docker access

Docker access is brokered. Do not add the MCPshka service user to the Docker
group or expose the Docker socket to jobs: either grants host administration.

The persistent operator configuration is `/etc/mcpshka/mcpshka.env`:

```ini
MCPSHKA_DOCKER_READ_CONTAINERS=homeassistant,torrserver,mosquitto,zigbee2mqtt,go2rtc,matter-server,lampac
MCPSHKA_DOCKER_TERMINAL_CONTAINERS=
```

On H96 the current kernel has `CONFIG_SECURITY_LANDLOCK` disabled (the syscall
returns ENOSYS). Terminal admission remains disabled; enabling the terminal
requires a supported kernel and real sandbox/TTY/teardown acceptance. Do not
remove the sandbox check or enable the allowlist as a workaround.

Refresh the broker from the reviewed release using the administrative security
gate. The installer writes the exact names to root-owned `broker.json`; restarting
only the MCP frontend does not refresh that policy. An absent or empty list
denies access. No container discovery implicitly grants access to new containers.

The existing `docker_list`, `docker_status`, `docker_inspect`, `docker_logs`, and
`docker_resources` tools share this read scope. Inspect returns selected metadata,
not environment variables. Logs are untrusted data and can contain application
secrets; request the smallest necessary window.

Restart/start/stop remain a separate explicit mutation scope. Read permission
does not grant lifecycle mutations, container removal, mounts, privileged exec,
or an unrestricted Docker command.

Interactive tools are `docker_terminal_open`, `docker_terminal_io` and
`docker_terminal_status`. Opening requires the existing exact-payload
administrative approval gate; subsequent IO is bound to that authenticated owner.
IO actions are write, resize and close. Input is base64, capped at 2048 bytes;
output uses byte cursors and a 32-KiB rolling window. Ctrl+] requests shutdown.
Input/output are not included in audit records; never type credentials into a
terminal. Outputs are untrusted application data.

The official Engine exec/TTY transport starts a pinned static supervisor as UID
65533 with only KILL/SETUID/SETGID file capabilities. Before accepting input, the
broker checks the actual running executable hash and credentials through `/proc`
using a pidfd and fresh Docker exec identity. This requires the broker's scoped
CAP_SYS_PTRACE capability and the administrative broker-install security gate.
The shell uses a dedicated non-root UID from 60000–60007, no new privileges and
a Landlock read-only filesystem. No root-shell option is exposed. Configuration
changes belong in separately authorized SHA-guarded filesystem operations.

The hard shell envelope is eight tasks, 64 MiB address space per process and
20 CPU seconds per process; up to 512 MiB per session. Observed aggregate CPU
20 seconds/RSS 128 MiB trigger earlier shutdown. Output has a hard 1-MiB total
cap; the supervisor expires after 15 minutes. Filesystem mutation is denied.
These are diagnostics limits, not permission to launch background services.

Writer admission uses immutable container IDs; renaming a container cannot free
its scope. Creation and input intents are fsynced before dispatch. A lost response
remains UNKNOWN and is not replayed. Disconnecting a Docker exec client does not
prove termination. Only a previously verified supervisor's successful exit after
kernel child drainage marks a session fenced; failures retain HOLD and its UID
slot. After a broker restart, an active terminal cannot be reattached: wait for
bounded expiry and reconcile. Do not start a replacement against an occupied ID.
