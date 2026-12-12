// Package gitcontrol binds provider APIs and a bounded Git worker to durable
// receipts. MCP bindings live in mcpserver; the operation is independent of it.
package gitcontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mcpshka/internal/effectreconcile"
	"mcpshka/internal/failure"
	"mcpshka/internal/forgeci"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"path/filepath"
	"strings"
	"time"
)

type Auth func(context.Context, string) error
type Principal func(context.Context) (string, error)
type QueryInput struct {
	Cleanup  *gitprovider.CleanupInput `json:"cleanup,omitempty"`
	Provider string                    `json:"provider" jsonschema:"github, gitverse or moshub."`
	Action   string                    `json:"action" jsonschema:"capabilities, whoami, list, get, branches, ci_runs, release or prune_preview (the latter two GitHub only)."`
	Owner    string                    `json:"owner,omitempty"`
	Repo     string                    `json:"repo,omitempty"`
	Tag      string                    `json:"tag,omitempty" jsonschema:"Stable release tag for the release query, e.g. v1.3.7."`
}
type ChangeInput struct {
	Cleanup        *gitprovider.CleanupInput `json:"cleanup,omitempty"`
	PlanSHA256     string                    `json:"plan_sha256,omitempty" jsonschema:"Exact digest from prune_preview."`
	Provider       string                    `json:"provider" jsonschema:"github, gitverse or moshub."`
	Action         string                    `json:"action" jsonschema:"create, update, collaborator, fork, publish_release or prune_branches (last three GitHub only)."`
	Owner          string                    `json:"owner"`
	Repo           string                    `json:"repo"`
	ParentOwner    string                    `json:"parent_owner,omitempty"`
	ParentRepo     string                    `json:"parent_repo,omitempty"`
	Description    string                    `json:"description,omitempty"`
	Tag            string                    `json:"tag,omitempty" jsonschema:"Stable numeric tag for publish_release."`
	Commit         string                    `json:"commit,omitempty" jsonschema:"Exact reviewed 40-hex commit at remote main for publish_release."`
	ReleaseTitle   string                    `json:"release_title,omitempty"`
	ReleaseNotes   string                    `json:"release_notes,omitempty"`
	Private        *bool                     `json:"private,omitempty"`
	Changes        map[string]any            `json:"changes,omitempty"`
	Collaborator   string                    `json:"collaborator,omitempty"`
	Permission     string                    `json:"permission,omitempty"`
	AdminSessionID string                    `json:"admin_session_id"`
	IdempotencyKey string                    `json:"idempotency_key"`
}
type PushInput struct {
	Provider       string `json:"provider"`
	Owner          string `json:"owner"`
	Repo           string `json:"repo"`
	Path           string `json:"path"`
	LeaseToken     string `json:"lease_token"`
	AdminSessionID string `json:"admin_session_id"`
	IdempotencyKey string `json:"idempotency_key"`
}
type ChangeResult struct {
	Action   string `json:"action"`
	Provider string `json:"provider"`
	State    string `json:"state"`
	Result   any    `json:"result,omitempty"`
}

