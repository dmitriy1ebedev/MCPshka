package projectlease

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/deploy"
	"mcpshka/internal/failure"
	"mcpshka/internal/heavyqueue"
	"mcpshka/internal/jobs"
)

func recoveryHold(code, root, message string, cause error) error {
	e := failure.NewHold(failure.EvidenceMissing, code, "projectlease.recovery", message, cause)
	e.NextSafeAction = failure.Action{Tool: "project_context", Arguments: map[string]any{"path": root}}
	return e
}

// recoveryRefusal is for proof failures before any lease or Git mutation.
func recoveryRefusal(code, root, message string, cause error) error {
	if prior := failure.Details(cause); prior != nil {
		refusal := *prior
		refusal.Hold, refusal.NoEffect = false, true
		return &refusal
	}
	refusal := failure.RejectedAs(failure.EvidenceMissing, code, "projectlease.recovery", message, cause)
	refusal.NextSafeAction = failure.Action{Tool: "project_lease_status", Arguments: map[string]any{"path": root}}
	return refusal
}

func ownerFromPreviousBoot(r record, boot string) bool {
	return r.OwnerPID > 0 && r.OwnerStartTicks > 0 && heavyqueue.ValidBootID(r.OwnerBootID) && heavyqueue.ValidBootID(boot) && r.OwnerBootID != boot
}

// Read durable job authority, including queued work and isolated executions
// that have no local PID. A process scan alone cannot see those writers.
func (s *Service) recoveryQuiescent(root string) error {
	if s.database == nil {
		return recoveryHold("job_authority_unavailable", root, "SQLite job authority required", nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := s.recoveryJobs(ctx, root, false); err != nil {
		return recoveryHold("project_jobs_unverified", root, "reconcile project jobs before transfer", err)
	}
	pending, err := deploy.New(s.policy, filepath.Join(filepath.Dir(s.dir), "deploy")).Pending()
	if err != nil || pending {
		return recoveryHold("deployment_state_unverified", root, "deployment authority unavailable or pending", err)
	}
	return nil
}

func (s *Service) recoveryJobs(ctx context.Context, root string, requireSettled bool) error {
	return s.database.ScanComplete(ctx, "jobs/", func(key string, raw []byte) error {
		var j jobs.Snapshot
		if !strings.HasSuffix(key, "/metadata.json") || json.Unmarshal(raw, &j) != nil || j.Workdir == "" {
			return errors.New("job evidence unreadable")
		}
		if j.Workdir != root && !strings.HasPrefix(j.Workdir, root+"/") {
			return nil
		}
		if requireSettled && j.State == jobs.Unknown {
			return errors.New("project job outcome UNKNOWN: " + j.ID)
		}
		gone, err := jobs.RecoveryResourcesGone(j)
		if err != nil {
			return err
		}
		if gone {
			return nil
		}
		return errors.New("project job pending or resources not verified released: " + j.ID)
	})
}

// An unbound remote owner still needs the independent sealed OS boundary.
// A bound owner must additionally be proved gone, even without open files.
func recoveryBoundOwner(r record) error {
	if r.OwnerPID == 0 && r.OwnerStartTicks == 0 && r.OwnerBootID == "" {
		return nil
	}
	gone, err := (jobs.OwnerIdentity{PID: r.OwnerPID, StartTicks: r.OwnerStartTicks, BootID: r.OwnerBootID}).Gone()
	if err != nil || !gone {
		return recoveryHold("owner_identity_unverified", r.ProjectRoot, "owner process must be verified gone", err)
	}
	return nil
}
