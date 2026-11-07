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
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/deploy"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectprofile"
	"mcpshka/internal/roadmapscan"
	"mcpshka/internal/statestore"
)

// RecoveryCause pins the failed original stage before any compensation effect.
type RecoveryCause struct {
	Stopped        bool               `json:"stopped,omitempty"`
	Index          int                `json:"index"`
	JobID          string             `json:"job_id"`
	Supervisor     jobs.OwnerIdentity `json:"supervisor"`
	LaunchAborted  bool               `json:"launch_aborted,omitempty"`
	MissingReceipt bool               `json:"missing_receipt,omitempty"`
}

const runSchema = "mcpshka.workflow/v2"

type Run struct {
	Schema         string                `json:"schema,omitempty"`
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
	Recovery       *RecoveryCause        `json:"recovery,omitempty"`
	Plans          []projectprofile.Plan `json:"plans"`
	MissionID      string                `json:"mission_id,omitempty"`
	Control        string                `json:"control,omitempty"`
	Deadline       *time.Time            `json:"deadline,omitempty"`
}

type Engine struct {
	manager    *jobs.Manager
	db         *statestore.DB
	profiles   *projectprofile.Service
	deploys    *deploy.Service
	Admission  func(string) error
	OnTerminal func(string) error
}

func New(m *jobs.Manager) *Engine {
	return &Engine{manager: m, db: m.Database(), profiles: projectprofile.New(m.Policy()), deploys: deploy.New(m.Policy(), filepath.Join(filepath.Dir(m.StateDir()), "deploys"))}
}
func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// Old readers must reject controls they cannot enforce, even when JSON ignores new fields.
func planDigest(raw []byte, schema string) string {
	if schema != "" {
		raw = append([]byte(schema+"\x00"), raw...)
	}
	return digest(raw)
}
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
	if err = decodeRun(raw, id, &r); err != nil {
		return Run{}, err
	}
	return r, nil
}

func decodeRun(raw []byte, id string, r *Run) error {
	if len(raw) > 65536 || json.Unmarshal(raw, r) != nil || r.ID != id ||
		!validID(r.ID) || !filepath.IsAbs(r.Root) || filepath.Clean(r.Root) != r.Root ||
		r.Pipeline == "" || len(r.Pipeline) > 64 || r.Scope == "" || len(r.Scope) > 64 || !validDigest(r.Revision, 40) ||
		!validDigest(r.RoadmapSHA, 64) || !validDigest(r.Fingerprint, 64) ||
		len(r.Plans) != 12 || r.Index < 0 || r.Index >= len(r.Plans) {
		return errors.New("invalid durable workflow snapshot: HOLD")
	}
	if r.MissionID != "" && !validDigest(r.MissionID, 32) || r.Deadline != nil && r.Deadline.IsZero() {
		return errors.New("invalid mission workflow binding: HOLD")
	}
	switch r.Control {
	case "", "paused", "cancelled", "expired":
	default:
		return errors.New("invalid mission control: HOLD")
	}
	if (r.Control != "" || r.Deadline != nil) && r.MissionID == "" {
		return errors.New("unbound mission control: HOLD")
	}
	if r.Schema != "" && r.Schema != runSchema || r.Schema == "" && r.MissionID != "" {
		return errors.New("unsupported durable workflow schema: HOLD")
	}
	plans, err := json.Marshal(r.Plans)
	if err != nil || planDigest(plans, r.Schema) != r.Fingerprint {
		return errors.New("durable workflow plan fingerprint mismatch: HOLD")
	}
	for _, plan := range r.Plans {
		pinned := plan.Fingerprint
		plan.Fingerprint = ""
		rawPlan, err := json.Marshal(plan)
		if err != nil || digest(rawPlan) != pinned || plan.Root != r.Root ||
			plan.Command == "" || plan.TimeoutSeconds <= 0 || plan.OutputLimitBytes <= 0 {
			return errors.New("invalid durable workflow stage: HOLD")
		}
	}
	switch r.State {
	case "pending", "running", "reconciling", "hold":
	case "rollback":
		if r.Index != 10 {
			return errors.New("invalid rollback stage: HOLD")
		}
	case "finalizing":
		if r.Index != 11 {
			return errors.New("invalid finalizer stage: HOLD")
		}
	case "done":
		if r.Index != 9 || r.LaunchClaimed {
			return errors.New("unverified workflow completion: HOLD")
		}
	case "cancelled":
		if r.Index != 0 || r.LaunchClaimed || !r.LaunchAt.IsZero() || !stopped(*r) {
			return errors.New("unproven unstarted cancellation: HOLD")
		}
	case "rolled_back":
		if r.Index != 11 || r.LaunchClaimed {
			return errors.New("unverified recovery completion: HOLD")
		}
	default:
		return errors.New("unknown durable workflow state: HOLD")
	}
	if r.Index >= 10 {
		cause := r.Recovery
		if cause == nil || cause.Index < 0 || cause.Index > 9 || cause.JobID != stageJobID(r.ID, cause.Index) ||
			(cause.MissingReceipt && (cause.Supervisor.PID <= 0 || cause.Supervisor.StartTicks == 0 || cause.Supervisor.BootID == "")) {
			return errors.New("unverified recovery cause: HOLD")
		}
		if cause.Stopped && !stopped(*r) {
			return errors.New("unbound stop compensation: HOLD")
		}
	} else if r.Recovery != nil {
		return errors.New("unexpected recovery cause: HOLD")
	}
	if r.LaunchClaimed {
		if r.JobID != stageJobID(r.ID, r.Index) ||
			r.LaunchAt.IsZero() || (r.LaunchProtocol != "" && r.LaunchProtocol != jobs.ManagedLaunchProtocol) {
			return errors.New("invalid durable workflow launch: HOLD")
		}
		if r.LaunchProtocol == jobs.ManagedLaunchProtocol &&
			(r.Supervisor.PID <= 0 || r.Supervisor.StartTicks == 0 || r.Supervisor.BootID == "") {
			return errors.New("unbound durable workflow supervisor: HOLD")
		}
	} else if r.JobID != "" || r.State == "running" || r.State == "reconciling" {
		return errors.New("missing durable workflow launch: HOLD")
	}
	return nil
}

