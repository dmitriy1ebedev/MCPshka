package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/deploy"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/roadmapscan"
	"mcpshka/internal/workflow"
	"os"
	"path/filepath"
	"time"
)

type WorkYieldInput struct {
	Path             string `json:"path"`
	Token            string `json:"token"`
	LeaseID          string `json:"lease_id"`
	Generation       uint64 `json:"generation"`
	ExecutionID      string `json:"execution_id"`
	ExpectedRevision string `json:"expected_revision"`
	IdempotencyKey   string `json:"idempotency_key"`
}
type WorkYieldStatusInput struct {
	YieldID string `json:"yield_id"`
}
type WorkYieldResult struct {
	State       string              `json:"state"`
	YieldID     string              `json:"yield_id"`
	ProjectRoot string              `json:"project_root"`
	LeaseID     string              `json:"lease_id"`
	Generation  uint64              `json:"generation"`
	ExecutionID string              `json:"execution_id"`
	Revision    string              `json:"revision"`
	Git         gitops.StatusResult `json:"git"`
	RoadmapSHA  string              `json:"roadmap_sha256,omitempty"`
	CapturedAt  time.Time           `json:"captured_at"`
	Reason      string              `json:"reason,omitempty"`
}
type yieldJournal struct {
	OwnerHash string          `json:"owner_hash"`
	InputHash string          `json:"input_hash"`
	Result    WorkYieldResult `json:"result"`
}

