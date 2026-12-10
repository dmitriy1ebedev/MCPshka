# MCPshka 0.27.2

The Go broker now checks, installs and rolls back the paired controller and
broker images. It verifies the current and candidate SHA-256 pins, takes the
deployment and automation locks, and checks disk reserve before making
backups. It restarts the required services, checks health and verifies the
running broker image. On failure it restores both binaries and records the
result in the root audit at `/var/lib/mcpshka-executor/coordinated-upgrades/<operation-id>/`.
An upgrade reuses the configured state store and authorization registry.
A fresh host uses the native packaging bootstrap to initialize them.

## Transition from 0.27.1

0.27.1 installs 0.27.2 with its Python helper, read from the target commit.
So coordinated-upgrade.py, release-gate.py and self-deploy.sh stay in this
commit only as a transition shim; no 0.27.2 code calls them. The release
goes through the normal ship queue, without a root console. 0.27.2 installs
every later version with the Go installer; the shim is deleted in 0.28.0.

## Rollback to 0.27.1

From the independent root console, use the installed 0.27.2 broker. The
card rollback uses the same paired operation.

```sh
/usr/local/libexec/mcpshka-broker coordinated-upgrade --version 0.27.2 --rollback --expected-previous 0.27.1
```

Go restores both previous executables, broker resource settings and the
previous controller rollback reference. On completion, verify the running
version, both image hashes and service health. The rollback leaves
`state.db` in place.

Keep the historical plans and journals and the existing root-owned
`/usr/local/libexec/mcpshka-coordinated-upgrade`,
`/usr/local/libexec/mcpshka-self-deploy` and
`/usr/local/libexec/mcpshka-self-deploy-guarded`. The 0.27.1 broker can use
them again after rollback. The 0.27.2 install leaves those files in place.
It writes a `mcpshka.coordinated-upgrade/v2` plan and finishes rollback before
handing control to 0.27.1. The old broker has no need to read that plan.
The Go reader still recognizes the helper and gate hashes in historical
`mcpshka.coordinated-upgrade/v1` plans and the helper hash in historical
`mcpshka.release-plan/v2` provenance. New `mcpshka.release-plan/v3` companions
contain only image and source pins.
