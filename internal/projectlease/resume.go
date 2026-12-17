package projectlease

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/authn"
	"mcpshka/internal/deploy"
	"mcpshka/internal/failure"
	"mcpshka/internal/jobs"
	"mcpshka/internal/statestore"
)

type ResumeInput struct {
	Path           string `json:"path"`
	Token          string `json:"token,omitempty" jsonschema:"Current holder token for a voluntary handoff. When omitted, recovery requires the original MCP principal and its active admin_session_id."`
	Owner          string `json:"owner,omitempty" jsonschema:"Display name. Required for a token handoff. Defaults to the current display name during principal recovery."`
	IdempotencyKey string `json:"idempotency_key"`
	AdminSessionID string `json:"admin_session_id,omitempty" jsonschema:"Active administrative session of the authenticated MCP principal. Required when token is omitted."`
}

type resumeJournal struct {
	RequestSHA256 string `json:"request_sha256"`
	Previous      Status `json:"previous"`
	Successor     Status `json:"successor"`
}

// Resume rotates a voluntary handoff token or recovers the original principal's
// interactive lease under its active administrative session.
func (s *Service) Resume(ctx context.Context, in ResumeInput, m *jobs.Manager, deployments *deploy.Service, guard func(string, string) error, requireAdmin func(context.Context, string) error) (AcquireResult, error) {
	byPrincipal := in.Token == ""
	owner := strings.TrimSpace(in.Owner)
	if (!byPrincipal && owner == "") || len(in.Owner) > 128 || in.IdempotencyKey == "" || m == nil || deployments == nil || guard == nil || s.database == nil || s.stateErr != nil {
		return AcquireResult{}, errors.New("valid owner, idle project and durable authority required")
	}
	root, err := s.projectRoot(in.Path)
	if err != nil {
		return AcquireResult{}, err
	}
	in.Path = root
	principal := authn.Principal(ctx)
	if byPrincipal && principal == "" {
		return AcquireResult{}, principalResumeRefusal(root)
	}
	request, _ := json.Marshal(in)
	if byPrincipal {
		request = append(request, []byte("\x00"+principal)...)
	}
	sum := sha256.Sum256(request)
	digest := hex.EncodeToString(sum[:])
	journalKey := "project-lease-resumes/v1/" + digest
	key := "leases/" + filepath.Base(s.leasePath(root))
	var out AcquireResult
	err = m.WithIdleProject(root, func() error {
		if err := guard(root, ""); err != nil {
			return err
		}
		return s.withInteractiveFences([]string{root}, nil, func() error {
			raw, err := s.database.Get(key)
			if err != nil {
				if revoked, ok := s.Revoked(in.Token); ok {
					return revoked
				}
				if os.IsNotExist(err) {
					return recoveryRefusal("LEASE_NOT_HELD", root, "no current project lease to resume", err)
				}
				return err
			}
			old, err := decodeRecord(raw)
			if err != nil {
				return err
			}
			var deploymentPin []statestore.PrefixPin
			if byPrincipal {
				if old.Principal != principal || !recoverableInteractive(old, root) {
					return principalResumeRefusal(root)
				}
				if err := requireResumeAdmin(ctx, in.AdminSessionID, requireAdmin); err != nil {
					return err
				}
				checkCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
				defer cancel()
				if err := s.recoveryJobs(checkCtx, root, true); err != nil {
					return recoveryRefusal("project_jobs_unverified", root, "reconcile project jobs before resume", err)
				}
				pin, err := s.database.PinPrefix("deploys/")
				if err != nil {
					return recoveryRefusal("deployment_state_unverified", root, "cannot pin deployment state before resume", err)
				}
				deploymentPin = []statestore.PrefixPin{pin}
			}
			pending, err := deployments.Pending()
			if err != nil || pending {
				if byPrincipal {
					return recoveryRefusal("deployment_state_unverified", root, "reconcile deployment before resume", err)
				}
				return recoveryHold("deployment_state_unverified", root, "reconcile deployment before resume", err)
			}
			if raw, err := s.database.Get(journalKey); err == nil {
				var j resumeJournal
				if json.Unmarshal(raw, &j) != nil || j.RequestSHA256 != digest {
					return errors.New("resume journal invalid: HOLD")
				}
				if (old.Principal != "" && old.Principal != principal) || old.Owner != j.Successor.Owner || old.ExecutionID != j.Successor.ExecutionID || old.Generation != j.Successor.Generation || leaseIdentity(old) != j.Successor.LeaseID {
					return recoveryRefusal("STALE_RESUME_RECEIPT", root, "resume receipt is stale: reconcile current holder", nil)
				}
				out = AcquireResult{Status: publicStatus(old), Token: old.Token}
				return nil
			} else if !os.IsNotExist(err) {
				return err
			}
			if !byPrincipal {
				if subtle.ConstantTimeCompare([]byte(in.Token), []byte(old.Token)) != 1 {
					if revoked, ok := s.Revoked(in.Token); ok {
						return revoked
					}
					return recoveryRefusal("LEASE_TOKEN_MISMATCH", root, "lease receipt belongs to a previous holder: reconcile", nil)
				}
				if err := holderReconcile(publicStatus(old)); err != nil {
					return err
				}
			}
			if old.Generation == ^uint64(0) {
				return recoveryRefusal("LEASE_GENERATION_EXHAUSTED", root, "lease generation exhausted", nil)
			}
			next, err := resumedRecord(old, principal, owner)
			if err != nil {
				return err
			}
			replacement, _ := json.Marshal(next)
			journal, _ := json.Marshal(resumeJournal{RequestSHA256: digest, Previous: publicStatus(old), Successor: publicStatus(next)})
			ok, err := s.database.ReplaceWithJournalUnlessGate(key, raw, replacement, journalKey, journal, s.unprivilegedWriterGate(root), deploymentPin...)
			if err != nil {
				e := failure.NewHold(failure.FencedUnknown, "RESUME_OUTCOME_UNKNOWN", "projectlease.Resume", "resume CAS outcome UNKNOWN; reconcile then repeat identical request", err)
				e.NextSafeAction = failure.Action{Tool: "project_lease_status", Arguments: map[string]any{"path": root}}
				return e
			}
			if !ok {
				return recoveryRefusal("LEASE_CHANGED", root, "writer admission changed during resume", nil)
			}
			out = AcquireResult{Status: publicStatus(next), Token: next.Token}
			return nil
		})
	})
	return out, err
}