func yieldHash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func yieldProof(m *jobs.Manager, ctx context.Context, id string) (yieldJournal, error) {
	var out yieldJournal
	if len(id) != 64 {
		return out, errors.New("invalid yield id")
	}
	if _, e := hex.DecodeString(id); e != nil {
		return out, errors.New("invalid yield id")
	}
	if m.Database() == nil {
		return out, errors.New("durable SQLite journal unavailable")
	}
	raw, e := m.Database().Get("project-yields/v1/" + id)
	if e != nil {
		return out, e
	}
	if e = json.Unmarshal(raw, &out); e != nil {
		return out, e
	}
	if out.OwnerHash != yieldHash(uploadOwner(ctx)) || out.Result.YieldID != id || out.Result.State != "RELEASED" {
		return yieldJournal{}, errors.New("yield proof unavailable to this identity")
	}
	return out, nil
}
func workYield(ctx context.Context, m *jobs.Manager, s *projectlease.Service, in WorkYieldInput) (WorkYieldResult, error) {
	var out WorkYieldResult
	if in.Path == "" || in.Token == "" || in.LeaseID == "" || in.Generation == 0 || in.ExecutionID == "" || in.ExpectedRevision == "" || len(in.IdempotencyKey) < 1 || len(in.IdempotencyKey) > 256 {
		return out, errors.New("pinned holder, revision and bounded retry key required")
	}
	if e := ctx.Err(); e != nil {
		return out, e
	}
	raw, e := json.Marshal(in)
	if e != nil || len(raw) > 4096 {
		return out, errors.New("yield input exceeds budget")
	}
	owner := yieldHash(uploadOwner(ctx))
	id := yieldHash(owner + "\x00" + in.IdempotencyKey)
	fingerprint := yieldHash(string(raw))
	prior, e := yieldProof(m, ctx, id)
	if e == nil {
		if prior.InputHash != fingerprint {
			return out, errors.New("yield identity reused with changed input")
		}
		return prior.Result, nil
	}
	if !os.IsNotExist(e) {
		return out, e
	}
	git := gitops.New(m.Policy())
	root, e := git.RepoRoot(in.Path)
	if e != nil {
		return out, e
	}
	out = WorkYieldResult{State: "HOLD", YieldID: id, ProjectRoot: root, LeaseID: in.LeaseID, Generation: in.Generation, ExecutionID: in.ExecutionID}
	activity := m.ProjectActivity(root, 16)
	if activity.Count != 0 || activity.Truncated {
		out.Reason = "active or UNKNOWN project jobs"
		return out, nil
	}
	e = m.WithIdleProject(root, func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := workflow.New(m).Guard(root, ""); e != nil {
			return e
		}
		pending, e := deploy.New(m.Policy(), filepath.Join(filepath.Dir(m.StateDir()), "deploys")).Pending()
		if e != nil {
			return e
		}
		if pending {
			return errors.New("deployment pending: HOLD")
		}
		revision, e := git.Revision(root)
		if e != nil {
			return e
		}
		if revision != in.ExpectedRevision {
			return errors.New("Git revision changed: HOLD")
		}
		status, e := git.Status(root, 8192)
		if e != nil {
			return e
		}
		if status.Truncated {
			return errors.New("Git evidence truncated: HOLD")
		}
		out.Revision = revision
		out.Git = status
		out.CapturedAt = time.Now().UTC()
		roadmapPath := filepath.Join(root, "ROADMAP.md")
		if _, statErr := os.Lstat(roadmapPath); statErr == nil {
			scan, scanErr := roadmapscan.Load(roadmapPath, "")
			if scanErr != nil {
				return scanErr
			}
			out.RoadmapSHA = scan.SHA256
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
		out.State = "RELEASED"
		journal, e := json.Marshal(yieldJournal{OwnerHash: owner, InputHash: fingerprint, Result: out})
		if e != nil || len(journal) > 32768 {
			return errors.New("yield checkpoint exceeds budget")
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		_, e = s.ReleasePinnedWithJournal(root, in.Token, in.LeaseID, in.Generation, in.ExecutionID, "project-yields/v1/"+id, journal)
		return e
	})
	if e != nil {
		// A lost commit reply is reconciled against the immutable atomic proof.
		if prior, probe := yieldProof(m, ctx, id); probe == nil && prior.InputHash == fingerprint {
			return prior.Result, nil
		}
		out.State = "HOLD"
		out.Reason = e.Error()
		return out, nil
	}
	return out, nil
}
func registerWorkYield(r *toolRegistry, m *jobs.Manager, s *projectlease.Service) {
	r.yieldRecovery = func(ctx context.Context, tool, key string, input map[string]any) (WorkYieldResult, error) {
		var request WorkYieldInput
		if len(input) == 0 {
			return WorkYieldResult{}, errors.New("exact yield input required for recovery")
		}
		if tool == "exec_start" {
			args, ok := input["args"].([]any)
			if !ok || len(args) != 2 {
				return WorkYieldResult{}, errors.New("exact compatibility yield input required")
			}
			raw, ok := args[1].(string)
			if !ok || len(raw) > 4096 {
				return WorkYieldResult{}, errors.New("invalid yield input")
			}
			if e := json.Unmarshal([]byte(raw), &request); e != nil {
				return WorkYieldResult{}, e
			}
		} else if tool == "project_work_yield" {
			raw, e := json.Marshal(input)
			if e != nil || len(raw) > 4096 {
				return WorkYieldResult{}, errors.New("invalid yield input")
			}
			if e = json.Unmarshal(raw, &request); e != nil {
				return WorkYieldResult{}, e
			}
		} else {
			return WorkYieldResult{}, errors.New("invalid yield tool")
		}
		if request.IdempotencyKey != key {
			return WorkYieldResult{}, errors.New("yield retry identity changed")
		}
		proof, e := yieldProof(m, ctx, yieldHash(yieldHash(uploadOwner(ctx))+"\x00"+key))
		if e != nil {
			return WorkYieldResult{}, e
		}
		raw, e := json.Marshal(request)
		if e != nil || proof.InputHash != yieldHash(string(raw)) {
			return WorkYieldResult{}, errors.New("historical proof does not match this request")
		}
		return proof.Result, nil
	}

	addTool(r, &mcp.Tool{Name: "project_work_yield", Description: "Voluntary end of an AI work segment before its final user report. Close mutation admission, verify idle jobs/workflow/deploy and pinned Git/holder, atomically save a bounded checkpoint and release only that holder. HOLD active/UNKNOWN. No takeover, process fencing or DONE acceptance.", Annotations: &mcp.ToolAnnotations{}}, func(ctx context.Context, req *mcp.CallToolRequest, in WorkYieldInput) (*mcp.CallToolResult, WorkYieldResult, error) {
		out, e := workYield(ctx, m, s, in)
		return nil, out, e
	})
	addTool(r, &mcp.Tool{Name: "project_work_yield_status", Description: "Read immutable historical voluntary-completion proof scoped to the caller. Does not assert the project is currently free.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in WorkYieldStatusInput) (*mcp.CallToolResult, WorkYieldResult, error) {
		out, e := yieldProof(m, ctx, in.YieldID)
		return nil, out.Result, e
	})
}
func workYieldCompat(ctx context.Context, m *jobs.Manager, s *projectlease.Service, in ExecStartInput) (jobs.Snapshot, error) {
	if len(in.Args) != 2 || len(in.Args[1]) > 4096 || len(in.Env) != 0 || in.ApprovalToken != "" || in.PlanHash != "" {
		return jobs.Snapshot{}, errors.New("work-yield requires bounded typed input without overrides")
	}
	if _, e := m.Policy().CheckWorkdir(in.Workdir); e != nil {
		return jobs.Snapshot{}, e
	}
	if _, e := m.Policy().DecideCommand("mcpshka-work-yield", nil); e != nil {
		return jobs.Snapshot{}, e
	}
	var p WorkYieldInput
	if e := json.Unmarshal([]byte(in.Args[1]), &p); e != nil {
		return jobs.Snapshot{}, e
	}
	if p.IdempotencyKey != in.IdempotencyKey {
		return jobs.Snapshot{}, errors.New("work-yield retry keys must match")
	}
	out, e := workYield(ctx, m, s, p)
	if e != nil {
		return jobs.Snapshot{}, e
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return jobs.Snapshot{}, e
	}
	return m.StoreReceipt("mcpshka", []string{"work-yield", out.YieldID, "owner-sha256:" + yieldHash(uploadOwner(ctx))}, in.Workdir, string(raw))
}

func authorizeScopedWorkReceipt(ctx context.Context, m *jobs.Manager, id string) error {
	snapshot, e := m.Get(id)
	if e != nil {
		return e
	}
	if snapshot.Command != "mcpshka" || len(snapshot.Args) == 0 {
		return nil
	}
	expected := 0
	switch snapshot.Args[0] {
	case "work-yield":
		expected = 3
	case "recovery-diagnose":
		expected = 4
	default:
		return nil
	}
	if len(snapshot.Args) != expected || snapshot.Args[2] != "owner-sha256:"+yieldHash(uploadOwner(ctx)) {
		return errors.New("work receipt owner mismatch")
	}
	return nil
}
