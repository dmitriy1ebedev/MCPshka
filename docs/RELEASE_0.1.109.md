# MCPshka 0.1.109 — versioned privileged task approval

Status: release candidate; production installation and owner acceptance are not yet verified.

- Privileged task approvals pin plan version 1, the owner, scope, task ID and reviewed original/staged content hashes.
- A newer approval fences earlier permits for the same HA configuration. Approval issuance, apply and rollback share a resource lock.
- Receipts identify WebAuthn or TOTP authorization and its timestamp. Historical receipts remain readable; unversioned permits cannot start new mutations.
- The MCP frontend checks broker protocol compatibility before privileged actions. The owner page displays the plan version and operation.
- Verified WebAuthn completion continues directly into the existing bounded task execution path, without a second chat command. TOTP, backup and guarded rollback remain supported.

The compatible broker must be installed through the independently authorized operator path before this frontend. Full RELEASE checks, actual owner WebAuthn acceptance, automatic execution verification and production/rollback checks are release gates; unit tests do not prove them.

The initial privileged scope remains Home Assistant automations.yaml. Applying the file reports reload_required; Home Assistant reload is a separate action. No generic root shell, arbitrary operation catalog, public MCP endpoint or cloud production credential is introduced.
