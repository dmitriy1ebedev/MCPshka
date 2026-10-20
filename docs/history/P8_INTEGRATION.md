# P8 bounded Health integration

health_snapshot combines eight fixed read-only sources: control path, host
resources, allowlisted critical services, bounded container inventory,
jobs/workflow claim, canonical Knowledge Core, persisted search index health,
and the existing LANE healthd snapshot through the laned READ API.

Aggregate Health now includes a deterministic `state` and per-state `counts` for every fixed source: `degraded` takes precedence over `unknown`, then `stale`, then `ok`. `ok` is returned only when every sampled source is `ok`; malformed/missing evidence stays unknown. Counts and state remain consistent in cached responses and native MCP structured output. This is on-demand triage evidence, not continuous detection or release acceptance.

One collector is shared by native and cached-client routes. Concurrent callers
share collection; waiters honor cancellation. Cache TTL is 15 seconds, collection
deadline 16 seconds, source deadline 2 seconds, maximum probes 10, individual
data 4096 bytes and total response 16384 bytes. Responses own their copies.
SQLite GetContext preserves the caller deadline through the child process;
knowledge validation and workflow claim reads propagate context too.
There is no detached probe goroutine or additional polling daemon.

A cached response exposes capture time and age. Failure streaks are bounded,
in-memory consecutive samples; they reset on success and MCPshka restart.
UNKNOWN, stale data, missing index health, missing authority and allowlist
denials are visible, never implicitly healthy. Raw provider error strings and
LANE path details are not returned. Knowledge records are not returned or
exported. Health never rebuilds the index or changes its persisted receipt.

LANE currently supplies freshness-only evidence. A fresh healthd timestamp
does not establish a healthy network, so network_state remains unknown until
its path-state schema is explicitly interpreted. No confirm/full probes,
routing changes, service mutations or repairs occur.

Cached schemas can use exec_start with command mcpshka, arguments
["health-snapshot"], an allowed workdir, a retry key and no env/approval/plan
overrides. The in-process route returns a bounded sanitized receipt. It shares
the native cache and does not launch an executable.

Acceptance includes an isolated localhost HTTP fault after cache expiry,
single-flight, cancellation, immutable evidence, per-source timeout, total
output cap, error privacy, actual blocked SQLite read cancellation and native/
compatibility checks. These do not interrupt the production tunnel.

P8 is not fully DONE: continuous control-path detection has not been accepted,
LANE path interpretation remains pending, and production overhead must be
measured. An on-demand response only detects failure at the next collection;
31 seconds of cache plus collection allowance is not a promise to detect a
failure while no client is calling. No additional background monitor is implied.
