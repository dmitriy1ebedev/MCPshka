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

The historical CI cleanup race is fixed locally: cancellation now waits for the
actual job persistence completion. The specific regression passed 100 repetitions;
the full jobs package passed. The workflow YAML, shell syntax and safety guards
were checked locally. The new workflow has not run remotely. GitVerse connector
read reported an approval-policy error; no remote write or dispatch was made.
GigaIDE access, current-source transfer and result collection remain unverified.
GitHub/Codespaces and cloud Codex execution remain unconnected.

## Cost

Use only free resources. GitVerse CI is free with a private-repository allowance
of 500 minutes per month; actual account remaining time is unknown. GigaIDE uses
separate Cloud.ru compute, memory and storage allowances; the screenshot is not
proof of billing settings or unlimited free usage. Do not enable paid capacity.
See https://gitverse.ru/docs/cicd/docs/limits and the workspace billing settings.
