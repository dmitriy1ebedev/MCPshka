package mcpserver

import (
	"context"
	"time"

	"mcpshka/internal/brokerclient"
	"mcpshka/internal/jobs"
	"mcpshka/internal/memory"
	"mcpshka/internal/releasequeue"
)

// registerReleaseQueue starts the autorelease watcher (internal/releasequeue)
// once per production process; release_apply action=queue fills its queue.
func registerReleaseQueue(r *toolRegistry, m *jobs.Manager) {
	if db := m.Database(); brokerclient.Enabled() && db != nil && releasequeue.Running.CompareAndSwap(false, true) {
		w := &releasequeue.Watcher{DB: db, Log: m.AuditLogger(), Now: time.Now, Installed: installedVersion,
			Memory: func() (*memory.Store, error) { return memory.Open(m.StateDir()) },
			Call: func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
				return r.call(withRoute(ctx, "release_queue"), name, args)
			}}
		go w.Run()
	}
}
