# DIAG P0 — bounded privileged capabilities (staged contract, NOT ACTIVE)

Date: 2026-10-08. Scope: enable the existing DIAG release workflow to run entirely
through MCPshka, without granting the MCPshka service generic root, sudo, a
Docker socket, a user-selected executable or cloud-account credential access.

## Verified input

DIAG 0.1.1 sealed capsule currently exists at
`/var/lib/chatops/projects/diag/releases/.staging-0.1.1-0edfb8051b32/release-capsule-0.1.1.tar.gz`.
Its `STATUS` reads `SEALED`; the separate SHA256SUMS and MANIFEST list
four platform binaries. Capsule expected digest:
`53b7346e689f92c9170b7884bbeda90fcc27521dc5ab23fe44489f95036943a0`.
This does NOT establish iCloud Drive receipt, real Docker/Astra smoke or deployment.

## Trust boundary established in this commit

Rootbroker accepts only two NEW fixed families; they are **fail closed until the
root-owned helpers are installed and separately accepted**.

1. `diag-smoke` args: mode=one of `native`, `docker`, `astra`;
   version matches a numeric triple; lowercase 64-hex expected SHA256.
   Helper path pinned at `/usr/local/libexec/mcpshka-diag-smoke`.
2. `diag-release` args: `icloud-upload|deploy`, version, canonical artifact,
   lowercase SHA256. Upload path MUST be
   `/var/lib/chatops/projects/diag/releases/.staging-<version>-<12hex>/release-capsule-<version>.tar.gz`;
   deploy MUST use `diag-linux-arm64` from the same staging directory.
   Read-only `status` takes exactly a 32-hex durable operation ID.
   Helper path pinned at `/usr/local/libexec/mcpshka-diag-release`.

The broker enforces root-owned non-symlink executables with no group/world write,
limits total request/output/time, and still enforces PID-bound MCP service peer
identity. Validation does **not** authorize anything by itself. Neither helper
exists as an installed accepted production capability in this slice.

## Subsequent mandatory implementation gates

### Native / Docker / Astra smoke

Install root-owned immutable helper(s) through a reviewed privileged installer.
Use only pinned smoke entrypoints from an immutable verified DIAG release.
Never execute scripts out of a mutable Git working tree or staging area.
Verify full SHA256 and regular file/no symlink, sealed signature/manifest before
execution. Docker smoke must have a DIAG-only image/container prefix, a fixed
build context and Dockerfile, no host networking/privileged mounts/socket
inside the test container, hard 1-job concurrency, CPU/RAM/PIDs/runtime/output
limits and independent TTL garbage collection of only run-owned resources.
Astra smoke must distinguish real Astra target from Debian compatibility checks.

### Primary cloud storage: iCloud Drive (Google Drive excluded)

The user already keeps project repositories in iCloud Drive. The exact existing
repository root MUST be discovered and explicitly pinned before any upload;
never create a speculative folder or accept a caller-supplied destination.
Destination after that pin: <verified existing iCloud repository root>/DIAG/releases/<version>.
This is a **logical path**, not proof that it is mounted or accessible to H96.

There is currently no verified iCloud Drive connector/tool for ChatGPT and
no verified authenticated iCloud upload transport on the Linux host. Therefore
the iCloud upload action MUST remain unavailable (HOLD) until a supported
authenticated bridge is connected and tested. Do NOT silently fall back to
Google Drive, generic rclone remotes, arbitrary Apple ID automation, or
untrusted third-party session cookies.

Use a dedicated narrow sync bridge with explicit destination pin and
short-lived scoped credentials kept outside the MCPshka service. If a trusted
Apple device syncs the files, writing to its local iCloud Drive directory is
only STAGED, **not uploaded**, until the cloud confirms availability.
The bridge MUST prove both remote identity and exact content through an
independent remote read/hash or equivalent verified checksum receipt, with
bounded retries/backoff, single transfer, durable idempotent version+SHA
ledger, and an opaque object locator where the backend supports one.
A successful local copy or sync process exit is not DONE. No Apple identity,
session token or file contents should leak into logs or tool output.

### DIAG guarded deploy

Source is an immutable ARM64 candidate proven to belong to the sealed capsule.
Helper verifies SHA before read-only smoke; preserves rollback with verified
SHA; atomic replacement of `/usr/local/bin/diag` only (no generic sudo cp).
The detached watchdog survives MCPshka reconnect. Postdeploy verifies exact
version/hash and functional smoke; any failure invokes rollback and verifies
the previous version again. Do not mutate running `diagd` independently without
a separately accepted plan that preserves its service and rollback.

### Durable orchestration

Do not implement one giant privileged command. One DIAG run ID owns bounded
jobs for: build -> verify -> native/Docker/Astra smoke -> immutable seal ->
iCloud Drive upload -> independent cloud receipt verification -> guarded deploy ->
postdeploy health -> cleanup -> DONE. Persist each transition and evidence in
the MCPshka SQLite authority; a retry reconciles UNKNOWN before any mutation.
A DIAG lease is project-scoped. The workflow must not steal a lease merely
because it is old: require heartbeat expiry, owner PID+start-time mismatch and
no live bounded jobs or deploy transaction; atomically CAS-recover and audit.

### Production-health gate

Profile `diag-postdeploy` combines read-only Docker, DNS, LANE/VPN/Tailscale,
HA, host temperature/RAM/load/disk, DIAG version/hash and rollback readiness.
UNKNOWN and unavailable evidence are not PASS; each check has a bounded
timeout, structured outcome and reference to its evidence artifact.

## Acceptance before exposure

- Contract/adversarial tests; symlinks, path traversal, swapped artifacts,
  mismatched SHA, malicious manifest, mutable staging and unapproved scripts
  must fail closed.
- End-to-end privileged smoke on nonproduction first, then real Docker/Astra
  approved isolation, iCloud receipt verification, DIAG deploy + forced-failure
  rollback test, bridge reconnect, unrelated-services smoke.
- Protected core approval and operator rollback path accepted before installing
  root-broker/helper changes in production.

Current MCPshka production 0.1.60 and DIAG production remain unchanged by this
contract slice. P0 DIAG is NOT DONE until the above gates run successfully.
