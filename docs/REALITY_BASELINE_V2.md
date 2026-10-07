# MCPshka v2 — Reality Baseline

Date: 2026-10-07
Roadmap: Battle Roadmap v2
Scope: H96 production reality and v1 → v2 migration checkpoint.

## Git / production

- Repository: `/root/repos/mcpshka`, branch `main`, single worktree.
- v2 adoption commit: `f45e1ed`.
- Initial v2 P0 checkpoint commit: `da51569`.
- Production: `0.1.a.41`.
- Production binary SHA-256: `52c55c7b1844b20966be63f75a35511675aaac049a234b68183dc145f610cef5`.
- Rollback candidate: `0.1.a.40`.
- Rollback SHA-256: `3e8e33dccf4951dd535aed416d1b4e8a53bd6b1f8762c5a514a617cd1b03f8b5`.
- Production verify: service active, tunnel active/ready, health endpoint reports 0.1.a.41, DNS and outbound HTTPS checks pass.
- Candidate cleanup: only 0.1.a.41 and 0.1.a.40 retained; no candidate-state directories.

## Capability reality

Production battle smoke passed on 0.1.a.41:

- tool surface: 50 tools;
- idempotency retry reuse;
- single-writer project lease + token release;
- filesystem read/hash/atomic patch and symlink containment;
- bounded artifact range and bounded job output;
- process observation, job cancel and timeout;
- project detection;
- Docker side-effect check: 11 running containers unchanged;
- service health.

Full Go test suite for the 0.1.a.41 source passed before deploy.

## Jobs / state

- Durable job metadata exists under `/var/lib/mcpshka/jobs`.
- Snapshot: 976 job records; 900 done, 48 failed, 16 cancelled, 11 timed_out; only the current inspection job was running.
- Terminal jobs older than 24 hours: 0.
- Oldest finished job at sample time: ~20.5 hours.
- Stored job metadata/output: ~1.7 MiB.
- Reaper defaults: 10 minute interval, 24 hour retention.
- `.home` is a state helper directory, not a malformed job.

## Legacy / artifacts

- No live `remoutka` runtime/state/config/binary path was found in checked MCPshka locations.
- The only remoutka-named object is the intentional migration script.
- No repository `.tmp` files or `candidate-state-*` directories were found.

## Control paths

- Primary verified management path: `openai_tunnel`.
- Local loopback: ready and verified, but not an independent external recovery path.
- Tailscale transport: online, but no direct MCP management endpoint is configured; therefore not a verified management backup.
- LAN transport: not a verified management path.
- Verified external backup management paths: **0**.
- LANE is authoritative for this node.
- MCPshka reports rollback readiness and healthy emergency state.
- LANE has no active staged transaction at baseline time.

This is a P0/P4 gap: v2 requires independent OOB paths; current production does not yet prove them.

## H96 production steady-state sample

This is a production steady-state sample, **not yet the accepted idle baseline**:

- RAM: ~3.68 GiB total, ~1.45 GiB available at point sample.
- Disk: ~56.4 GiB total, ~6.25 GiB free.
- CPU temperature: ~54 °C at point sample.
- 30-second vmstat sample after build/deploy work: CPU idle across six interval samples 56%, 59%, 68%, 70%, 74%, 65% (mean ~65% idle).
- Swap allocated at sample time: ~2.14 GiB.
- Battle smoke confirmed the 11 running Docker containers were unchanged before/after its checks.

The formal idle/resource budget remains open until a longer quiescent baseline with neighbour-service measurements is accepted.

## Local fault harness

`packaging/lab/fault_lab.py` passed three isolated scenarios without touching production state:

- drop a loopback-only test transport;
- kill an isolated test instance of `mcpshka`;
- reproduce real kernel `ENOSPC` through `/dev/full`.

Production `/healthz` returned HTTP 200 before and after the run. This validates the harness mechanics, but does **not** replace the remote/canary acceptance required below.

## Local build matrix

`packaging/lab/build_matrix.py` cross-builds Linux targets sequentially with `CGO_ENABLED=0` and `GOMAXPROCS=2`, validates the ELF machine type and removes temporary binaries by default. Verified locally:

- ARM64: `EM_AARCH64=183`, build/ELF verification PASS;
- AMD64: `EM_X86_64=62`, build/ELF verification PASS.

The first combined run hit its bounded wall timeout after ARM64 had completed. Reality was reconciled, the finished ARM64 binary was verified, no compiler processes remained, stale temp output was removed, and the harness was changed to support per-architecture runs instead of blindly retrying both builds. External CI integration remains open.

## P0 acceptance still open

1. Restore `0.1.a.40` on a non-production stand and verify forward recovery to `0.1.a.41`.
2. Establish a reproducible netns/VM + canary environment for destructive/remote fault injection.
3. Re-run the required fault scenarios against that stand and validate recovery semantics, not only fault reproduction.
4. Wire the verified ARM64/AMD64 build-matrix harness into external CI for the v2 acceptance path.
5. Capture and accept the H96 idle/resource baseline and budgets.
6. Establish/verify independent OOB management paths required by v2.

Production H96 must not be used as the destructive fault-injection stand.