func Query(ctx context.Context, in QueryInput) (map[string]any, error) {
	c, err := gitprovider.New(gitprovider.Site(in.Provider))
	if err != nil {
		return nil, err
	}
	switch in.Action {
	case "capabilities":
		return map[string]any{"capabilities": c.Capability()}, nil
	case "whoami":
		name, err := c.WhoAmI(ctx)
		return map[string]any{"provider": in.Provider, "login": name}, err
	case "list":
		repos, err := c.List(ctx)
		return map[string]any{"provider": in.Provider, "repositories": repos}, err
	case "get":
		repo, err := c.Get(ctx, in.Owner, in.Repo)
		return map[string]any{"provider": in.Provider, "repository": repo}, err
	case "branches":
		branches, err := c.Branches(ctx, in.Owner, in.Repo)
		return map[string]any{"provider": in.Provider, "branches": branches}, err
	case "release":
		release, err := c.Release(ctx, in.Owner, in.Repo, in.Tag)
		return map[string]any{"provider": in.Provider, "release": release}, err
	case "prune_preview":
		if in.Cleanup == nil {
			return nil, errors.New("exact cleanup input required")
		}
		plan, err := c.PreviewCleanup(ctx, in.Owner, in.Repo, *in.Cleanup)
		return map[string]any{"cleanup": plan}, err
	case "ci_runs":
		runs, err := c.CIRuns(ctx, in.Owner, in.Repo)
		return map[string]any{"provider": in.Provider, "runs": runs}, err
	default:
		return nil, gitprovider.ErrUnsupported
	}
}
func validKey(key string) bool {
	return key != "" && len(key) <= 180 && !strings.ContainsAny(key, "\r\n\x00")
}
func Change(ctx context.Context, in ChangeInput, db *idempotency.Store, authenticate Auth, who Principal) (ChangeResult, error) {
	if !validKey(in.IdempotencyKey) {
		return ChangeResult{}, errors.New("idempotency key required")
	}
	if err := authenticate(ctx, in.AdminSessionID); err != nil {
		return ChangeResult{}, err
	}
	c, err := gitprovider.New(gitprovider.Site(in.Provider))
	if err != nil {
		return ChangeResult{}, err
	}
	switch in.Action {
	case "create":
		if in.Private == nil {
			return ChangeResult{}, errors.New("private must be explicit")
		}
	case "fork":
		if in.Provider != "github" || in.ParentOwner == "" || in.ParentRepo == "" || in.Private == nil || *in.Private {
			return ChangeResult{}, errors.New("GitHub fork requires upstream parent and explicit public visibility")
		}
	case "update":
		if len(in.Changes) == 0 {
			return ChangeResult{}, errors.New("update fields required")
		}
	case "publish_release":
		if in.Provider != "github" {
			return ChangeResult{}, gitprovider.ErrUnsupported
		}
		if err := releaseInput(in).Validate(); err != nil {
			return ChangeResult{}, err
		}
	case "prune_branches":
		if in.Provider != "github" || in.Cleanup == nil || len(in.PlanSHA256) != 64 {
			return ChangeResult{}, errors.New("GitHub cleanup input and preview digest required")
		}
	case "collaborator":
		if in.Collaborator == "" || in.Permission == "" {
			return ChangeResult{}, errors.New("collaborator and permission required")
		}
	default:
		return ChangeResult{}, gitprovider.ErrUnsupported
	}
	owner, err := who(ctx)
	if err != nil {
		return ChangeResult{}, err
	}
	key := "git-provider:" + owner + ":" + in.IdempotencyKey
	if in.Action == "publish_release" {
		return changeRelease(ctx, c, in, db, key, owner)
	}
	if in.Action == "prune_branches" {
		return idempotency.Run(db, key, "git_provider_change", in, func() (ChangeResult, error) {
			plan, err := c.ApplyCleanup(ctx, in.Owner, in.Repo, *in.Cleanup, in.PlanSHA256)
			out := ChangeResult{Action: in.Action, Provider: in.Provider, State: plan.State, Result: plan}
			if errors.Is(err, gitprovider.ErrUnknownEffect) {
				return out, failure.NewHold(failure.FencedUnknown, "BRANCH_CLEANUP_UNVERIFIED", "git_provider_change", "read remote branches before any retry", nil)
			}
			return out, err
		})
	}
	act := func() (ChangeResult, error) {
		result := ChangeResult{Action: in.Action, Provider: in.Provider}
		switch in.Action {
		case "fork":
			repo, e := c.Fork(ctx, in.ParentOwner, in.ParentRepo, in.Owner, in.Repo)
			result.State = repo.State
			result.Result = repo
			return result, e
		case "create":
			repo, e := c.Create(ctx, in.Owner, in.Repo, in.Description, *in.Private)
			result.State = repo.State
			result.Result = repo
			return result, e
		case "update":
			repo, e := c.Update(ctx, in.Owner, in.Repo, in.Changes)
			result.State = repo.State
			result.Result = repo
			return result, e
		case "collaborator":
			e := c.Collaborator(ctx, in.Owner, in.Repo, in.Collaborator, in.Permission)
			// PUT is accepted but no independent GET proving access yet.
			result.State = "SUBMITTED_UNVERIFIED"
			return result, e
		}
		return result, fmt.Errorf("unsupported Git provider action")
	}
	if in.Action == "create" || in.Action == "fork" {
		target := effectreconcile.Target{Kind: "provider-" + in.Action, Action: in.Action, Provider: in.Provider, Namespace: in.Owner, Name: in.Repo, Parent: in.ParentOwner + "/" + in.ParentRepo, Private: *in.Private}
		return effectreconcile.Run(ctx, db, key, "git_provider_change", in.IdempotencyKey, owner, in, func() (effectreconcile.Target, string, error) {
			return target, "", nil
		}, effectreconcile.ProviderProbe(c.Get), act)
	}
	return idempotency.Run(db, key, "git_provider_change", in, func() (ChangeResult, error) {
		result, err := act()
		if errors.Is(err, gitprovider.ErrUnknownEffect) {
			return result, failure.NewHold(failure.FencedUnknown, "PROVIDER_EFFECT_UNVERIFIED", "git_provider_change", "verify the original provider resource", nil)
		}
		return result, err
	})
}
func Push(ctx context.Context, in PushInput, m *jobs.Manager, db *idempotency.Store, authenticate Auth, who Principal) (jobs.Snapshot, error) {
	if !validKey(in.IdempotencyKey) || strings.TrimSpace(in.LeaseToken) == "" {
		return jobs.Snapshot{}, errors.New("idempotency key and lease required")
	}
	if err := authenticate(ctx, in.AdminSessionID); err != nil {
		return jobs.Snapshot{}, err
	}
	switch in.Provider {
	case "github", "gitverse", "moshub":
	default:
		return jobs.Snapshot{}, errors.New("invalid git provider")
	}
	if in.Owner == "" || in.Repo == "" || in.Path == "" {
		return jobs.Snapshot{}, errors.New("exact remote and path required")
	}
	if len(in.Owner) > 100 || len(in.Repo) > 100 {
		return jobs.Snapshot{}, errors.New("remote identity length exceeds limit")
	}
	root, err := m.Policy().ResolveExisting(in.Path)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	if filepath.Clean(in.Path) != root {
		return jobs.Snapshot{}, errors.New("path must be canonical")
	}
	actor, err := who(ctx)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	key := "git-provider-push:" + actor + ":" + in.IdempotencyKey
	payload := in
	sum := sha256.Sum256([]byte(in.LeaseToken))
	payload.LeaseToken = hex.EncodeToString(sum[:])
	return idempotency.Run(db, key, "git_provider_push", payload, func() (jobs.Snapshot, error) {
		args := []string{"git-provider", "push", in.Provider, in.Owner, in.Repo, root}
		return m.StartWithOptions(forgeci.Command, args, root, jobs.StartOptions{
			HolderToken: in.LeaseToken, Timeout: 5 * time.Minute, OutputLimitBytes: 8192, MemoryLimitBytes: 256 << 20,
			CPUTimeLimit: 180 * time.Second, CPUQuotaPercent: 100, ProcessLimit: 32, PrivateTemp: true,
		})
	})
}

