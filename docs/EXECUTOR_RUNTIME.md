# Isolated executor runtime

The privileged controller stores permits, launch identities and results in root-owned SQLite.
A permit schedules one fixed transient unit. Source, generation and execution identities
are pinned before scheduling; an unresolved launch remains HOLD.

Two bootstrap profiles exist. Only a local root administrator can prepare them:

* `executor-prepare-canary BOOTSTRAP_ID`: fixed fork-writer isolation regression.
* `executor-prepare-test BOOTSTRAP_ID REPOSITORY COMMIT internal/PACKAGE`:
  committed read-only Go package tests. This copies regular Git blobs into a private
  snapshot, including go.mod/go.sum. It excludes shared Git metadata and rejects
  symbolic links, hard links and unsupported Git modes. Snapshot preparation is
  bounded to 10,000 files and 64 MiB. Its digest is verified before execution.

The test profile mounts its source read-only. Writable /tmp and /run are separate
tmpfs mounts capped at 256 MiB and 16 MiB, with a 512 MiB cgroup memory ceiling.
No network, host credentials, broker socket or authority storage reaches guest code.
Offline leaf packages work immediately; missing dependencies fail explicitly.
There is no package installation, writable source export or production deployment.

The existing MCP `exec_start` compatibility route accepts fixed identities:

```
command: mcpshka
args: [executor-canary, launch|status|canary-fence, PERMIT_ID, LAUNCH_ID]
```

Use a distinct durable idempotency key for each intended operation.
An accepted launch is LAUNCH_INTENT, not a successful test.
After a test process exits, the root worker saves a bounded result with exit code,
untrusted output and process identity. Status remains EXITED_UNFENCED.
The registered trusted leader stays alive for fencing, within the unit deadline.
A separately verified fence drains the exact cgroup and changes the visible result
to SUCCEEDED or FAILED. A result receipt never substitutes for fence evidence.
Results survive controller restart. Unknown operations require reconciliation.

These test permits do not transfer a project lease or authorize a project writer.
Administrative lease transfer and legacy writer fencing remain HOLD.

The local root operator can prepare a private bare Git store with
`mcpshka-broker executor-prepare-repository REPOSITORY_ID`. The ID is exactly
32 lowercase hexadecimal characters. The approved installer must first prepare
the fixed root-only parent `/root/repos/mcpshka-controlled` and executor authority.
The constructor journals creation and returns the sealed storage identity;
replay verifies that identity and never adopts an existing unknown directory.
It creates no worktree and grants no worker, integration or cleanup permission.
There is no MCP route for this operator action.
