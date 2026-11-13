package mcpserver

import (
	"context"
	"os"
	"time"

	"mcpshka/internal/agents"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/memory"
	"mcpshka/internal/notify"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/rootbroker"
)

// registerReleaseQueue starts the autorelease watcher (internal/releasequeue)
// once per production process; release_apply action=queue fills its queue.
func registerReleaseQueue(r *toolRegistry, m *jobs.Manager, git *gitops.Service) {
	if db := m.Database(); brokerclient.Enabled() && db != nil && releasequeue.Running.CompareAndSwap(false, true) {
		w := &releasequeue.Watcher{DB: db, Log: m.AuditLogger(), Now: time.Now, Installed: installedVersion, ProviderAuth: agents.Health,
			Memory: func() (*memory.Store, error) { return memory.Open(m.StateDir()) },
			Call: func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
				return r.call(withRoute(ctx, "release_queue"), name, args)
			}}
		w.Challenges = func(ctx context.Context, c notify.AdminChallenge) (string, error) {
			out, err := runAdminSession[rootbroker.AdminSessionView](ctx, "status", c.ID, c.Owner)
			return out.State, err
		}
		w.Tidy = func(_ context.Context, branch string) []string { return tidyRelease(r, git, branch) }
		go w.Run()
	}
}

// tidyRelease removes the released branch's worktree when it is clean and
// nobody holds its lease (the branch itself stays), then packs git.
func tidyRelease(r *toolRegistry, git *gitops.Service, branch string) []string {
	notes := []string{}
	dir := git.WorktreePath(releasequeue.Repo, branch)
	if _, err := os.Stat(dir); err == nil {
		if st, err := r.leases.Status(dir); err == nil && st.Held {
			notes = append(notes, "worktree "+dir+" kept: lease held by "+st.Owner)
		} else if _, err := git.Worktree(gitops.WorktreeInput{Op: "remove", Path: releasequeue.Repo, Branch: branch}); err != nil {
			notes = append(notes, "worktree "+dir+" kept: "+err.Error())
		} else {
			notes = append(notes, "worktree "+dir+" removed")
		}
	}
	if err := git.Compact(releasequeue.Repo); err != nil {
		return append(notes, "git gc: "+err.Error())
	}
	return append(notes, "git packed")
}
