# MCPshka native packaging

The native service is intentionally local-only.

## Install

Build first:

    sh packaging/native/build-runner-assets.sh
    go build -trimpath -o bin/mcpshka ./cmd/mcpshka

Then, as root:

    packaging/native/install.sh

The installer:

- validates the new binary before replacing the current one;
- saves the prior binary as /usr/local/bin/mcpshka.previous;
- creates /etc/mcpshka/mcpshka.env with mode 0600 on first install;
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
- KillMode=mixed: SIGTERM goes to MCPshka first so it can mark/cancel jobs cleanly; remaining cgroup processes are still force-killed on stop timeout;
- MemoryMax=1536M;
- TasksMax=128;
- CPUQuota=250%;
- writable paths limited to the MCPshka state area and authorized project/control roots.

Jobs also have application-level output, concurrency and wall-clock bounds.

The service still runs as root in this alpha because the existing repositories are under /root/repos. Do not expose the listener directly to the public Internet. Moving execution to a dedicated mcpshka user with a narrow privileged broker remains a roadmap requirement before a public relay is considered production-safe.

## Guarded release installation

`release_apply` and `project_deploy` use the broker's Go upgrader. The
detached installer verifies the pinned controller and broker images, checks
health after restart and restores both previous images if verification fails.
See [Release promotion](../docs/RELEASE_PROMOTION.md) for admission and status.

## Rollback

Run `packaging/native/rollback.sh VERSION` from an independent root console,
using the version that was installed by the paired upgrade. For 0.27.2
bootstrap and rollback to 0.27.1, see the [release notes](../docs/releases/RELEASE_0.27.2.md).

## Uninstall

    packaging/native/uninstall.sh

Uninstall removes the service and current binary but deliberately preserves configuration, state, audit logs and the previous binary.