func resumedRecord(old record, principal, owner string) (record, error) {
	token, err := randomToken()
	if err != nil {
		return record{}, err
	}
	execution, err := randomToken()
	if err != nil {
		return record{}, err
	}
	if owner == "" {
		owner = old.Owner
	}
	now := time.Now().UTC()
	return record{LeaseID: leaseIdentity(old), Generation: old.Generation + 1, ProjectRoot: old.ProjectRoot, CommonGitDir: old.CommonGitDir, Owner: owner, Principal: principal, Token: token, ExecutionID: execution[:32], AcquiredAt: now, HeartbeatAt: now}, nil
}

func recoverableInteractive(r record, root string) bool {
	return r.ProjectRoot == root && r.OwnerJobID == "" && r.OwnerPID == 0 && r.OwnerStartTicks == 0 && r.OwnerBootID == "" &&
		validExecutionID(r.ExecutionID) && r.Generation > 0 && !r.HeartbeatAt.Before(r.AcquiredAt) && !r.HeartbeatAt.After(time.Now().UTC())
}

func principalResumeRefusal(root string) error {
	e := failure.RejectedAs(failure.EvidenceMissing, "LEASE_PRINCIPAL_UNVERIFIED", "projectlease.Resume", "current interactive lease is not bound to this authenticated MCP principal", nil)
	e.NextSafeAction = failure.Action{Tool: "lease_recover", Arguments: map[string]any{"action": "review", "path": root}}
	return e
}

func requireResumeAdmin(ctx context.Context, session string, require func(context.Context, string) error) error {
	var cause error
	if require != nil {
		cause = require(ctx, session)
		if cause == nil {
			return nil
		}
	}
	e := failure.RejectedAs(failure.AuthRequired, "LEASE_ADMIN_SESSION_REQUIRED", "projectlease.Resume", "an active Face ID window for this MCP principal is required", cause)
	e.NextSafeAction = failure.Action{Tool: "admin_session_status", Arguments: map[string]any{"session_id": session}}
	if detail := failure.Details(cause); detail != nil {
		e.AuthWindow = detail.AuthWindow
		e.NextSafeAction = detail.NextSafeAction
	}
	return e
}

func decodeRecord(data []byte) (record, error) {
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return record{}, fmt.Errorf("decode lease: %w", err)
	}
	if r.ProjectRoot == "" || r.Owner == "" || r.Token == "" || r.AcquiredAt.IsZero() {
		return record{}, errors.New("invalid lease record")
	}
	return r, nil
}
