# MCP-363: guarded lifecycle of managed services

The scope is Docker containers and systemd services, not a Vakio-specific workaround. The incident showed why an open-ended stop is denied while restart is allowed. Keep both existing allowlists and the owner web flow unchanged.

## This slice: an inert preview shared by adapters

* Build from a trusted registration and a freshly observed stable identity, generation and state. No arbitrary service names, CLI fragments, ambient authority or management-path mutations.
* Status stays read-only. Running start / stopped stop are explicit no-ops; restart never silently starts a stopped target.
* An actual stop is allowed into a preview only with a registered start recovery and a bounded 30–300 second recovery window. Start/restart/stop require explicit owner review. The preview digest binds the exact operation, target identity, observed state, expected steps and timeout. Rebuild under the trusted adapter before execution; changed state or policy requires a new preview and approval.
* This package is not wired to a live dispatcher and grants no operational authority.

## Next slice: protected execution and independent recovery

1. Add read-only adapters to the existing Docker and systemd registries. Derive Docker identity from its full ID and state generation, never a mutable name alone. Derive systemd identity from trusted unit metadata and use live operation generation and state. Pin dependency ordering and blast radius for declared workflows at the authority boundary.
2. Expose a reviewable preview and wire a narrowly scoped, owner-approved operation. Root independently checks registration and current identity/generation; bind the reviewed operation digest to a one-time grant and fenced mutex/receipt. Unknown means observe original id, not replay.
3. Before any stop, persist exact recovery identity and deadline and verify the host recovery job is independently armed. The timer must survive loss of chat/controller; on worker/supervisor restart recover from a root-owned journal. No stop on failed verification. Restore only previously running instances and verify them after start; never start a replacement solely because the name matches. For an explicitly configured Mosquitto/HA group, verify broker readiness before restoring HA.
4. Verify on a disposable PID1/ Docker fixture: rejection paths, fencing, loss of client/controller, partial stop, independent restore, identity drift, and no global changes to self-heal/default stop policy. Production deployment and live acceptance are separate from patch preparation.

## Docker observation slice

`DockerInventory` copies a trusted name registry, then reads one consistent inspect snapshot for an exact registered target. It requires the full container ID and pins process generation using canonical start/finish timestamps, restart count and PID. Contradictory and transient states fail closed. Only `status` is advertised by this adapter; it does not issue Docker commands or derive mutation permissions from a legacy list. The protected broker still needs to supply a single typed inspect response from its own registry. No Docker or systemd control is wired here.

The broker now admits one fixed lifecycle inspect projection under its existing exact `DockerRead` registry. It projects one Engine response (full ID, exact name, selected state fields and process generation), strips unrelated config and diagnostics, and grants no stop or restart permission. The bounded decoder feeds the read-only lifecycle observation; a fixture exercises registry, one read and redaction. This is not a published lifecycle tool or a live deployment.
