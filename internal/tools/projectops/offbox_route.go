package projectops

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/forgeci"
	"mcpshka/internal/jobs"
	"mcpshka/internal/offbox"
	"mcpshka/internal/ownerweb"
	"mcpshka/internal/project"
	"mcpshka/internal/repopath"
	"mcpshka/internal/runnerhub"
	"mcpshka/internal/webpush"
)

func cardTest(ctx context.Context, in ProjectTestInput) bool {
	return len(in.Packages) > 0 && in.Run == "" && offbox.IsCardTest(ctx, in.Path) &&
		filepath.Dir(in.Path) == "/root/repos/wt" && strings.HasPrefix(in.Path, offbox.CardTestPrefix) &&
		repopath.Worktree(in.Path) == "/root/repos/mcpshka"
}

// offboxTest: a targeted Go test goes off H96 first (internal/offbox).
func OffboxTest(ctx context.Context, plan *project.TestPlan, packages []string, timeout int, local func() (jobs.Snapshot, error)) (jobs.Snapshot, bool) {
	s, why, ok := offbox.Default.Route(ctx, plan.Root, packages, timeout, local)
	plan.Reason += why
	return s, ok
}

// wireOffbox: sites are woken by forge_ci mode=runner jobs; rj- ids are
// served through the job tools.
func WireOffbox(m *jobs.Manager) {
	if !testing.Testing() {
		store := webpush.Shared(webpush.Dir(m.StateDir()))
		offbox.Default.ConfigureGigaIDE(context.Background(), func(ctx context.Context, msg webpush.Message) (int, error) {
			return store.Send(ctx, ownerweb.PushSubject(), msg)
		})
	}
	offbox.Default.Wake = offbox.JobWaker(func(site string) (string, error) {
		args, opts, err := forgeci.JobInput(site, "runner", "private", "offbox-wake-"+runnerhub.NewJobID(), "", "")
		if err != nil {
			return "", err
		}
		s, err := m.StartWithOptions(forgeci.Command, args, forgeci.Root, opts)
		return s.ID, err
	}, m)
	offbox.Default.Resume(m)
}
