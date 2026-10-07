# MCPshka v2 — Reality Baseline

Date: 2026-10-07
Roadmap: Battle Roadmap v2
Scope: H96 production reality and v1 → v2 migration checkpoint.

## Git / production

- Repository: `/root/repos/mcpshka`, branch `main`, single worktree.
- Git remote `origin`: private GitVerse repository; SSH push verified.
- GitVerse is a snapshot mirror, not the authoritative history: local `main` keeps full history; remote `main` is published only as one parentless commit via `packaging/gitverse/push_snapshot.py` using `--force-with-lease`.
- v2 adoption commit: `f45e1ed`.
- Initial v2 P0 checkpoint commit: `da51569`.
- Production: `0.1.a.46`.
- Production binary SHA-256: `08b39ebb15ccd8caa8cf0be71c022b3011f1081ac20267ff4860d42ff0e8ffd9`.
- Rollback candidate: `0.1.a.45`.
- Rollback SHA-256: `5adeafb7294378ff0dc4269ce6863aebab8ffe4169ff586262ccaf6b2f14016d`.
- Production verify: service active, tunnel active/ready, health endpoint reports 0.1.a.46, DNS and outbound HTTPS checks pass.
- Candidate cleanup complete: only 0.1.a.46 and 0.1.a.45 retained; no candidate-state directories.

## Capability reality

Production battle smoke passed on 0.1.a.46:

- tool surface: 50 tools;
- idempotency retry reuse;
- single-writer project lease + token release;
- `UNTRUSTED` labels on fs/git/journal evidence outputs;
- filesystem read/hash/atomic patch and symlink containment;
- bounded artifact range and bounded job output;
- process observation, job cancel and timeout;
- project detection;
- Docker side-effect check: 11 running containers unchanged;
- service health;
- auth registry: `/etc/mcpshka/auth.json` is regular `0600`, stores digests without plaintext token fields, anonymous `/mcp` returns `401`, and the active tunnel credential remains authorized;
- identity capability policy: credentials carry `reader`/`operator` roles plus exact tool scopes or `*`; readers cannot call mutating tools; all MCP tool registration routes through the authorization wrapper.

Full Go test suite passed before the 0.1.a.46 deploy; isolated HTTP capability acceptance proved reader allow, scope denial, and role denial before production activation.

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

## H96 accepted steady-state baseline

Sampling method: 15 seconds settle after build activity, then a 60-second window at 5-second intervals with no parallel build or mutation. The sampler itself stayed around 7 MiB RSS with negligible CPU.

System baseline:

- 4 CPU cores; CPU idle mean 63.86%, minimum 52.90%, maximum 71.46%;
- load1 mean 1.47, maximum 1.82, end 1.27; load5 end 2.23; load15 end 2.62;
- RAM: 3763.56 MiB total; MemAvailable mean 1320.02 MiB, minimum 1304.78 MiB;
- swap: 5977.77 MiB total, 3782.87 MiB free at end;
- temperature: mean 57.54 °C, maximum 59.6 °C;
- disk free: 6.08 GiB.

Tracked host processes over the same 60-second window (CPU is percent of one core):

- MCPshka: 0.63% CPU, 22.48 MiB RSS;
- tunnel-client: 0.53% CPU, 26.66 MiB RSS;
- LANE health: 28.27% CPU, 53.34 MiB RSS;
- `laned`: 10.18% CPU, 39.82 MiB RSS;
- `laned.api_server`: 0.03% CPU, 25.92 MiB RSS;
- Home Assistant process: 6.82% CPU, 275.53 MiB RSS;
- dockerd: 0.93% CPU, 51.80 MiB RSS;
- mosquitto/go2rtc/TorrServer/Matter host processes remained stable throughout the window.

Bounded Docker resource snapshots immediately after the baseline:

- homeassistant: 5.76% CPU, 386.8 MiB;
- zigbee2mqtt: 0.01% CPU, 91.12 MiB;
- mosquitto: 0.08% CPU, 2.62 MiB;
- go2rtc: 0.01% CPU, 9.14 MiB;
- torrserver: 0.02% CPU, 346.4 MiB;
- matter-server: 0.00% CPU, 30.46 MiB;
- watchtower: 0.00% CPU, 5.47 MiB.

This establishes the P0 measurement baseline. The notable background consumer is LANE (`health.daemon` + `laned`), not MCPshka. Final admission/alert thresholds are derived from this baseline and remain a separate policy decision/enforcement task; the measurement itself is accepted.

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

The first combined run hit its bounded wall timeout after ARM64 had completed. Reality was reconciled, the finished ARM64 binary was verified, no compiler processes remained, stale temp output was removed, and the harness was changed to support per-architecture runs instead of blindly retrying both builds. External GitVerse CI is active. The first push run for commit `50d75c8` completed successfully with `go test ./...` plus separate ARM64 and AMD64 build jobs.

## Local rollback stand

`packaging/lab/rollback_stand.py` uses a temporary install root, temporary state and an alternate loopback port. It never replaces or stops production. Accepted sequence:

- initial stand: `0.1.a.46` health PASS;
- rollback: atomic replace to the actual production rollback binary `0.1.a.45`, health PASS;
- forward recovery: atomic replace back to `0.1.a.46`, health PASS;
- production before/after: `0.1.a.46`.

The tested SHA-256 values match the production/current and rollback candidates recorded above. This accepts the rollback release for P0 while leaving full updater/systemd/canary rollback semantics to later survivability/packaging acceptance.

Canary discovery on 2026-10-07 found one online external Linux peer in Tailscale, but TCP/22 was unavailable and no other SSH-accessible VPS endpoint was exposed by the existing control-plane/LANE public runtime state. GigaIDE Cloud was evaluated as an optional external dev/debug workspace, but it requires Cloud.ru account/offer activation and is not currently accepted as a privileged destructive-fault canary.

## P0 acceptance still open

1. Establish a reproducible netns/VM + canary environment for destructive/remote fault injection.
2. Re-run the required fault scenarios against that stand and validate recovery semantics, not only fault reproduction.
3. Fix final H96 admission/alert budget thresholds from the recorded baseline and enforce them in the later Health/Resource Discipline layers.
4. Establish/verify independent OOB management paths required by v2 (implementation belongs to P4).

Production H96 must not be used as the destructive fault-injection stand.
