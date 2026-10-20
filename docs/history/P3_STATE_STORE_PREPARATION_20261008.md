# P3 state-store preparation — 2026-10-08

P3 is IN PROGRESS. This is an offline migration harness, not production activation of a new store.

## Implemented and checked

`packaging/lab/state_store.py` snapshots a quiescent legacy-state copy into SQLite WAL, migrates schema 1 to 2 and back transactionally, and restores exact file bytes into a new destination. Schema 1 stores path, payload and SHA-256; schema 2 adds payload size. The harness refuses live `/var/lib/mcpshka` paths, symlink paths, non-regular files, changed file contents, unsafe record paths, unknown schemas, existing targets and corrupt records. Limits: 64 MiB total payload, 10,000 files/directories, five-second SQLite lock wait, 15-second SQL progress deadline. Payloads and errors containing state are never printed. Database and restored files are private. Job `.home` tool caches are excluded.

Run tests with `python3 -B packaging/lab/test_state_store.py`. Four tests pass, covering round-trip bytes across migrations, secret-free summaries, permissions, symlinks, resource limits, existing-target preservation, payload corruption, path escape and unknown schema refusal.

An offline copy of this session's three completed bounded MCPshka jobs (nine files, 3,152 bytes) passed snapshot, migration 1→2→1 and restore with exact byte comparisons.

## Encryption and off-node evidence

Existing host configuration contains a `gdrive` rclone remote and three root-authorized SSH Ed25519 public keys. No working pre-existing GPG encryption key was found. The official age CLI supports SSH recipients: https://github.com/FiloSottile/age#ssh-keys . A temporary extraction of Debian's age 1.2.1-1+b5 package was used without installing or changing host services. Its package SHA-256 matched the configured Debian package index: `fe47ef562669efb16098e8be67300d7c181c59336f71806e94d14e4dcfa4324d`.

The fixture was encrypted to the three already authorized administrator public keys; no new private key or password was created. Decryption used the existing server identity by file reference, with no key material printed. Private keys are not uploaded. Future recovery must retain a decrypt-capable private identity independently of this host; possession of an SSH authorization alone does not prove long-term key retention.

Drive folder: https://drive.google.com/drive/folders/1dmGZnMvzAWIfOmBeYmOHq6-CmWb67wUg . Private encrypted test fixture: https://drive.google.com/file/d/1XKSj6VL1XBCAu-o2_-NkDbJMUKQ40Od9/view . Size: 12,720 bytes. This is a small test fixture, not a complete production-state backup.

The existing rclone shared-client profile receives HTTP 403 on root/name listing. Supplying the verified folder ID enabled upload; `rclone backend copyid` with the observed file ID enabled download without name listing. The connected Google Drive connector independently confirmed the file exists and is not shared. Downloaded ciphertext matched the upload's SHA-256; decrypted database matched the source; clean restoration reproduced all nine original files exactly. No duplicate retry uploads were made.

## Native runtime-store preparation

The `internal/statestore` backend uses the existing fixed `/usr/bin/sqlite3`
CLI with SQLite WAL, private files, atomic insert and compare-and-swap,
SHA-256 validation, a five-second process deadline, a 64 MiB database ceiling
and bounded records/output. SQL containing state is sent through stdin.
Safe CLI mode, disabled trusted schema and exact schema-column checks reject
injected triggers and filesystem functions. Schema 1 and 2 are supported.

An explicit `idempotency.NewWithDatabase` adapter selects SQLite as the sole
record authority. It never falls back to, or mirrors, legacy JSON. Tests cover
concurrent inserts, restart durability, stale compare-and-swap, corruption,
unknown schema, symlinks, schema 2 and injected triggers; idempotency tests
cover replay and deliberate legacy-data import. Runtime activation remains
pending migration and rollback acceptance; the server still uses its existing
store by default.

## Remaining P3 work

- Registration audit: existing `project_deploy`, staged network, service and Docker action tools already require request idempotency keys. `exec_start`, `fs_patch`, project jobs and lease operations retain optional legacy keys; `approval_request` needs request deduplication; `job_cancel` needs a declared natural-key contract and irreversible-action handling. A declaration alone must not disguise these gaps. Bind every declared probe/recovery/before-after obligation to actual handlers, then enable registration rejection only after coverage and compatibility tests.
- Wire a single authoritative SQLite store into runtime jobs, approvals, leases, idempotency and deployment state; avoid authoritative dual writes. Preserve audit and output-artifact semantics.
- Define a version-pinned migration/rollback activation plan, including older rollback binaries' compatibility with migrated state.
- Add production backup/export and restore using explicitly pinned recipients and the verified folder; do not rely on broad Drive name listing.
- Register mutation contracts with actual idempotency, probe, recovery, bounded output and before/after evidence; reject missing contracts at registration.
- Validate full production-state migration and restore on an isolated copy, then build from committed source, deploy through the guarded helper, reconnect and perform production acceptance before P3 DONE.

P0 VPS acceptance remains deferred. Production is 0.1.55 with rollback 0.1.a.54; see ../releases/RELEASE_0.1.55.md. P2 acceptance remains valid.
