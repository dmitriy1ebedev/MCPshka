# P11 integration contract (not ROADMAP DONE)

P11 provides a disposable read-only search projection in internal/searchindex. It does not create or migrate a knowledge database. P10 is the authoritative owner of records, updates, supersession and forget/delete.

## P10 adapter required

Implement searchindex.Source.Snapshot(ctx, maxRecords) over P10's authorized record enumeration. The adapter MUST enforce maxRecords and an upstream byte budget before materializing results; P11 validates 64 KiB per record and 4 MiB aggregate as a second defensive check. Return an error instead of silently truncating a snapshot. Populate ID, Source, Revision, Kind, Project, Artifact, Device, EvidenceRefs, Confidence and Timestamp from P10 metadata. Preserve P10 visibility/export policies. A source snapshot must be coherent and revision-pinned; partial reads must fail closed.

## Retrieval and reindex

Use Index.Reindex(ctx, source, maxRecords, maxBytes), then Index.Search(ctx, query). Reindex is deterministic (ID order + SHA-256 digest) and atomic on validation errors; Health returns readiness, count, byte size and digest. Search returns provenance with every hit and filters by kind/project/artifact/device. No embeddings, no network calls, no independent durable state.

## Known integration gates

A P10Source adapter is implemented against knowledge.Store.SnapshotExported, but runtime wiring, capability/redaction review, production Health exposure and end-to-end acceptance remain separate integration gates. Add integration tests for supersession/forget, visibility, source revisions and large-stream rejection. Do not expose the API as an MCP tool until capability and redaction review.
