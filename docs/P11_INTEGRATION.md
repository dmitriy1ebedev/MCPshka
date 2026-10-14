# P11 — search integration
KnowledgeSource adapts one coherent, revision-pinned P10 projection. P10 remains the only durable knowledge authority. The adapter retains source, provenance, confidence, freshness, timestamp and evidence references; superseded records are excluded from active retrieval.

Index.Reindex deterministically sorts IDs and computes a digest before publishing a complete immutable in-memory projection. Record/aggregate/output/query budgets and context cancellation are enforced. Search ranks lexical matches and filters kind/project/artifact/device. Results carry provenance. Every search checks the fresh authoritative source revision before and after; forget/update invalidate stale projections.

Native knowledge_search and search_reindex expose retrieval/reindex; index_health stores only digest/count/size/revision metadata in searchindex/v1/health. No persistent text index, second knowledge store, embeddings or remote model calls. Cached clients use the bounded knowledge compatibility route. Query and body facts are not retained in receipt argv or disk stdout.

Tests cover reproducible cold reindex, immutable evidence, stale-source rejection, private fields, forget and supersession. Aggregate Health wiring belongs to P8; P11 remains NOT DONE until that gate and production acceptance are verified.

Merged P11 hardening retains the canonical SQLite store and metadata export opt-in. P10Source uses a coherent bounded revision-pinned exported snapshot; it cannot bypass private metadata, credential redaction, forget or supersession. Reindex additionally requires record revision and timestamp. Retrieval readiness and deep-copy capture share the same index lock.
