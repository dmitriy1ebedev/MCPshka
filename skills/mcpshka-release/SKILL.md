---
name: mcpshka-release
description: Use when releasing MCPshka from chat, self-updating, or recovering a deployment timeout.
---

# MCPshka release from chat

Use installed native tools; inspect tool schemas once. Hooks provide lifecycle hints, not approval or job ownership.

1. Read project_context once. Reconcile existing jobs, leases and deployment before writing.
2. Implement the scoped ROADMAP/task change; test, review, commit.
3. Ship the branch: the release queue runs integration, public CI, release_build_prepare, release_local, release_apply (Face ID) and project_verify. Poll `ship action=status version=<new>` about every 60 s; a refusal names the failed check and the next step.
4. Manual fallback when the queue holds: release_build_prepare until SEALED, release_local one step per call until STAGED, then release_apply (or project_deploy with the STAGED candidate). Staging grants no deploy authority.
5. After reconnect, project_verify plus production hash and rollback readiness. Clean only proven redundant work.

Lost response: mutation_probe with the original tool/key/input, then recover its job/deploy ID. PENDING is UNKNOWN; never create a new key to bypass it. Running jobs are awaited, never duplicated.

Provider errors: local health or tunnel ready does not prove the external connector works. Check bounded tunnel evidence; re-test the actual external connector before claiming chat reconnection.
