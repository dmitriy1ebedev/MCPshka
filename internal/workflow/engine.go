// Package workflow coordinates trusted profile stages over durable, bounded jobs.
// Missing receipts are HOLD, never permission to launch the same mutation again.
package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"mcpshka/internal/deploy"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectprofile"
	"mcpshka/internal/roadmapscan"
	"mcpshka/internal/statestore"
)

type Run struct {
	ID             string                `json:"id"`
	Root           string                `json:"root"`
	Pipeline       string                `json:"pipeline"`
	Revision       string                `json:"revision"`
	Scope          string                `json:"scope"`
	RoadmapSHA     string                `json:"roadmap_sha256"`
	Fingerprint    string                `json:"fingerprint"`
	State          string                `json:"state"`
	Reason         string                `json:"reason,omitempty"`
	Index          int                   `json:"index"`
	JobID          string                `json:"job_id,omitempty"`
	LaunchClaimed  bool                  `json:"launch_claimed,omitempty"`
	LaunchAt       time.Time             `json:"launch_at,omitempty"`
	LaunchProtocol string                `json:"launch_protocol,omitempty"`
	Supervisor     jobs.OwnerIdentity    `json:"launch_supervisor,omitempty"`
	LaunchAborted  bool                  `json:"launch_aborted,omitempty"`
	Plans          []projectprofile.Plan `json:"plans"`
}

type Engine struct {
	manager   *jobs.Manager
	db        *statestore.DB
	profiles  *projectprofile.Service
	deploys   *deploy.Service
	Admission func(string) error
}

