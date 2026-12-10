package releasetools

import (
	"context"
	"time"

	"mcpshka/internal/agents"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/cardlane"
	"mcpshka/internal/gitops"
	"mcpshka/internal/issues"
	"mcpshka/internal/jobs"
	"mcpshka/internal/ownerweb"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/releaseapplystatus"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/adminops"
	cardtools "mcpshka/internal/tools/cardlane"
	"mcpshka/internal/webpush"
)

type QueueDeps struct {
	Version    string
	Flags      *cardflag.Store
	Issues     func() *issues.Store
	Leases     *projectlease.Service
	OpenMemory func(*releasequeue.Watcher)
	Call       func(context.Context, string, map[string]any) (map[string]any, error)
	RootStatus func(context.Context, string) ([]byte, error)
}

// RegisterQueue starts the one production autorelease watcher.
func RegisterQueue(add func(tooldef.Def), m *jobs.Manager, git *gitops.Service, deps QueueDeps) {
	cardtools.Register(add, deps.Flags)
	cardtools.RegisterWorkOrder(add, func(id string) (issues.Issue, error) { return deps.Issues().Get(id) })
	var w *releasequeue.Watcher
	t := cardtools.Train{Installed: releaseapplystatus.InstalledVersion, Issues: deps.Issues, Guard: deps.Leases.Guard}
	cardtools.RegisterTrain(add, m.Database(), &t)
	cardtools.RegisterShip(add, func() *releasequeue.Watcher { return w }, func(id string) (issues.Issue, error) { return deps.Issues().Get(id) })
	if db := m.Database(); brokerclient.Enabled() && db != nil && releasequeue.Running.CompareAndSwap(false, true) {
		w = &releasequeue.Watcher{DB: db, Log: m.AuditLogger(), Now: time.Now, Installed: releaseapplystatus.InstalledVersion, ProviderAuth: agents.Health,
			Call: deps.Call}
		deps.OpenMemory(w)
		w.Admit = func(ctx context.Context, previousVersion string) error {
			return releasequeue.AdmitEnvironment(ctx, m, deps.Version, previousVersion)
		}
		w.DiscoveryIdle = func(path string) bool {
			lease, err := deps.Leases.Status(path)
			return err == nil && !lease.Held && !lease.ReconciliationRequired && m.ProjectActivityReadOnly(path, 1).Count == 0
		}
		w.Challenges = adminops.ChallengeState
		w.ObserveGrants = adminops.WatchGrants(db)
		w.Sender = webpush.Sender{Store: webpush.Shared(webpush.Dir(m.StateDir())), Subject: ownerweb.PushSubject()}
		w.Review = releasequeue.ReviewBranch
		w.Tidy = func(context.Context, string) []string { return releasequeue.TidyRelease(deps.Leases, git) }
		w.CardObserver = cardtools.Observe(w, deps.Flags, deps.Version, deps.RootStatus)
		w.FixCard = func(c cardlane.Card) error {
			return deps.Issues().MarkCardInstalled(c.ID, c.Commit, c.Version, c.Owner)
		}
		t.Watcher, w.ObserveCards = w, t.Tick
		go w.Run()
	}
}