func validDigest(value string, size int) bool {
	if len(value) != size {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func stageJobID(id string, index int) string {
	return "workflow-" + digest([]byte(fmt.Sprintf("%s:%d", id, index)))[:32]
}

func (e *Engine) verifyPrerequisites(r Run) error {
	start := 0
	if r.Index >= 10 {
		start = 10
	}
	for i := start; i < r.Index; i++ {
		job, err := e.manager.Get(stageJobID(r.ID, i))
		plan := r.Plans[i]
		args, _ := json.Marshal(job.Args)
		want, _ := json.Marshal(plan.Args)
		if err != nil || job.State != jobs.Done || job.ExitCode == nil || *job.ExitCode != 0 ||
			job.Workdir != r.Root || job.Command != plan.Command || string(args) != string(want) {
			return errors.New("workflow prerequisite receipt unverified: HOLD")
		}
	}
	return nil
}

func (e *Engine) verifyRecoveryCause(r Run) error {
	cause := r.Recovery
	if cause == nil {
		return errors.New("missing recovery cause")
	}
	plan := r.Plans[cause.Index]
	matches := func(job jobs.Snapshot) error {
		got, _ := json.Marshal(job.Args)
		want, _ := json.Marshal(plan.Args)
		if job.Workdir != r.Root || job.Command != plan.Command || string(got) != string(want) {
			return errors.New("original stage identity mismatch")
		}
		return nil
	}
	if _, err := e.manager.Get(cause.JobID); cause.MissingReceipt && err != nil {
		return e.manager.WithMissingReceipt(r.Root, cause.JobID, cause.Supervisor, cause.LaunchAborted, func(proof *jobs.Snapshot) error {
			if proof != nil {
				return matches(*proof)
			}
			return nil
		})
	}
	return e.manager.WithGoneOwner(r.Root, cause.JobID, func(job jobs.Snapshot) error {
		if err := matches(job); err != nil {
			return err
		}
		if job.State == jobs.Done && job.ExitCode != nil && *job.ExitCode == 0 && !(cause.Stopped && stopped(r)) {
			return errors.New("original stage succeeded")
		}
		return nil
	})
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
		err = decodeRun(raw, string(id), &r)
	}
	if err != nil {
		return nil, err
	}
	if r.Root != root {
		return nil, errors.New("claim root mismatch")
	}
	return &r, nil
}
func (e *Engine) requireWorkflowClaim(r Run) error {
	owner, err := e.db.Get(claimKey(r.Root))
	if err != nil || string(owner) != r.ID {
		return errors.New("workflow ownership missing or changed: HOLD")
	}
	return nil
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

func (e *Engine) prepare(path, name, id, roadmapSHA, scope string) (Run, error) {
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
	fingerprint := planDigest(raw, runSchema)
	return Run{Schema: runSchema, ID: id, Root: root, Pipeline: name, Scope: scope, RoadmapSHA: roadmapSHA, Fingerprint: fingerprint, State: "pending", Plans: plans}, nil
}

func (e *Engine) Start(path, name, id, roadmapSHA, scope string) (Run, error) {
	return e.start(path, name, id, roadmapSHA, scope, nil)
}

func (e *Engine) start(path, name, id, roadmapSHA, scope string, intake *missionIntake) (Run, error) {
	r, err := e.prepare(path, name, id, roadmapSHA, scope)
	if err != nil {
		return Run{}, err
	}
	root, fingerprint := r.Root, r.Fingerprint

	if existing, err := e.Get(id); err == nil {
		raw, _ := json.Marshal(r.Plans)
		if existing.Root != root || existing.Pipeline != name || existing.Fingerprint != planDigest(raw, existing.Schema) || existing.Scope != scope || existing.RoadmapSHA != roadmapSHA {
			return Run{}, errors.New("pipeline identity reused with different plan")
		}
		if intake != nil {
			if pinOf(existing) != intake.Pin || existing.MissionID != intake.MissionID || !sameDeadline(existing.Deadline, intake.Deadline) {
				return Run{}, errors.New("mission intake identity changed: HOLD")
			}
			if _, err := e.db.Get("missions/" + intake.MissionID + ".json"); err != nil {
				return Run{}, err
			}
		}
		if !terminal(existing) {
			if err := e.requireWorkflowClaim(existing); err != nil {
				return Run{}, err
			}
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
	r.Revision = rev
	if intake != nil {
		if pinOf(r) != intake.Pin {
			return Run{}, errors.New("workflow preview changed: HOLD; request a fresh workflow_plan")
		}
		r.MissionID, r.Deadline = intake.MissionID, intake.Deadline
	}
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
		if planDigest(currentRaw, r.Schema) != fingerprint {
			return errors.New("starting profile changed: HOLD")
		}
		raw, _ := json.Marshal(r)
		records := map[string][]byte{claimKey(root): []byte(id), runKey(id): raw}
		prefix, capacity := "", 0
		if intake != nil {
			records["missions/"+intake.MissionID+".json"] = intake.Snapshot
			prefix, capacity = "missions/", 256
			intake.Attempted = true
		}
		ok, err := e.db.PutAllIfAbsent(records, prefix, capacity)
		if err != nil {
			return err
		}
		if !ok {
			if intake != nil {
				intake.Attempted = false
			}
			return errors.New("worktree claim or pipeline identity exists: HOLD; reconcile original records")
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
	// A lost or substituted claim never authorizes stage execution after reconnect.
	// HOLD is read-only and terminal runs may already have released their claim.
	if r.State != "hold" && !terminal(r) {
		if err := e.requireWorkflowClaim(r); err != nil {
			return r, err
		}
	}
	if reason, ok := e.rememberedAbort(r); ok && r.State != "hold" {
		if r.LaunchAborted {
			e.forgottenAbort(r)
		} else {
			aborted := r
			aborted.LaunchAborted = true
			aborted.State = "reconciling"
			aborted.Reason = reason
			next, err := e.save(r, aborted)
			if err == nil {
				e.forgottenAbort(r)
			}
			return next, err
		}
	}
	if r.State == "hold" {
		return r, nil
	}
	if terminal(r) {
		return r, e.finish(r)
	}
	if r.Deadline != nil && !time.Now().Before(*r.Deadline) && !stopped(r) {
		next := r
		next.Control = "expired"
		return e.save(r, next)
	}
	if err := e.verifyPrerequisites(r); err != nil {
		return r, err
	}
	if r.Index == 10 && !r.LaunchClaimed {
		if err := e.verifyRecoveryCause(r); err != nil {
			return e.hold(r, "recovery cause unavailable: "+err.Error())
		}
	}
	if r.LaunchClaimed {
		job, err := e.manager.Get(r.JobID)
		if err != nil {
			if !r.LaunchAborted && !r.LaunchAt.IsZero() && time.Since(r.LaunchAt) < 30*time.Second {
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
		if job.State == jobs.Queued || job.State == jobs.Running || job.State == jobs.Cancelling {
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
		case r.Index < 10 && stopped(r):
			n.Recovery = &RecoveryCause{Index: r.Index, JobID: r.JobID, Supervisor: r.Supervisor, LaunchAborted: r.LaunchAborted, Stopped: success}
			n.Index = 10
			n.State = "rollback"
		case !success && r.Index >= 10:
			return e.hold(r, "recovery workflow failed")
		case !success:
			n.Recovery = &RecoveryCause{Index: r.Index, JobID: r.JobID, Supervisor: r.Supervisor, LaunchAborted: r.LaunchAborted}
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
			err = e.finish(n)
		}
		return next, err
	}
	if r.Control == "paused" {
		return r, nil
	}
	if stopped(r) && r.Index < 10 {
		return e.stopBeforeDispatch(r)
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
	if root != r.Root || planDigest(raw, r.Schema) != r.Fingerprint {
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
	if r.Index < 10 && r.Deadline != nil && !n.LaunchAt.Before(*r.Deadline) {
		next := r
		next.Control = "expired"
		return e.save(r, next)
	}
	n.LaunchProtocol = jobs.ManagedLaunchProtocol
	n.LaunchAborted = false
	n.Supervisor, err = jobs.CurrentOwnerIdentity()
	if err != nil {
		return e.hold(r, "launch supervisor cannot be bound")
	}
	n.JobID = stageJobID(r.ID, r.Index)
	n.State = "running"
	if r.Index >= 10 {
		n.State = r.State
	}
	n, err = e.save(r, n)
	if err != nil {
		return n, err
	}
	// A pipe gate cannot execute until immutable owner proof is committed.
	_, err = e.manager.StartWithOptions(plan.Command, plan.Args, r.Root, jobs.StartOptions{ReservedID: n.JobID, PrivateTemp: true, Timeout: time.Duration(min(plan.TimeoutSeconds, 300)) * time.Second, OutputLimitBytes: min(plan.OutputLimitBytes, 16384), MemoryLimitBytes: 512 * 1024 * 1024, CPUQuotaPercent: 50, CPUTimeLimit: 300 * time.Second, ProcessLimit: 32, Env: map[string]string{"GOMAXPROCS": "1", "GOMEMLIMIT": "384MiB"}})
	if err != nil {
		aborted := n
		aborted.LaunchAborted = true
		aborted.State = "reconciling"
		aborted.Reason = "launch returned without acceptance: " + err.Error()
		e.rememberAbort(n, aborted.Reason)
		saved, saveErr := e.save(n, aborted)
		if saveErr == nil {
			e.forgottenAbort(n)
		}
		return saved, saveErr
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
		n.Recovery = &RecoveryCause{Index: r.Index, JobID: r.JobID, Supervisor: r.Supervisor, LaunchAborted: r.LaunchAborted, MissingReceipt: true}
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
	if _, err := e.db.Get(claimKey(r.Root)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if r.State == "cancelled" {
		return e.releaseUnstarted(r)
	}
	if err := e.verifyPrerequisites(r); err != nil {
		return err
	}
	id := stageJobID(r.ID, r.Index)
	return e.manager.WithGoneOwner(r.Root, id, func(job jobs.Snapshot) error {
		plan := r.Plans[r.Index]
		gotArgs, _ := json.Marshal(job.Args)
		wantArgs, _ := json.Marshal(plan.Args)
		if job.State != jobs.Done || job.ExitCode == nil || *job.ExitCode != 0 ||
			job.Workdir != r.Root || job.Command != plan.Command || string(gotArgs) != string(wantArgs) {
			return errors.New("terminal stage receipt unverified: HOLD")
		}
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

const maintenanceCursorPrefix = "mcpshka-maintenance-v2:"

// Legacy cursors contain only the claim key. v2 persists a monotonically
// increasing generation so repeated passes over a single claim still have
// distinct CAS operands. Corrupt cursors are HOLD rather than reset-to-start.
func decodeMaintenanceCursor(raw []byte) (string, uint64, error) {
	if len(raw) == 0 {
		return "", 0, nil
	}
	stored := string(raw)
	var generation uint64
	if strings.HasPrefix(stored, maintenanceCursorPrefix) {
		payload := strings.TrimPrefix(stored, maintenanceCursorPrefix)
		if len(payload) <= 17 || payload[16] != ':' {
			return "", 0, errors.New("invalid workflow maintenance cursor: HOLD")
		}
		var err error
		generation, err = strconv.ParseUint(payload[:16], 16, 64)
		if err != nil || fmt.Sprintf("%016x", generation) != payload[:16] || generation == 0 {
			return "", 0, errors.New("invalid workflow maintenance generation: HOLD")
		}
		stored = payload[17:]
	}
	if !strings.HasPrefix(stored, "pipelines/v1/claims/") ||
		len(stored) > 256 || len(stored) == len("pipelines/v1/claims/") {
		return "", 0, errors.New("invalid workflow maintenance claim: HOLD")
	}
	for _, char := range stored[len("pipelines/v1/claims/"):] {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'z' || char == '-' || char == '_') {
			return "", 0, errors.New("invalid workflow maintenance cursor suffix: HOLD")
		}
	}
	return stored, generation, nil
}

func nextMaintenanceCursor(previous []byte, key string) ([]byte, error) {
	_, generation, err := decodeMaintenanceCursor(previous)
	if err != nil {
		return nil, err
	}
	if generation == ^uint64(0) {
		return nil, errors.New("workflow maintenance cursor overflow: HOLD")
	}
	if _, _, err := decodeMaintenanceCursor([]byte(key)); err != nil {
		return nil, err
	}
	return []byte(fmt.Sprintf("%s%016x:%s", maintenanceCursorPrefix, generation+1, key)), nil
}

// advanceMaintenanceCursor must acquire the exact SQLite cursor generation
// before allowing a stage to Tick. A second maintenance worker observing a
// stale cursor loses admission: the cursor is not merely advisory pagination.
func (e *Engine) advanceMaintenanceCursor(key string, previous, next []byte) error {
	var (
		advanced bool
		err      error
	)
	if previous == nil {
		advanced, err = e.db.PutIfAbsent(key, next)
	} else {
		advanced, err = e.db.Replace(key, previous, next)
	}
	if err != nil {
		return err
	}
	if !advanced {
		return errors.New("pipeline maintenance cursor changed: HOLD")
	}
	return nil
}

// Maintain advances at most one transition per active run and ten runs per pass.
// Durable admission prevents restarting an effect after a lost server response.
func (e *Engine) Maintain() error {
	if e.db == nil {
		return nil
	}
	completionErr := e.maintainCompletion()
	keys, err := e.db.List("pipelines/v1/claims/")
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return completionErr
	}
	cursorKey := "pipelines/v1/maintenance_cursor"
	previous, err := e.db.Get(cursorKey)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lastKey, _, err := decodeMaintenanceCursor(previous)
	if err != nil {
		return err
	}
	start := sort.SearchStrings(keys, lastKey)
	if start < len(keys) && keys[start] == lastKey {
		start++
	}
	firstError := completionErr
	for i := 0; i < min(len(keys), 10); i++ {
		key := keys[(start+i)%len(keys)]
		next, err := nextMaintenanceCursor(previous, key)
		if err != nil {
			return err
		}
		if err := e.advanceMaintenanceCursor(cursorKey, previous, next); err != nil {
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
	if err := e.requireWorkflowClaim(r); err != nil {
		return r, err
	}
	_, plans, err := e.plans(r.Root, r.Pipeline)
	if err != nil {
		return r, err
	}
	raw, _ := json.Marshal(plans)
	if planDigest(raw, r.Schema) != r.Fingerprint {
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
		if job.State == jobs.Unknown || job.State == jobs.Queued || job.State == jobs.Running || job.State == jobs.Cancelling {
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
