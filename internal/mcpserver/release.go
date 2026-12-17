package mcpserver

import (
	"context"

	"mcpshka/internal/brokerclient"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/mcpserver/releasetools"
	"mcpshka/internal/memory"
	"mcpshka/internal/releaseapplystatus"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/statestore"
	"mcpshka/internal/tools/releaseops"
	"mcpshka/internal/unitbus"
)

const releaseRoot = releaseops.Root

type ReleaseLocalInput = releaseops.ReleaseLocalInput

func registerReleases(r *toolRegistry) {
	releaseops.Register(r.install)
}

var releaseInstalledVersion = releaseapplystatus.InstalledVersion
var releaseUnitOutput = unitbus.Output
var releaseRootStatus = func(ctx context.Context, version string) ([]byte, error) {
	return brokerclient.Run(ctx, "release-apply-status", version)
}

func registerReleaseApplyTools(r *toolRegistry, db *statestore.DB) {
	releasetools.RegisterApply(r.install, db, r.store, releasetools.ApplyStatus{
		Installed: releaseInstalledVersion, UnitOutput: releaseUnitOutput, Root: releaseRootStatus,
	})
}
func registerReleaseQueue(r *toolRegistry, m *jobs.Manager, git *gitops.Service) {
	r.cardFlags = cardflag.New(m.Database())
	releasetools.RegisterQueue(r.install, m, git, releasetools.QueueDeps{
		Version: Version, Flags: r.cardFlags, Issues: issueStore, Leases: r.leases, RootStatus: releaseRootStatus,
		OpenMemory: func(w *releasequeue.Watcher) {
			w.Memory = func() (*memory.Store, error) { return memory.Open(m.StateDir()) }
		},
		Call: func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
			return r.call(withRoute(ctx, "release_queue"), name, args)
		},
	})
}
func registerDiagReleaseTools(r *toolRegistry, m *jobs.Manager) {
	releasetools.RegisterDiag(r.install, m, r.store)
}
func registerProjectRelease(r *toolRegistry) { releasetools.RegisterProject(r.install, r.store) }
func registerDeployTools(r *toolRegistry, d *serverDeps) {
	releasetools.RegisterDeploy(r.install, d.deploys, d.idempotencyStore, d.manager.AuditLogger())
}
