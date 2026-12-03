package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/distributedci"
)

// Stuck sites and stale jobs (30.11, owner: «проверка зависших площадок и
// отмена неактуальных заданий»). A site whose shard is stuck (queued past
// 15 min, running past 20 min, or failing due to the site) gets that run
// cancelled and is quarantined, so the next drives skip it and the shard
// can be reassigned to H96. A cancelled release cancels its commit's runs.

const quarantineFor = 3 * time.Hour

func quarantinePath(site string) string { return filepath.Join(ciJournal, "quarantine", site) }

// quarantined is a probe failure while the site serves its quarantine.
func quarantined(site string, now time.Time) error {
	raw, err := os.ReadFile(quarantinePath(site))
	if err != nil {
		return nil
	}
	stamp, reason, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	until, err := time.Parse(time.RFC3339, stamp)
	if err != nil || !now.Before(until) {
		return nil
	}
	return fmt.Errorf("CI_QUARANTINED until %s UTC: %s", until.UTC().Format("15:04"), reason)
}

// Stuck cancels shard n's run on this site and quarantines the site once per
// commit and shard (repeated drives see the same stale shard).
func (p *CIProvider) Stuck(ctx context.Context, plan distributedci.Plan, n int, reason string) {
	if !p.public {
		return
	}
	dir := p.journalDir(plan.Commit)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, p.Name()+"-"+strconv.Itoa(n)+".stuck"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return
	}
	_ = f.Close()
	child, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	branch := distributedci.ShardRef(plan, n)
	if p.Client.site == SourceCraft {
		// SourceCraft has no public cancellation endpoint. Prune only the pinned ref.
		err = publicCI[p.Client.site].target.PruneCI(child, "refs/heads/"+branch, plan.Snapshot)
	} else {
		err = p.cancelRef(child, branch, plan.Snapshot)
	}
	if err != nil {
		reason += "; provider stop unconfirmed"
	}
	if os.MkdirAll(filepath.Dir(quarantinePath(p.Name())), 0o700) == nil {
		_ = os.WriteFile(quarantinePath(p.Name()), []byte(time.Now().Add(quarantineFor).UTC().Format(time.RFC3339)+"\n"+reason+"\n"), 0o600)
	}
}

// cancelRef cancels unfinished runs pinned to this branch and snapshot.
func (p *CIProvider) cancelRef(ctx context.Context, branch, snapshot string) error {
	c, route := p.Client, p.route()
	switch c.site {
	case GitHub, GitVerse:
		var data struct {
			GitHub   []ciRun `json:"workflow_runs"`
			GitVerse []ciRun `json:"runs"`
		}
		path := route + "/actions/runs?per_page=20&branch=" + url.QueryEscape(branch)
		if c.site == GitVerse {
			// GitVerse rejects branch filters with slashes; match the exact ref below.
			path = route + "/actions/workflows/" + ciWorkflow + "/runs?per_page=100"
		}
		if err := c.ciJSON(ctx, "GET", path, nil, &data); err != nil {
			return err
		}
		var result error
		for _, r := range append(data.GitHub, data.GitVerse...) {
			ref, sha := r.Branch, r.HeadSHA
			if c.site == GitVerse {
				ref, sha = strings.TrimPrefix(r.Ref, "refs/heads/"), r.CommitSHA
			}
			switch r.Status {
			case "queued", "pending", "waiting", "requested", "in_progress", "running", "created", "action_required":
				if ref == branch && sha == snapshot && r.ID > 0 {
					result = errors.Join(result, c.ciJSON(ctx, "POST", fmt.Sprintf("%s/actions/runs/%d/cancel", route, r.ID), nil, nil))
				}
			}
		}
		return result
	case MosHub:
		var runs []ciRun
		if err := c.ciJSON(ctx, "GET", route+"/pipelines?per_page=20&ref="+url.QueryEscape(branch), nil, &runs); err != nil {
			return err
		}
		var result error
		for _, r := range runs {
			switch r.Status {
			case "created", "waiting_for_resource", "preparing", "pending", "running", "scheduled", "manual":
				if r.Ref == branch && r.SHA == snapshot && r.ID > 0 {
					result = errors.Join(result, c.ciJSON(ctx, "POST", fmt.Sprintf("%s/pipelines/%d/cancel", route, r.ID), nil, nil))
				}
			}
		}
		return result
	}
	return nil
}

// CancelCommit cancels every public shard run of a commit that is no longer
// wanted (its release was cancelled) and removes its CI refs and journal.
// It returns the shards it touched as "site-N".
func CancelCommit(ctx context.Context, repo, commit string) ([]string, error) {
	if !shaRE.MatchString(commit) {
		return nil, distributedci.ErrEvidence
	}
	dir := filepath.Join(ciJournal, "public", commit)
	records, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	providers := map[string]*CIProvider{}
	for _, p := range DistributedProviders(repo, distributedci.Plan{Digest: "cancel"}) {
		providers[p.Name()] = p.(*CIProvider)
	}
	var done []string
	var result error
	for _, rec := range records {
		site, shard, ok := strings.Cut(rec.Name(), "-")
		p := providers[site]
		if !ok || p == nil || len(shard) != 1 || shard[0] < '0' || shard[0] > '3' {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, rec.Name()))
		_, sha, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
		if err != nil || !shaRE.MatchString(sha) {
			continue
		}
		branch := "ci/" + commit[:12] + "/shard-" + shard
		child, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = errors.Join(p.cancelRef(child, branch, sha), publicCI[Site(site)].target.PruneCI(child, "refs/heads/"+branch, sha))
		cancel()
		if err == nil {
			err = os.Remove(filepath.Join(dir, rec.Name()))
			done = append(done, rec.Name())
		}
		result = errors.Join(result, err)
	}
	return done, result
}
