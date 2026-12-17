package mcpserver

import (
	"context"

	"mcpshka/internal/pipeline"
	"mcpshka/internal/tools/projectops"
)

func registerProjectTools(registry *toolRegistry, d *serverDeps) {
	write := d.leases.ProjectWrite(d.manager, d.pipelines.Guard)
	projectops.RegisterCommit(registry.install, registry.store, d.git, d.leases, write)
	projectops.RegisterWorktree(registry.install, registry.store, d.git, d.leases)
	registerPipelineTool(registry, d)
	projectops.Register(registry.install, projectops.Deps{Manager: d.manager, Git: d.git, Projects: d.projects, Profiles: d.profiles, Deploys: d.deploys, Verifier: d.verifier, Leases: d.leases, Store: d.idempotencyStore, LocalOnly: registry.lookupTool("forge_ci").tool == nil, Write: write, Digest: holderTokenDigest, RecordProductionSource: d.recordProductionSource, RecordGate: recordGate, Pipeline: func(ctx context.Context, in pipeline.Input) (pipeline.Result, error) {
		return pipeline.Advance(ctx, pipeline.Dependencies{Manager: d.manager, Git: d.git, Profiles: d.profiles, Options: profileJobOptions}, in)
	}})
}
