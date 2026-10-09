# P10 portable knowledge core (integration contract)

The package `internal/knowledge` is an AI-independent, durable, file-backed source of truth. Use `Open(path)` with an application-owned directory; no production file is created by package import. Records require ID, kind, source, scope, timestamp, provenance, and fields. Supported operations: Add, Inspect, Update, Supersede, Forget, Search, Export and Import.

Limits: 64 KiB per record, 4 MiB per store, 10,000 records, 100 search hits. Changes are written to a same-directory 0600 temporary file, fsynced, and atomically renamed. Export is explicitly opt-in per field; secret fields are never exported. Forget removes matching evidence/provenance descendants.

For P11, build an adapter over authorized P10 records, preserving field visibility and supersession. Do not create a second durable knowledge database. Before exposing this package through MCP tools, add authorization, export policy enforcement for metadata, backup/recovery, provenance trust checks, cold-start infrastructure question fixtures, and bounded streaming retrieval.

This branch is an isolated P10 prototype and is **not** production-ready or ROADMAP DONE. Integration into main belongs to the primary executor.
