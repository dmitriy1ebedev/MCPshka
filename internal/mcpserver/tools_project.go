package mcpserver

import (
	"mcpshka/internal/tools/projectops"
)

func registerProjectTools(registry *toolRegistry, d *serverDeps) {
	registerProjectCreate(registry, d.profiles)
	write := d.leases.ProjectWrite(d.manager, d.pipelines.Guard)
	projectops.RegisterCommit(registry.install, registry.store, d.git, d.leases, write)
	projectops.RegisterWorktree(registry.install, registry.store, d.git, d.leases)
	registerPipelineTool(registry, d)
	projectops.Register(registry.install, projectops.Deps{Manager: d.manager, Git: d.git, Projects: d.projects, Profiles: d.profiles, Deploys: d.deploys, Verifier: d.verifier, Leases: d.leases, Store: d.idempotencyStore, LocalOnly: registry.lookupTool("forge_ci").tool == nil, Write: write, Digest: holderTokenDigest, RecordProductionSource: d.recordProductionSource, RecordGate: recordGate})
}
