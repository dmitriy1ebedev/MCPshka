# P3 runtime migration and backup

A private `state.mode` marker selects exactly one authority. `sqlite-v1`
selects `state.db`; invalid markers, missing databases, unknown schemas,
corruption and injected schema objects fail closed. There is no JSON fallback.

SQLite records cover jobs' metadata, approvals, leases, idempotency,
deployment status and backup receipts. Job output, tool HOME caches,
append-only audit and deployment/configuration files keep their filesystem
semantics. Output and audit are artifacts, not competing metadata authorities.

The guarded self-deploy helper activates SQLite only for a candidate
advertising `state-store-support`. It stops MCPshka, imports/validates a
quiescent snapshot, publishes the authority marker, then starts the new
binary. For a legacy rollback, it stops the service and exports latest
records before dropping the marker and starting the older binary. Stale
legacy records move to private recovery material. Originals remain available
until a separate authorized cleanup. Export/migration failure never permits
starting an older binary against stale records.

`packaging/native/state-store.py` provides bounded administrative
activate/deactivate/status/export/migrate commands. Live authority changes
require a stopped service. Schema 1↔2 preserves payload bytes. A production
copy of 2,337 records (2,114,988 payload bytes) passed both migrations,
byte-exact restore into a fresh destination and latest-state legacy export.
Tests also cover transaction-process death, corrupt payload, unknown schema
and symlink rejection. Recovered active jobs become failed and are never
relaunched automatically.

`state_backup` creates a resource-limited worker with a deterministic backup
ID, a consistent SQLite snapshot and bounded output/audit artifacts. age
recipients, existing decryption identity and private Drive folder are pinned
in a root-only profile. Credentials and private keys never leave the host.
Each upload has one attempt; a lost response is UNKNOWN. `state_backup_status`
probes a durable receipt. The worker downloads ciphertext, verifies hashes,
decrypts and restores into a fresh isolated directory before accepting it.
`state_restore_verify` repeats that check and never overwrites live state.
Administrative activation of a recovered store is a separate stopped-service
operation; MCP does not offer an unguarded live restore.

The broker exposes only start/probe/restore with a fixed hex backup ID; it
accepts no destination, key path, shell or worker command. UID/MainPID binding
and NoNewPrivileges stay enforced. Source/native helpers and broker changes
must be installed from the reviewed committed snapshot before deployment.

Drive upload protocol: [Google's official multipart upload documentation](https://developers.google.com/workspace/drive/api/guides/manage-uploads).
