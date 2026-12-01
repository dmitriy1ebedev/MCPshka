package mcpserver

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
	"mcpshka/internal/memory"
	"mcpshka/internal/ownerweb"
	"mcpshka/internal/releaseapplystatus"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/tools/adminops"
	cardtools "mcpshka/internal/tools/cardlane"
	"mcpshka/internal/webpush"
)

// registerReleaseQueue starts the one production autorelease watcher.
func registerReleaseQueue(r *toolRegistry, m *jobs.Manager, git *gitops.Service) {
	r.cardFlags = cardflag.New(m.Database())
	cardtools.Register(r.install, r.cardFlags)
	cardtools.RegisterWorkOrder(r.install, func(id string) (issues.Issue, error) { return issueStore().Get(id) })
	var w *releasequeue.Watcher
	cardtools.RegisterShip(r.install, func() *releasequeue.Watcher { return w }, func(id string) (issues.Issue, error) { return issueStore().Get(id) })
	if db := m.Database(); brokerclient.Enabled() && db != nil && releasequeue.Running.CompareAndSwap(false, true) {
		w = &releasequeue.Watcher{DB: db, Log: m.AuditLogger(), Now: time.Now, Installed: releaseapplystatus.InstalledVersion, ProviderAuth: agents.Health,
			Memory: func() (*memory.Store, error) { return memory.Open(m.StateDir()) },
			Call: func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
				return r.call(withRoute(ctx, "release_queue"), name, args)
			}}
		w.Admit = func(ctx context.Context, previousVersion string) error {
			return releasequeue.AdmitEnvironment(ctx, m, Version, previousVersion)
		}
		w.DiscoveryIdle = func(path string) bool {
			lease, err := r.leases.Status(path)
			return err == nil && !lease.Held && !lease.ReconciliationRequired && m.ProjectActivityReadOnly(path, 1).Count == 0
		}
		w.Challenges = adminops.ChallengeState
		w.ObserveGrants = adminops.WatchGrants(db)
		w.Sender = webpush.Sender{Store: webpush.Shared(webpush.Dir(m.StateDir())), Subject: ownerweb.PushSubject()}
		w.Review = releasequeue.ReviewBranch
		w.Tidy = func(_ context.Context, branch string) []string { return tidyRelease(r, git, branch) }
		r.cardObserver = cardtools.Observe(w, r.cardFlags, Version, releaseRootStatus)
		w.CardObserver = r.cardObserver
		w.FixCard = func(c cardlane.Card) error { return issueStore().MarkCardInstalled(c.ID, c.Commit, c.Version, c.Owner) }
		go w.Run()
	}
}

// tidyRelease clears every merged clean worktree and branch nobody holds
// (gitops.TidyMerged), then packs git.
func tidyRelease(r *toolRegistry, git *gitops.Service, _ string) []string {
	notes := append(r.leases.AutoReleaseNotes(time.Now()), git.TidyMerged(releasequeue.Repo, func(dir string) string {
		if st, err := r.leases.Status(dir); err == nil && st.Held {
			return st.Owner
		}
		return ""
	})...)
	if err := git.Compact(releasequeue.Repo); err != nil {
		return append(notes, "git gc: "+err.Error())
	}
	return append(notes, "git packed")
}
