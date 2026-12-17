package cardlane

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	candidate "mcpshka/internal/cardlane/candidate"
	"mcpshka/internal/cardlane/train"
	"mcpshka/internal/diffreview"
	"mcpshka/internal/distributedci"
	"mcpshka/internal/issues"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/repopath"
)

var shardPackages = regexp.MustCompile(`shard [0-9]+ on [^()]+ \(([^()]*)\):`)
var importPath = regexp.MustCompile(`^mcpshka/[a-zA-Z0-9_/-]+$`)

func failedPackages(detail string) []string {
	var packages []string
	add := func(name string) {
		if importPath.MatchString(name) {
			pkg := "./" + strings.TrimPrefix(name, "mcpshka/")
			if !slices.Contains(packages, pkg) {
				packages = append(packages, pkg)
			}
		}
	}
	for _, m := range shardPackages.FindAllStringSubmatch(detail, -1) {
		for _, p := range strings.Split(m[1], ",") {
			add(strings.TrimSpace(p))
		}
	}
	for _, name := range distributedci.FailedGoPackages(detail) {
		add(name)
	}
	return packages
}

func (t *Train) startSearch(ctx context.Context, now time.Time, r *train.Run, item releasequeue.Item) error {
	packages := failedPackages(item.Detail)
	if len(packages) == 0 || len(r.Cards) == 0 {
		r.Move(now, "RED", item.Detail+"; no package/card regression to bisect")
		return nil
	}
	var suspects []train.Card
	for _, c := range r.Cards {
		affected, err := distributedci.Affected(ctx, releasequeue.Repo, c.Code, c.Base)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || len(affected) == 0 || slices.ContainsFunc(packages, func(p string) bool { return slices.Contains(affected, p) }) {
			suspects = append(suspects, c)
		}
	}
	if len(suspects) == 0 {
		r.Move(now, "RED", item.Detail+"; no card affects the failed packages")
		return nil
	}
	r.Packages, r.Suspects = packages, suspects
	r.Move(now, "BISECT", item.Detail+"; checking "+strings.Join(packages, ", "))
	return nil
}

func (t *Train) probe(ctx context.Context, now time.Time, r *train.Run) error {
	phase := r.Search.Phase
	if phase == "" {
		phase = "tip"
	}
	probe := fmt.Sprintf("%s-%d-%s-%d-%d", r.Commit[:12], len(r.Excluded), phase, r.Search.Low, r.Search.High)
	branch := "train/" + r.ID + "/probe-" + probe
	path := filepath.Join("/root/repos/wt", "train-probe-"+r.ID)
	if r.ProbeJob == "" {
		if _, err := t.window(ctx, r, now); err != nil {
			return err
		}
		var deltas []candidate.Delta
		var ids []string
		for _, c := range r.Search.Exclusions(r.Suspects) {
			deltas = append(deltas, candidate.Delta{Base: c.Base, Code: c.Code})
			ids = append(ids, c.ID)
		}
		head, err := candidate.TrainCommit(ctx, releasequeue.Repo, branch, r.Commit, "", deltas)
		if err != nil {
			r.Move(now, "RED", "cannot prepare isolated probe "+probe+": "+err.Error())
			return nil
		}
		if err = probeCheckout(ctx, path, head); err != nil {
			return err
		}
		out, err := t.call(ctx, r, "project_test", map[string]any{"path": path, "packages": r.Packages, "local": true, "timeout_seconds": 600, "idempotency_key": "train-probe:" + r.ID + ":" + probe})
		if err != nil {
			return err
		}
		r.ProbeJob = field(out, "job", "id")
		if r.ProbeJob == "" {
			return errors.New("project_test did not return a job")
		}
		r.Move(now, "BISECT", fmt.Sprintf("%s job:%s excluding [%s]", probe, r.ProbeJob, strings.Join(ids, ", ")))
		return nil
	}
	out, err := t.call(ctx, r, "job_status", map[string]any{"job_id": r.ProbeJob})
	if err != nil {
		return err
	}
	state := strings.ToLower(field(out, "state"))
	var red bool
	switch state {
	case "done", "failed":
		if fmt.Sprint(out["exit_code"]) != "0" {
			for _, stream := range []string{"stdout", "stderr"} {
				log, err := t.call(ctx, r, "job_output", map[string]any{"job_id": r.ProbeJob, "stream": stream, "cursor": -65536, "limit": 65536})
				if err != nil {
					return err
				}
				for _, p := range failedPackages(field(log, "text")) {
					red = red || slices.Contains(r.Packages, p)
				}
			}
			if !red {
				state = "unclassified test failure"
			}
		}
	case "cancelled", "timed_out", "idle", "no_effect", "partial":
	default:
		return nil
	}
	if err := t.removeProbe(ctx, path, branch); err != nil {
		return err
	}
	job := r.ProbeJob
	r.ProbeJob = ""
	if state != "done" && !red {
		r.Move(now, "RED", "job:"+job+" "+state+" during "+probe)
		return nil
	}
	if red {
		state = "failed selected packages"
	} else {
		state = "passed"
	}
	r.Move(now, "BISECT", probe+" job:"+job+" "+state)
	culprit, err := r.Search.Observe(red, len(r.Suspects))
	if err != nil {
		r.Move(now, "RED", err.Error())
		return nil
	}
	if culprit >= 0 {
		r.Culprit = r.Suspects[culprit]
		r.Move(now, "RECOVER", "confirmed "+r.Culprit.ID+" after inverse-delta test job:"+job)
	}
	return nil
}

