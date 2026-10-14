# Bounded test tiers

Run `python3 -I -B packaging/native/test-plan.py FAST` to inspect the plan.
Add `--run` through an unprivileged managed job to execute it. The builtin
MCPshka project profile exposes `fast`, `integration`, `release`, and `production`.

FAST selects changed Go packages and their transitive consumers, including test
imports. Unknown Go changes and packaging contracts conservatively select all Go
packages. Native helper changes run all native contracts. Each step reports why it
runs. INTEGRATION adds vet for the selected Go packages.

RELEASE requires a clean commit and runs all Go tests, vet, the existing targeted
race gate, and all native contracts. It does not replace protected root acceptance,
security review, reproducible candidate validation, or guarded deployment gates.
PRODUCTION invokes the installed production verifier on H96.

Go tests retain `-p 1` and disable test-result caching with `-count=1`.
Compilation uses Go's content/toolchain/flag keyed cache. The plan reports an
input fingerprint covering source, toolchain, and environment without exporting
environment values. Command reports include duration, CPU, peak RSS, and IO blocks
when GNU time is available. Timeout or interruption terminates the command group,
including descendants left behind by a completed leader.

The fuzz targets cover MCP objects, mutation retry keys, scope recovery evidence,
ROADMAP serialization, and queue recovery transitions. Normal tests execute their
regression seeds. Prolonged fuzzing, extended race, chaos, and load campaigns belong
on an isolated cloud runner; local tiers do not enable them. Cloud execution and
overall before/after performance validation remain pending.
