package mcpserver

import (
	"context"
	"mcpshka/internal/artifacts"
	"mcpshka/internal/ownerweb"
	"mcpshka/internal/tools/artifactdelivery"
)

type ownerArtifactRuntime = artifactdelivery.Runtime

func startOwnerArtifactRuntime(ctx context.Context, c *workflowCoordinator, s *artifacts.Manager) func() {
	a, stop := artifactdelivery.Start(ctx, artifactdelivery.Deps{Manager: c.manager, Leases: c.leases, WorkflowGuard: c.pipelines.Guard}, s)
	c.ownerArtifacts = a
	if a != nil {
		ownerweb.SetOwnerDownloads(a.PortalHandler())
	}
	return stop
}
func registerOwnerArtifactTools(r *toolRegistry, a *ownerArtifactRuntime) {
	artifactdelivery.Register(r.install, a)
}
func isOwnerArtifactMutation(name string) bool {
	return name == "artifact_publish" || name == "artifact_revoke"
}
