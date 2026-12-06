# Durable cloud task journal — staged acceptance

The legacy observation journal described here remains compatible. C1 adds a
separate SQLite dispatch namespace and Face ID tools; see
[CLOUD_AGENTS.md](CLOUD_AGENTS.md) for their states and admission boundaries.

This layer extends cloud-agent observations with a bounded SQLite WAL ledger,
reusing MCPshka's existing `statestore.DB` and its atomic CAS/PutIfAbsentBounded
operations. The cloud PR must include a minimal `PutIfAbsentBounded` method on
GitHub until the newer state-store branch is integrated; do not copy unrelated
protected-release changes into this feature branch. It is deliberately not a second Git or deployment authority.

- `cloudtasks.Stage`: pin task ID, provider, repository, source-content SHA-256
  and stable request ID, before a future authorized external dispatch.
  Repeated identical plans are idempotent; conflicting identities HOLD. A
  separate bounded request-ID claim prevents two task records from reusing one
  external dispatch identity, and reads verify that durable claim.
- `cloudtasks.Observe`: save a provider task ID and untrusted status with
  bounded event ID, monotonic CAS revision and exact source match. Immutable
  bounded event-ID fingerprints prevent historical replay after later updates;
  the last event is independently checked on every read. Identical retries
  interrupted before the local CAS may complete safely. A terminal status
  cannot silently return to running. Foreign worker IDs, stale revisions,
  conflicting event reuse and missing evidence HOLD.
- `cloud_task` with `action=status` or `action=list`: read-only access to the
  existing SQLite state authority. They never return task instructions,
  credentials, provider-derived source code or deploy permissions.
- Capacity is capped at 64 staged tasks and list/read results at 20. No
  unbounded cloud polling, process spawning, mutation or network access occurs.

**Security boundary:** an observed `completed` state is always UNTRUSTED.
Neither the journal nor a cloud coding worker can approve a release. Future
authenticated provider adapters must verify event origin and task identity,
then compare immutable Git SHA/source digest, PR/review and trusted CI artifact
provenance, before the guarded deployment policy can be considered.

The write methods are implemented for independent unit and future adapter
integration, **not exposed as mutating MCP tools**. Adding such tools requires
full mutation contracts, before/after probes, dedicated review and no bypass of
Codex/local writer leases or protected-core security gates.

Acceptance: replay, changed-payload collision, wrong digest, stale revisions,
foreign identity, capacity, concurrent CAS and reopen/recovery tests; target Go
package and full GitHub RELEASE. No production installation under this PR.
