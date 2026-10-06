# Remoutka native packaging

The native service is intentionally local-only.

## Install

Build first:

    go build -trimpath -o bin/remoutka ./cmd/remoutka

Then, as root:

    packaging/native/install.sh

The installer:

- validates the new binary before replacing the current one;
- saves the prior binary as /usr/local/bin/remoutka.previous;
- creates /etc/remoutka/remoutka.env with mode 0600 on first install;
- binds MCP HTTP to 127.0.0.1:8765;
- verifies and installs the systemd unit;
- enables, restarts and checks the service.

The bearer token is never printed by the installer. Read it from the root-only env file only when configuring a trusted connector or tunnel.

## Hardening

The systemd unit uses:

- loopback-only application binding;
- NoNewPrivileges;
- empty capability bounding and ambient capability sets;
- ProtectSystem=strict;
- protected kernel tunables/modules/logs/control groups;
- PrivateTmp and PrivateDevices;
- KillMode=mixed: SIGTERM goes to Remoutka first so it can mark/cancel jobs cleanly; remaining cgroup processes are still force-killed on stop timeout;
- MemoryMax=1536M;
- TasksMax=128;
- CPUQuota=250%;
- writable paths limited to the Remoutka state area and authorized project/control roots.

Jobs also have application-level output, concurrency and wall-clock bounds.

The service still runs as root in this alpha because the existing repositories are under /root/repos. Do not expose the listener directly to the public Internet. Moving execution to a dedicated remoutka user with a narrow privileged broker remains a roadmap requirement before a public relay is considered production-safe.

## Rollback

    packaging/native/rollback.sh

Rollback verifies the previous binary, swaps it atomically, restarts the service and restores the former current binary if the rollback target fails to start.

## Uninstall

    packaging/native/uninstall.sh

Uninstall removes the service and current binary but deliberately preserves configuration, state, audit logs and the previous binary.
