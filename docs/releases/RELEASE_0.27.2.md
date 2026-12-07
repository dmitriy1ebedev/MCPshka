# MCPshka 0.27.2

The Go broker now checks, installs and rolls back the paired controller and
broker images. It verifies the current and candidate SHA-256 pins, takes the
deployment and automation locks, and checks disk reserve before making
backups. It restarts the required services, checks health and verifies the
running broker image. On failure it restores both binaries and records the
result in the root audit at `/var/lib/mcpshka-executor/coordinated-upgrades/<operation-id>/`.
An upgrade reuses the configured state store and authorization registry.
A fresh host uses the native packaging bootstrap to initialize them.

## First installation from 0.27.1

The 0.27.1 broker expects installer scripts in the target commit. To make
the first transition, run the verified **0.27.2 broker** from an authorized
root console with a management connection independent of MCPshka. Confirm
protected main, the sealed paired build and full GitHub CI evidence including
the ARM64 release check. Verify the state database backup before proceeding.

Use the broker from the root executor's sealed build directory. Set
`EXPECTED_BROKER_SHA256` to the full broker hash from the verified receipt.
`STORE_ID`, `BUILD_PERMIT` and `TEST_PERMIT` identify that same sealed release.

```sh
set -eu
umask 077
stage=$(mktemp -d /root/mcpshka-0.27.2.XXXXXXXX)
artifact=/var/lib/mcpshka-executor/release-artifacts/$BUILD_PERMIT/broker
printf '%s  %s\n' "$EXPECTED_BROKER_SHA256" "$artifact" | sha256sum -c -
install -o root -g root -m 0700 "$artifact" "$stage/mcpshka-broker"
printf '%s  %s\n' "$EXPECTED_BROKER_SHA256" "$stage/mcpshka-broker" | sha256sum -c -
"$stage/mcpshka-broker" release-owner-apply check 0.27.2 "$STORE_ID" "$BUILD_PERMIT" "$TEST_PERMIT"
"$stage/mcpshka-broker" release-owner-apply-worker 0.27.2 "$STORE_ID" "$BUILD_PERMIT" "$TEST_PERMIT"
```

The worker checks the same sealed evidence and starts a detached systemd
unit. Keep the staged broker until the operation reaches a terminal state.
Use `release_apply_status` or the broker's
`coordinated-upgrade --version 0.27.2 --status` from the independent console.
Preserve the operation ID and inspect the journal on `UNKNOWN_HOLD`. Once
0.27.2 is installed, subsequent releases use the normal `release_apply`
authorization flow.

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