func New(m *jobs.Manager) *Engine {
	return &Engine{manager: m, db: m.Database(), profiles: projectprofile.New(m.Policy()), deploys: deploy.New(m.Policy(), filepath.Join(filepath.Dir(m.StateDir()), "deploys"))}
}
func digest(b []byte) string      { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func runKey(id string) string     { return "pipelines/v1/runs/" + id }
func claimKey(root string) string { return "pipelines/v1/claims/" + digest([]byte(root)) }
func validID(id string) bool {
	if id == "" || len(id) > 64 || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (e *Engine) Get(id string) (Run, error) {
	if e.db == nil {
		return Run{}, errors.New("durable SQLite authority unavailable")
	}
	if !validID(id) {
		return Run{}, errors.New("invalid pipeline ID")
	}
	raw, err := e.db.Get(runKey(id))
	if err != nil {
		return Run{}, err
	}
	var r Run
	err = json.Unmarshal(raw, &r)
	return r, err
}

func (e *Engine) ProjectClaim(root string) (*Run, error) {
	return e.ProjectClaimContext(context.Background(), root)
}

func (e *Engine) ProjectClaimContext(ctx context.Context, root string) (*Run, error) {
	if e.db == nil {
		return nil, nil
	}
	id, err := e.db.GetContext(ctx, claimKey(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !validID(string(id)) {
		return nil, errors.New("invalid pipeline ID")
	}
	raw, err := e.db.GetContext(ctx, runKey(string(id)))
	var r Run
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	if err != nil {
		return nil, err
	}
	if r.Root != root {
		return nil, errors.New("claim root mismatch")
	}
	return &r, nil
}
func (e *Engine) save(old Run, next Run) (Run, error) {
	a, _ := json.Marshal(old)
	b, _ := json.Marshal(next)
	ok, err := e.db.Replace(runKey(old.ID), a, b)
	if err == nil && !ok {
		err = errors.New("pipeline changed concurrently: reconcile")
	}
	return next, err
}
func (e *Engine) plans(path, name string) (string, []projectprofile.Plan, error) {
	resolved, plans, err := e.profiles.PipelinePlans(path, name)
	if err != nil {
		return "", nil, err
	}
	root, err := gitops.New(e.manager.Policy()).RepoRoot(resolved.Root)
	if err != nil || root != resolved.Root {
		return "", nil, errors.New("pipeline requires canonical Git worktree root")
	}
	for _, plan := range plans {
		if _, err := e.manager.Policy().DecideCommandForWorkdir(plan.Command, plan.Args, root); err != nil {
			return "", nil, err
		}
	}
	raw, err := json.Marshal(plans)
	if err != nil || len(raw) > 32768 {
		return "", nil, errors.New("pipeline plans exceed 32 KiB receipt budget")
	}
	return root, plans, nil
}

func (e *Engine) Start(path, name, id, roadmapSHA, scope string) (Run, error) {
	if e.db == nil || !validID(id) || len(scope) > 64 || scope == "" || len(roadmapSHA) != 64 {
		return Run{}, errors.New("pipeline requires SQLite, identity, roadmap pin and scope")
	}
	root, plans, err := e.plans(path, name)
	if err != nil {
		return Run{}, err
	}
	scan, err := roadmapscan.Load(filepath.Join(root, "ROADMAP.md"), roadmapSHA)
	if err != nil {
		return Run{}, err
	}
	found := false
	for _, phase := range scan.Phases {
		if phase.ID == scope {
			found = true
		}
	}
	if !found {
		return Run{}, errors.New("scope is not a roadmap phase")
	}
	raw, _ := json.Marshal(plans)
	fingerprint := digest(raw)
	if existing, err := e.Get(id); err == nil {
		if existing.Root != root || existing.Pipeline != name || existing.Fingerprint != fingerprint || existing.Scope != scope || existing.RoadmapSHA != roadmapSHA {
			return Run{}, errors.New("pipeline identity reused with different plan")
		}
		return existing, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Run{}, err
	}
	rev, err := gitops.New(e.manager.Policy()).Revision(root)
	if err != nil {
		return Run{}, err
	}
	status, err := gitops.New(e.manager.Policy()).Status(root, 16384)
	if err != nil || status.Dirty || status.Truncated {
		return Run{}, errors.New("pipeline requires a clean, completely inspected starting worktree")
	}
	r := Run{ID: id, Root: root, Pipeline: name, Revision: rev, Scope: scope, RoadmapSHA: roadmapSHA, Fingerprint: fingerprint, State: "pending", Plans: plans}
	// Admission and worktree claim occur under the existing job admission lock.
	err = e.manager.WithIdleProject(root, func() error {
		if e.Admission != nil {
			if err := e.Admission(root); err != nil {
				return err
			}
		}
		// Pins and clean state must agree inside the same admission section as
		// fs_patch, lease acquisition and native job admission.
		status, err := gitops.New(e.manager.Policy()).Status(root, 16384)
		if err != nil || status.Dirty || status.Truncated {
			return errors.New("starting worktree changed: HOLD")
		}
		current, err := gitops.New(e.manager.Policy()).Revision(root)
		if err != nil || current != rev {
			return errors.New("starting revision changed: HOLD")
		}
		if _, err := roadmapscan.Load(filepath.Join(root, "ROADMAP.md"), roadmapSHA); err != nil {
			return err
		}
		_, currentPlans, err := e.plans(root, name)
		if err != nil {
			return err
		}
		currentRaw, _ := json.Marshal(currentPlans)
		if digest(currentRaw) != fingerprint {
			return errors.New("starting profile changed: HOLD")
		}
		ok, err := e.db.PutIfAbsent(claimKey(root), []byte(id))
		if err != nil {
			return err
		}
		if !ok {
			owner, err := e.db.Get(claimKey(root))
			if err != nil || string(owner) != id {
				return errors.New("worktree already claimed: HOLD")
			}
		}
		raw, _ := json.Marshal(r)
		ok, err = e.db.PutIfAbsent(runKey(id), raw)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("pipeline identity exists: reconcile")
		}
		return nil
	})
	return r, err
}

// Guard is composed with the ordinary lease guard, including after reconnect.
func (e *Engine) Guard(path, reservedID string) error {
	if e.db == nil {
		return nil
	}
	root, err := gitops.New(e.manager.Policy()).RepoRoot(path)
	if err != nil {
		// A damaged or moved .git must not erase an existing writer fence.
		root, err = e.manager.Policy().ResolveExisting(path)
		if err != nil {
			return err
		}
		for depth := 0; depth < 64; depth++ {
			_, err = e.db.Get(claimKey(root))
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			parent := filepath.Dir(root)
			if parent == root {
				return nil
			}
			root = parent
		}
	}
	id, err := e.db.Get(claimKey(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	r, err := e.Get(string(id))
	if err != nil {
		return errors.New("orphan pipeline claim: HOLD")
	}
	if r.State == "hold" || reservedID == "" || reservedID != r.JobID || !r.LaunchClaimed {
		return errors.New("worktree owned by pipeline: HOLD")
	}
	return nil
}
func (e *Engine) hold(r Run, reason string) (Run, error) {
	n := r
	n.State = "hold"
	n.Reason = reason
	return e.save(r, n)
}
func (e *Engine) Tick(id string) (Run, error) {
	r, err := e.Get(id)
	if err != nil {
		return r, err
	}
	if r.State == "hold" {
		return r, nil
	}
	if r.State == "done" || r.State == "rolled_back" {
		return r, e.release(r)
	}
	if r.LaunchClaimed {
		job, err := e.manager.Get(r.JobID)
		if err != nil {
			if !r.LaunchAt.IsZero() && time.Since(r.LaunchAt) < 30*time.Second {
				return r, nil
			}
			if r.LaunchProtocol == jobs.ManagedLaunchProtocol {
				return e.recoverMissingReceipt(r)
			}
			return e.hold(r, "launch receipt missing; reconcile before any retry")
		}
		plan := r.Plans[r.Index]
		if job.Command != plan.Command || job.Workdir != r.Root {
			return e.hold(r, "job identity mismatch")
		}
		a, _ := json.Marshal(job.Args)
		b, _ := json.Marshal(plan.Args)
		if string(a) != string(b) {
			return e.hold(r, "job arguments mismatch")
		}
		if job.State == jobs.Running || job.State == jobs.Cancelling {
			return r, nil
		}
		if job.State == jobs.Unknown {
			job, err = e.manager.Reconcile(r.JobID)
			if err != nil || !job.ResourcesReleased {
				n := r
				n.State = "reconciling"
				n.Reason = "unknown job: waiting for verified resource disappearance"
				if r.State == n.State && r.Reason == n.Reason {
					return r, nil
				}
				return e.save(r, n)
			}
		}
		if job.Process != nil && job.Process.Alive {
			return e.hold(r, "job outcome/resources unknown")
		}
		if err := e.manager.WithGoneOwner(r.Root, r.JobID, func(jobs.Snapshot) error { return nil }); err != nil {
			return e.hold(r, "stage resources remain: "+err.Error())
		}
		n := r
		n.LaunchClaimed = false
		n.JobID = ""
		success := job.State == jobs.Done && job.ExitCode != nil && *job.ExitCode == 0
		switch {
		case !success && r.Index >= 10:
			return e.hold(r, "recovery workflow failed")
		case !success:
			n.Index = 10
			n.State = "rollback"
		case r.Index == 10:
			n.Index = 11
			n.State = "finalizing"
		case r.Index == 11:
			n.State = "rolled_back"
		case r.Index == 9:
			n.State = "done"
		default:
			n.Index++
			n.State = "pending"
		}
		next, err := e.save(r, n)
		if err != nil {
			return next, err
		}
		if n.State == "done" || n.State == "rolled_back" {
			// Never drop the claim while another admitted process remains.
			err = e.release(n)
		}
		return next, err
	}
	root, plans, err := e.plans(r.Root, r.Pipeline)
	if err != nil {
		return e.hold(r, "profile/policy changed: "+err.Error())
	}
	pending, err := e.deploys.Pending()
	if err != nil {
		return e.hold(r, "deployment authority unavailable")
	}
	if pending {
		return r, nil
	}
	raw, _ := json.Marshal(plans)
	if root != r.Root || digest(raw) != r.Fingerprint {
		return e.hold(r, "profile plan changed")
	}
	if _, err := roadmapscan.Load(filepath.Join(r.Root, "ROADMAP.md"), r.RoadmapSHA); err != nil {
		return e.hold(r, "roadmap changed: "+err.Error())
	}
	if r.Index == 0 {
		rev, err := gitops.New(e.manager.Policy()).Revision(r.Root)
		if err != nil || rev != r.Revision {
			return e.hold(r, "starting Git revision changed")
		}
	}
	plan := r.Plans[r.Index]
	n := r
	n.LaunchClaimed = true
	n.LaunchAt = time.Now().UTC()
	n.LaunchProtocol = jobs.ManagedLaunchProtocol
	n.LaunchAborted = false
	n.Supervisor, err = jobs.CurrentOwnerIdentity()
	if err != nil {
		return e.hold(r, "launch supervisor cannot be bound")
	}
	n.JobID = "workflow-" + digest([]byte(fmt.Sprintf("%s:%d", r.ID, r.Index)))[:32]
	n.State = "running"
	if r.Index >= 10 {
		n.State = r.State
	}
	n, err = e.save(r, n)
	if err != nil {
		return n, err
	}
	// A pipe gate cannot execute until immutable owner proof is committed.
	_, err = e.manager.StartWithOptions(plan.Command, plan.Args, r.Root, jobs.StartOptions{ReservedID: n.JobID, Timeout: time.Duration(min(plan.TimeoutSeconds, 300)) * time.Second, OutputLimitBytes: min(plan.OutputLimitBytes, 16384), MemoryLimitBytes: 512 * 1024 * 1024, CPUQuotaPercent: 50, CPUTimeLimit: 300 * time.Second, ProcessLimit: 32, Env: map[string]string{"GOMAXPROCS": "1", "GOMEMLIMIT": "384MiB"}})
	if err != nil {
		aborted := n
		aborted.LaunchAborted = true
		aborted.State = "reconciling"
		aborted.Reason = "launch returned without acceptance: " + err.Error()
		return e.save(n, aborted)
	}
	return n, nil
}

func (e *Engine) recoverMissingReceipt(r Run) (Run, error) {
	n := r
	err := e.manager.WithMissingReceipt(r.Root, r.JobID, r.Supervisor, r.LaunchAborted, func(proof *jobs.Snapshot) error {
		if proof != nil {
			plan := r.Plans[r.Index]
			a, _ := json.Marshal(proof.Args)
			b, _ := json.Marshal(plan.Args)
			if proof.Command != plan.Command || string(a) != string(b) {
				return errors.New("launch proof differs from pinned plan")
			}
		}
		if r.Index >= 10 {
			return errors.New("recovery outcome missing; HOLD")
		}
		n.LaunchClaimed = false
		n.JobID = ""
		n.LaunchAborted = false
		n.Index = 10
		n.State = "rollback"
		n.Reason = "missing exit: original stage never replayed; verified compensation"
		var err error
		n, err = e.save(r, n)
		return err
	})
	if err == nil {
		return n, nil
	}
	if r.Index >= 10 {
		return e.hold(r, err.Error())
	}
	n = r
	n.State = "reconciling"
	n.Reason = "missing receipt: " + err.Error()
	if n.State == r.State && n.Reason == r.Reason {
		return r, nil
	}
	return e.save(r, n)
}

func (e *Engine) release(r Run) error {
	return e.manager.WithIdleProject(r.Root, func() error {
		owner, err := e.db.Get(claimKey(r.Root))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if string(owner) != r.ID {
			return errors.New("pipeline claim changed")
		}
		ok, err := e.db.Delete(claimKey(r.Root), owner)
		if err == nil && !ok {
			err = errors.New("claim changed concurrently")
		}
		return err
	})
}

// Maintain advances at most one transition per active run and ten runs per pass.
// Durable admission prevents restarting an effect after a lost server response.
func (e *Engine) Maintain() error {
	if e.db == nil {
		return nil
	}
	keys, err := e.db.List("pipelines/v1/claims/")
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	cursorKey := "pipelines/v1/maintenance_cursor"
	previous, err := e.db.Get(cursorKey)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	start := sort.SearchStrings(keys, string(previous))
	if start < len(keys) && keys[start] == string(previous) {
		start++
	}
	var firstError error
	for i := 0; i < min(len(keys), 10); i++ {
		key := keys[(start+i)%len(keys)]
		next := []byte(key)
		if previous == nil {
			_, err = e.db.PutIfAbsent(cursorKey, next)
		} else {
			_, err = e.db.Replace(cursorKey, previous, next)
		}
		if err != nil {
			return err
		}
		previous = next
		id, err := e.db.Get(key)
		if err != nil {
			if firstError == nil {
				firstError = err
			}
			continue
		}
		if _, err := e.Tick(string(id)); err != nil {
			if firstError == nil {
				firstError = err
			}
		}
	}
	return firstError
}

// Resume only clears HOLD after the pinned plan and a real job receipt agree.
// It cannot turn a missing/UNKNOWN exit into success or replay a reserved job.
func (e *Engine) Resume(id string) (Run, error) {
	r, err := e.Get(id)
	if err != nil || r.State != "hold" {
		return r, err
	}
	_, plans, err := e.plans(r.Root, r.Pipeline)
	if err != nil {
		return r, err
	}
	raw, _ := json.Marshal(plans)
	if digest(raw) != r.Fingerprint {
		return r, errors.New("profile still differs")
	}
	if _, err := roadmapscan.Load(filepath.Join(r.Root, "ROADMAP.md"), r.RoadmapSHA); err != nil {
		return r, err
	}
	if r.LaunchClaimed {
		job, err := e.manager.Get(r.JobID)
		if err != nil {
			return r, err
		}
		if job.State == jobs.Unknown || job.State == jobs.Running || job.State == jobs.Cancelling {
			return r, errors.New("job outcome requires reconciliation")
		}
	}
	n := r
	n.State = "pending"
	n.Reason = ""
	if n.LaunchClaimed {
		n.State = "running"
	}
	n, err = e.save(r, n)
	if err != nil {
		return n, err
	}
	return e.Tick(id)
}
