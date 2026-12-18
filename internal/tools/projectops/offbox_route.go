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
	"mcpshka/internal/repopath"
	"mcpshka/internal/runnerhub"
	"mcpshka/internal/webpush"
)

func cardTest(ctx context.Context, in ProjectTestInput) bool {
	return len(in.Packages) > 0 && in.Run == "" && offbox.IsCardTest(ctx, in.Path) &&
		filepath.Dir(in.Path) == "/root/repos/wt" && strings.HasPrefix(in.Path, offbox.CardTestPrefix) &&
		repopath.Worktree(in.Path) == "/root/repos/mcpshka"
}

const wakeWorkdir = "/root/repos"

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
		// The wake only calls a forge API. Run from /root/repos, not the
		// project: an interactive lease on mcpshka (the very project_test
		// asking for a runner) refused every site with "interactive or legacy
		// project lease held" and every off-box test fell back to H96 (06.12).
		s, err := m.StartWithOptions(forgeci.Command, args, wakeWorkdir, opts)
		return s.ID, err
	}, m)
	offbox.Default.Resume(m)
}
