# Paired release admission through MCP

Use `release_apply` for MCPshka release cards. The Go broker checks the
sealed build and test receipts against protected main before it starts a
detached paired upgrade. The existing owner approval covers that exact
release. Check `release_apply_status` after reconnecting and retain the
operation ID when the outcome needs reconciliation.

## Candidate deployment

An authenticated operator can also deploy a prepared pair with
`project_deploy`. Use the versioned SHA-named controller candidate directly
under `/root/repos/mcpshka/bin`, the matching broker candidate and the
companion files produced by release preparation.

- `CANDIDATE.release-plan.json` uses `mcpshka.release-plan/v3` and binds the
  full SHA-256 of both candidate images, both installed images, the target
  and current versions, the source tree and digest, and the receipt SHA-256.
- `CANDIDATE.ci-receipt.json` binds both candidate images to verified CI or
  the sealed local executor evidence. Verify actual provider results before
  using CI evidence, including release, race, fuzz, build and ARM64 CGO.

The fixed broker worker verifies the pair and writes root-owned provenance
bound to the deployment ID and its immutable upgrade journal. The paired
upgrader checks exclusions and the disk reserve, keeps both previous
images, verifies health after restart and restores both images on failure.
Check `project_deploy_status` after reconnecting. Reconcile unresolved
operations using the original ID before retrying.

## Owner console release apply

If the chat approval route becomes unavailable, first reconcile the original
operation. Keep its retry identity and any unresolved permit. For the first upgrade from 0.27.1, follow the [0.27.2 bootstrap](releases/RELEASE_0.27.2.md). The installed owner
console path works for subsequent releases once the target is already protected main and both the
paired build and the exact GitHub CI test are independently sealed and fenced.
The CI evidence must include the successful ARM64 release check.

Before applying, verify the `phase_gate` and sealed test for that exact
commit, run and verify a backup of `state.db`, and confirm an independent H96
management connection. From the authorized local root console, run the
installed tool with the exact version, protected store, build permit and
test permit:

```text
/usr/local/libexec/mcpshka-broker release-owner-apply check VERSION STORE_ID BUILD_PERMIT TEST_PERMIT
/usr/local/libexec/mcpshka-broker release-owner-apply apply VERSION STORE_ID BUILD_PERMIT TEST_PERMIT
```

`check` verifies the root-owned evidence and returns the exact source and
image hashes. It leaves service and install state untouched. Run `apply`
once after confirming those hashes. It dispatches the same bounded root stage
unit and coordinated upgrade as `release_apply`. The coordinator preserves
both current binaries for rollback and writes the immutable upgrade journal.
The worker writes the release report with `origin=owner_console`. Only the
terminal successful journal plus the matching running version lets
`release_apply_status` return `INSTALLED`. The exact root-sealed CI evidence
is then available to `phase_gate`.

If a permit is still revoking, the protected main differs, a matching sealed
receipt is missing, or root apply already has history for this version, stop
and reconcile the original operation. Preserve the existing receipt. A
locally copied binary pair does not supply this evidence. Inspect status
after any lost reply. After installation verify the running version and both
hashes, broker/controller/tunnel health and restart counts, effective
`max_page_count`, TTL, and an ordinary MCP state write. Use the coordinated
rollback for a failed post-install check.

## Historical fence bridge (0.1.136, exact scope)

The human-authorized paired 0.1.134 transition completed successfully in
root-owned journal `b738d46dd7322e50e3768769fcd360a9`. One earlier
deployment, `1792159092900-1e327387d562`, has an immutable root fence
created while the previous gate/helper were installed. Replacing those binaries
must not erase or replay the historical UNKNOWN operation.

The root broker offers a read-only `historical-fence` verification for **only
that exact deployment**. It compares the original root-owned fence/receipt and
WebAuthn owner to hard-pinned release identities, the root-owned previous
gate/helper binary images, the currently installed gate/helper binaries, and the
root-owned terminal `SUCCEEDED` journal event with a later timestamp. Any
missing, aliased, modified, wrong-owner or mismatched evidence remains HOLD.
Successful proof means `FENCED_HISTORICAL_OUTCOME_UNKNOWN`, *not* success of
the original deployment. No root file is written, no approval widened, no
writer lease transferred, and no pending operation replayed.

The unprivileged controller accepts the bounded proof only over its existing
privileged broker socket and only with matching deployment, receipt, fence and
release-operation identities. Other deployments retain the strict current-gate
check and fail closed. The bridge is a temporary, exact-release compatibility
gate; future gate changes require a root-owned, version-independent signed
transition ledger with full replay and rollback acceptance. P4 independent OOB
access and general Face ID broker-maintenance admission remain separately open.

## Permanent historical retirement (0.1.146)

The old 0.1.124 receipt remains UNKNOWN and its original root fence is never
rewritten. The existing owner-authenticated `admin action=admin_session_retire_deployment`
operation can now seal that exact legacy operation into a private, exclusive,
fsynced root record, after rechecking the active administrative owner, current
controller SHA, deployment lock and complete historical root chain. No read-only
probe performs this migration. The existing bounded retirement worker and its
sandbox remain unchanged.

Once sealed, the broker returns `mcpshka.historical-fence-proof/v2` bound to the
original receipt, original fence and permanent retirement digest. It reads no
archived or installed installer images. The controller observes `retired=true`,
no remaining reconciliation action and zero unfinished deployments for this
retirement; it preserves the original outcome and audit identity. Closing the
administrative session does not revoke a completed nonreplayable retirement.

Missing, changed, aliased, writable, duplicate-field or partial retirement records
never authorize replay or overwrite. Reconcile the original request and root
record after a lost response. The original v1 bridge remains for the one-time
pre-migration compatibility path; changing installers before a verified permanent
record remains HOLD. Root evidence and approval policy are not removed.
# Retirement request rejection (0.1.147)

The fixed retirement V1 protocol requires a nonblank reason of at most 200 bytes,
without CR/LF/NUL or a leading dash. Validate it before allocating a mutation
receipt. These original broker checks run before worker launch.

An existing PENDING retirement with an exactly matching authenticated owner,
operation and payload fingerprint can be classified as rejected before execution
only when its reason violates those immutable V1 rules. SQLite compare-and-swap
records FAILED without invoking the broker. Conflicting, completed, valid UNKNOWN
or legacy file-backed records remain held. This is not a general error-to-FAILED
conversion and does not change deployment outcomes or fences.

`mutation_probe` reports `rejected_before_execution` only for this specific trusted
rejection marker; `retry_allowed` remains false. Inspect the rejection and resource
state before submitting a different corrected request. Never replay an UNKNOWN
deployment or use a new key to bypass a pending valid request.