// CloneInput fills an empty adopted project directory from a provider.
type CloneInput struct {
	Provider       string `json:"provider" jsonschema:"github, gitverse or moshub."`
	Owner          string `json:"owner"`
	Repo           string `json:"repo"`
	Path           string `json:"path" jsonschema:"/root/repos/<name>: the empty directory project_repo_adopt created."`
	AdminSessionID string `json:"admin_session_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

// Clone is the last onboarding step of a project that exists only on a
// provider (MCP-305): project_repo_preview → project_repo_adopt → clone.
func Clone(ctx context.Context, in CloneInput, m *jobs.Manager, db *idempotency.Store, authenticate Auth, who Principal) (jobs.Snapshot, error) {
	if !validKey(in.IdempotencyKey) {
		return jobs.Snapshot{}, errors.New("idempotency key required")
	}
	if err := authenticate(ctx, in.AdminSessionID); err != nil {
		return jobs.Snapshot{}, err
	}
	switch in.Provider {
	case "github", "gitverse", "moshub":
	default:
		return jobs.Snapshot{}, errors.New("invalid git provider")
	}
	if in.Owner == "" || in.Repo == "" || in.Path == "" || len(in.Owner) > 100 || len(in.Repo) > 100 {
		return jobs.Snapshot{}, errors.New("exact remote and path required")
	}
	root, err := m.Policy().ResolveExisting(in.Path)
	if err != nil {
		return jobs.Snapshot{}, fmt.Errorf("%w; create it first: project_repo_preview path=%s → project_repo_adopt (Face ID)", err, filepath.Clean(in.Path))
	}
	if filepath.Clean(in.Path) != root {
		return jobs.Snapshot{}, errors.New("path must be canonical")
	}
	actor, err := who(ctx)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	return idempotency.Run(db, "git-provider-clone:"+actor+":"+in.IdempotencyKey, "git_provider_clone", in, func() (jobs.Snapshot, error) {
		args := []string{"git-provider", "clone", in.Provider, in.Owner, in.Repo, root}
		return m.StartWithOptions(forgeci.Command, args, root, jobs.StartOptions{
			Timeout: 5 * time.Minute, OutputLimitBytes: 8192, MemoryLimitBytes: 512 << 20,
			CPUTimeLimit: 240 * time.Second, CPUQuotaPercent: 100, ProcessLimit: 32, PrivateTemp: true,
		})
	})
}
