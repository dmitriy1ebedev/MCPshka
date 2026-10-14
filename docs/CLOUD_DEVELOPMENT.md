# Cloud development (0.1.108 preparation; not released)

H96 owns production policy, approvals and deployment. Cloud environments receive
reviewed code and checks only; never production credentials, Tailscale identity,
root broker authorization or deployment rights.

## GitVerse CI

The existing CI and historical runs are independent of GigaIDE Cloud workspaces.
The manual `.github/workflows/cloud.yml` runs a pinned, clean commit with one
of four explicit suites: release (existing full gate), extended race, bounded
fuzzing of the existing targets, or the existing ARM64/AMD64 lab cross-build.
The shared workflow resides in `.github/workflows`, a directory also supported
by GitVerse; provider execution remains unverified. GitHub token permissions are
read-only. Cross-build results are diagnostics, not production SQLite binaries. It requires an unprivileged runner; a root-only
runner is blocked rather than bypassing the test planner gate. Logs are limited
to 32 MiB; jobs to 30 minutes; report artifacts expire after three days. Checkout
does not persist credentials. Compiler caching does not cache passing verdicts.

Pass the exact remote commit as expected_sha. A moving branch, dirty checkout,
unknown suite or unavailable runner fails the gate. Cloud reports do not imply
H96 deployment or verification. Source changes are reviewed and integrated by
the H96 owner after results are collected.

## GigaIDE Cloud

The owner created a workspace on 2026-10-14 with 2 vCPU and 8 GiB RAM. The
supplied URL currently redirects an unauthenticated H96 client to GitVerse SSO.
A screenshot proves workspace creation, not agent authentication or current code.
The repository shown contains an older snapshot; verify its exact SHA before
running checks. Do not overwrite workspace changes or request passwords/tokens
in chat. Use an authenticated owner-approved access mechanism.

## Verified and blocked

The GitHub full release gate passed on 2026-10-14 in run 38607628845, job
116002472803: all four checks (Go tests, vet, race, native Python tests) exited
zero in 249.272 seconds of check execution. Tested checkout:
`bc0f4093f8adc0ae76261ea7dadb8efbc00c8c1c`; PR head:
`57895a90c43d260b140d650b7b6e7d1abde55523`. Its source tree
`b262c8b41eea29eddef533d09c4a463e30027d72` matches local commit
`b4ecffed5d6dbfebcb1119612e7be8a8c3f7280a`. Evidence:
https://github.com/dmitriy1ebedev/mcpshka/actions/runs/38607628845
and draft PR https://github.com/dmitriy1ebedev/mcpshka/pull/1.
Artifact 11917236297 SHA-256:
`bf2678fbf4d61ff125e33020449b84047584278086b18ee3b72686ab45bb6434`.
Artifacts expire; retain these identities and reconcile the current provider run
before trusting results for a later release SHA.

The historical jobs cleanup regression passed 100 repetitions; cancellation now
waits for actual persistence completion. Clean-runner failures were reproduced
and fixed by explicitly private terminal test directories and a pinned websockets
dependency installed outside the checkout. Runtime broker checks stay strict.
The native suite passed 61 tests locally. `cloud-results.py` validates the pinned
SHA, plan/check correspondence and exit codes; incomplete evidence is UNKNOWN.
Its report is UNTRUSTED and never authorizes production deployment.

Extended race, fuzz and cross-build dispatch remain unverified. GitVerse reads
work, but the attempted source write returned transport AccessBlocked; no new
GitVerse run is proven. GigaIDE authentication, current-source transfer and result
collection remain unverified. Codespaces and cloud Codex handoff remain unverified;
local Codex session IDs are not proof of cloud-provider task visibility. Production
remains 0.1.107, with 0.1.106 rollback; this cloud work is not deployed as 0.1.108.

## Cost

Use only free resources. GitVerse's CI limits documentation says 500 private
repository minutes, while its current Free pricing page advertises 2,000 minutes.
These published values conflict: use the account's Limits page as authority;
remaining quota is unknown until observed. GigaIDE uses separate Cloud.ru compute,
memory and storage allowances; a workspace screenshot does not prove billing
settings or unlimited free usage. Do not enable paid capacity.
See https://gitverse.ru/docs/cicd/docs/limits and
https://gitverse.ru/home/pricing/ and the workspace billing settings.

Copilot Free includes limited coding assistance; Copilot cloud agent requires a
paid Copilot plan and is excluded from this free-only deployment. GigaCode's
personal IDE product is advertised as free, while GitVerse Free advertises its
integrated AI assistant for public repositories and Pro for private repositories.
Do not make MCPshka public to obtain AI access. Private cloud-agent entitlement
and remaining AI quota must be proven independently before dispatch.
See https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/start-copilot-sessions
and https://gitverse.ru/features/gigacode/pricing/.
