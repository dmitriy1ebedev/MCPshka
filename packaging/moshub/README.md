# MosHub snapshot adapter — initial fail-closed integration

## Purpose and current status (2026-10-16)

MosHub is a **secondary independent** build/scanning host. GitHub remains the
verified release gate and production authority. A MosHub snapshot is a
*parentless commit of the approved Git main tree*, not a history mirror, and is
published under an immutable branch `mcpshka-snapshots/<source SHA>`. Existing
MosHub main is never overwritten. All remote data is UNTRUSTED until verified.

Current live observations from the H96 host:

- TLS endpoint reachable; unauthenticated `/api/v4/version` => HTTP 401.
- `/projects/my` redirects to login without an authenticated session.
- Git remotes named `github` and `origin`; there is no MosHub remote.
- Verified MosHub namespace, private repository, API credential, SSH key and
  known-host fingerprint are **missing / UNKNOWN**. No push has taken place.
- Native Codex, Claude Code and GigaChat integration are separate AI-provider
  tasks; this MosHub adapter is a Git/CI mirror, not a model provider.

## Setup gate (owner-authenticated, one time)

1. Through <https://hub.mos.ru/projects/my>, sign in with Mos ID and create a
   private repository for MCPshka. Do not put secrets or runtime data in it.
2. Verify the real SSH clone URL, API v4 compatibility, project namespace and
   **private** visibility; if the provider differs from GitLab's API schema,
   adapt and test the provider contract. Do not assume a GitLab API because
   unauthenticated `/api/v4/version` returns 401.
3. Provision a dedicated write-limited deploy key and API token using a
   reviewed credentials flow under `/var/lib/mcpshka/moshub/`. Files are
   owner-only mode 0600: `id_ed25519`, `known_hosts`, `api_token`,
   and `project` (namespace/name, no URL or embedded credential). Obtain
   the SSH host-key fingerprint from a trusted independent channel before
   pinning it. MCPshka must not disclose credential contents in MCP output.
4. Verify authenticated private visibility via API, then an exact ref
   conflict/read-only check; only after that attempt one idempotent snapshot
   publication from a clean Git main tree.
5. Check remote ref SHA and source-tree equality, CI job status, scan results,
   latency, quota and retention. No Git/MosHub reported success counts as a
   release gate until authenticated CI and artifact provenance are integrated.

## Tool behavior

`python3 -I packaging/moshub/snapshot.py plan` is read-only and reports
source HEAD/tree/ref and missing setup prerequisites (no secret material).

`python3 -I packaging/moshub/snapshot.py publish` fails closed unless private
project identity is authenticated, the dedicated SSH identity is isolated,
host keys are pinned, and the tracked main tree is clean. It creates only a
new content-bound branch and uses an **empty expected-ref lease**, never a
force update of an existing branch. On lost results reconcile `ls-remote`
against the same ref; do not create a new task or replay an UNKNOWN blindly.
No destructive cleanup of existing remote branches is implemented.

Offline tests: `python3 -I packaging/moshub/test_snapshot.py`.
No production Git credentials or secrets are required for tests.

## ROADMAP dependencies

P26/P30 distributed providers: provider admission, receipt journaling,
signed source/tree identity, independent SAST/SCA job(s), quota observation,
API/SSH credential lifecycle, authenticated CI status and cleanup retention.
P7/P12: owner-bound durable task, idempotency and UNKNOWN reconciliation.
Never use MosHub as a substitute for P4 OOB management connectivity.