func probeCheckout(ctx context.Context, path, head string) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if _, err := trainGit(ctx, "-c", "core.hooksPath=/dev/null", "worktree", "add", "--detach", "--", path, head); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if repopath.Worktree(path) != releasequeue.Repo {
		return errors.New("probe path is not a train worktree")
	}
	git := func(args ...string) ([]byte, error) { return diffreview.Repo(path)(ctx, args...) }
	actual, err := git("rev-parse", "--verify", "HEAD")
	if err != nil || strings.TrimSpace(string(actual)) != head {
		return errors.New("train probe checkout changed")
	}
	dirty, err := git("status", "--porcelain", "--untracked-files=all")
	if err != nil || len(dirty) != 0 {
		return errors.New("train probe checkout is dirty")
	}
	return nil
}

func (t *Train) removeProbe(ctx context.Context, path, branch string) error {
	if _, err := os.Lstat(path); err == nil {
		if repopath.Worktree(path) != releasequeue.Repo {
			return errors.New("cannot clean an unrecognized train worktree")
		}
		if err = t.Guard(path, ""); err != nil {
			return err
		}
		ref, refErr := trainGit(ctx, "rev-parse", "--verify", "refs/heads/"+branch)
		if refErr != nil {
			return refErr
		}
		if err = probeCheckout(ctx, path, strings.TrimSpace(string(ref))); err != nil {
			return err
		}
		if _, err = trainGit(ctx, "worktree", "remove", "--", path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err := trainGit(ctx, "update-ref", "-d", "refs/heads/"+branch)
	return err
}

func (t *Train) recover(ctx context.Context, now time.Time, r *train.Run, items []releasequeue.Item) error {
	if r.Recovery != "" {
		for _, it := range items {
			if it.Version != r.Recovery || it.Code != r.RecoveryCommit || it.Card != r.Culprit.ID {
				continue
			}
			switch it.Stage {
			case "DONE":
				if err := t.reopen(now, r); err != nil {
					return err
				}
				if r.Excluded == nil {
					r.Excluded = make(map[string]string)
				}
				r.Excluded[r.Culprit.ID] = it.Version
				r.Search = train.Search{}
				r.Recovery, r.RecoveryCommit = "", ""
				r.Move(now, "QUEUED", "revert installed via module_ship; "+r.Culprit.ID+" reopened; retrying the remaining cards")
				return nil
			case "FAILED", "CANCELLED":
				r.Move(now, "RED", "revert "+it.Stage+": "+it.Detail)
			}
		}
		return nil
	}
	if r.RecoveryCommit != "" {
		for _, it := range items {
			if it.Card == r.Culprit.ID && it.Code == r.RecoveryCommit {
				r.Recovery = it.Version
				r.Move(now, "RECOVER", "resumed module_ship revert "+r.RecoveryCommit+" as "+r.Recovery)
				return nil
			}
		}
	}
	window, err := t.window(ctx, r, now)
	if err != nil {
		return err
	}
	tip, err := trainGit(ctx, "rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(tip)) != r.Tip {
		r.Search, r.Culprit = train.Search{}, train.Card{}
		r.RecoveryCommit = ""
		r.Move(now, "QUEUED", "main advanced after bisection; rebuilding the full test before reverting")
		return nil
	}
	branch := "train/" + r.ID + "/revert-" + strconv.Itoa(len(r.Excluded)) + "-" + r.Tip[:12]
	head, err := candidate.TrainCommit(ctx, releasequeue.Repo, branch, r.Tip, "", []candidate.Delta{{Base: r.Culprit.Base, Code: r.Culprit.Code}})
	if err != nil {
		return err
	}
	if r.RecoveryCommit == "" {
		r.RecoveryCommit = head
		r.Move(now, "RECOVER", "pinned inverse commit "+head+" for "+r.Culprit.ID)
		return nil
	}
	if head != r.RecoveryCommit {
		return errors.New("pinned revert changed")
	}
	if err = t.reopen(now, r); err != nil {
		return err
	}
	out, err := t.call(ctx, r, "module_ship", map[string]any{"card": r.Culprit.ID, "branch": branch, "commit": head, "admin_session_id": window, "idempotency_key": "train-revert:" + r.ID + ":" + head})
	if err != nil {
		return err
	}
	r.Recovery = field(out, "version")
	if r.Recovery == "" {
		return errors.New("module_ship did not return a recovery version")
	}
	r.Move(now, "RECOVER", "module_ship revert "+head+" queued as "+r.Recovery)
	return nil
}

func (t *Train) reopen(now time.Time, r *train.Run) error {
	store := t.Issues()
	card, err := store.Get(r.Culprit.ID)
	if err != nil {
		return err
	}
	note := "regression in train " + r.Version + " (" + r.ID + "): " + strings.Join(r.Packages, ", ")
	if len(note) > 500 {
		note = note[:500]
	}
	if card.Status == issues.InProgress && len(card.History) > 0 && card.History[len(card.History)-1].Note == note {
		return nil
	}
	if card.Commit != r.Culprit.Commit && (r.Recovery == "" || card.Release != r.Recovery) {
		return errors.New("card changed after the train pinned it")
	}
	if _, err = store.Update(card.ID, issues.Patch{Status: issues.InProgress, Note: note}, r.Owner); err != nil {
		return err
	}
	r.Move(now, "RECOVER", card.ID+" moved to in_progress: "+note)
	return nil
}

func field(obj map[string]any, keys ...string) string {
	var v any = obj
	for _, key := range keys {
		o, _ := v.(map[string]any)
		v = o[key]
	}
	s, _ := v.(string)
	return s
}
