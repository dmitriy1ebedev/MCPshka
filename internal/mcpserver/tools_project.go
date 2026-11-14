package mcpserver

import "mcpshka/internal/tools/projectops"

func registerProjectTools(registry *toolRegistry, d *serverDeps) {
	registerProjectCreate(registry, d.profiles)
	registerProjectCommit(registry, d.git, d.leases)
	registerProjectWorktree(registry, d.git, d.leases)
	registerPipelineTool(registry, d)
	projectops.Register(registry.install, projectops.Deps{Manager: d.manager, Git: d.git, Projects: d.projects, Profiles: d.profiles, Deploys: d.deploys, Verifier: d.verifier, Leases: d.leases, Store: d.idempotencyStore, Digest: holderTokenDigest, RecordProductionSource: d.recordProductionSource, RecordGate: recordGate})
}
