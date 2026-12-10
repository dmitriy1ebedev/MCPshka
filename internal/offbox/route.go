package offbox

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/jobs"
	"mcpshka/internal/repopath"
	"mcpshka/internal/runnerhub"
)

// Default drives the production hub; Waker is set once a site can be woken
// (forge_ci mode=runner). Without it only live runners take tests off H96.
var Default = New(runnerhub.Default, nil)

// Route sends eligible targeted tests to off-box runners. An empty ID and
// nil error means the checkout is outside the configured routing scope.
func (d *Driver) Route(ctx context.Context, root string, packages []string, timeout int, pin func(context.Context, string) (string, error), local Local) (jobs.Snapshot, error) {
	if testing.Testing() && d == Default { // unit tests never queue into production
		return jobs.Snapshot{}, nil
	}
	repo := root
	if r := repopath.Worktree(root); r != "" {
		repo = r
	}
	if filepath.Dir(repo) != "/root/repos" {
		return jobs.Snapshot{}, nil
	}
	job, err := runnerhub.Plan(repo, strings.Repeat("0", 40), "go-test", packages, timeout)
	if err != nil {
		return jobs.Snapshot{}, fmt.Errorf("off-box test plan: %w", err)
	}
	if d.Wake == nil {
		if why := d.Hub.Fit(job.Needs); why != "" && local == nil {
			return jobs.Snapshot{}, fmt.Errorf("off-box runner unavailable: %s", why)
		}
	}
	sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	commit, err := pin(sctx, root)
	if err != nil {
		return jobs.Snapshot{}, fmt.Errorf("off-box snapshot: %w", err)
	}
	job.Commit, job.Workdir, job.ID, job.OffboxOnly = commit, root, runnerhub.NewJobID(), local == nil
	if err := d.Hub.Archive(sctx, job); err != nil {
		return jobs.Snapshot{}, fmt.Errorf("off-box archive: %w", err)
	}
	job, err = d.Hub.Enqueue(job)
	if err != nil {
		return jobs.Snapshot{}, fmt.Errorf("off-box queue: %w", err)
	}
	go d.Drive(context.Background(), job.ID, local)
	state, err := (View{Hub: d.Hub}).Get(job.ID)
	if err != nil {
		return snapshot(job), nil
	}
	return state, nil
}

// Resume shows runner jobs through the H96 job tools and restarts drivers of
// open off-box tests after a restart (a given-up one then asks for a rerun).
func (d *Driver) Resume(local LocalJobs) {
	if testing.Testing() && d == Default {
		return
	}
	jobs.SetForeign(View{Hub: d.Hub, Local: local})
	for _, id := range d.Hub.Open() {
		go d.Drive(context.Background(), id, nil)
	}
}

// JobWaker wakes a site through the bounded forge_ci runner job that start
// launches (the interpreter allowlist stays the job manager's): it waits
// for the job and reads its mcpshka.runner-wake/v1 line.
func JobWaker(start func(site string) (string, error), jm LocalJobs) Waker {
	return func(ctx context.Context, site string) error {
		id, err := start(site)
		if err != nil {
			return err
		}
		for {
			s, err := jm.Get(id)
			if err != nil {
				return err
			}
			if s.State != jobs.Queued && s.State != jobs.Running {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		out, err := jm.Read(id, "stdout", 0, 4096)
		if err != nil {
			return err
		}
		var r struct{ State, Reason, Detail string }
		if json.Unmarshal([]byte(strings.TrimSpace(out.Text)), &r) != nil || r.State != "accepted" {
			if r.Detail != "" {
				return fmt.Errorf("%s wake %s: %s (%s)", site, orDefault(r.State, "unreadable"), r.Reason, r.Detail)
			}
			return fmt.Errorf("%s wake %s: %s", site, orDefault(r.State, "unreadable"), r.Reason)
		}
		return nil
	}
}
