package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/rootbroker"
)

type GitProviderQueryInput struct {
	Provider string `json:"provider" jsonschema:"github, gitverse or moshub."`
	Action   string `json:"action" jsonschema:"capabilities, whoami, list, get, branches or ci_runs."`
	Owner    string `json:"owner,omitempty"`
	Repo     string `json:"repo,omitempty"`
}
type GitProviderChangeInput struct {
	Provider       string         `json:"provider" jsonschema:"github, gitverse or moshub."`
	Action         string         `json:"action" jsonschema:"create, update or collaborator. Arbitrary API calls and repository deletion are not accepted."`
	Owner          string         `json:"owner"`
	Repo           string         `json:"repo"`
	Description    string         `json:"description,omitempty"`
	Private        *bool          `json:"private,omitempty" jsonschema:"Explicit visibility for create: true for private, false for public."`
	Changes        map[string]any `json:"changes,omitempty" jsonschema:"update: only name, description, private or archived."`
	Collaborator   string         `json:"collaborator,omitempty"`
	Permission     string         `json:"permission,omitempty"`
	AdminSessionID string         `json:"admin_session_id" jsonschema:"Active owner-bound Face ID administrative window; no shared credentials are exposed."`
	IdempotencyKey string         `json:"idempotency_key" jsonschema:"Required stable request identity; ambiguous effects must be reconciled, never blindly replayed."`
}
type GitProviderChangeResult struct {
	Action   string `json:"action"`
	Provider string `json:"provider"`
	State    string `json:"state"`
	Result   any    `json:"result,omitempty"`
}

func gitProviderAdmin(ctx context.Context, session string) error {
	if strings.TrimSpace(session) == "" {
		return errors.New("owner-bound administrative session required")
	}
	owner, err := adminOwner(ctx)
	if err != nil {
		return err
	}
	view, err := runAdminSession[rootbroker.AdminSessionView](ctx, "status", session, owner)
	if err != nil {
		return err
	}
	if view.ID != session || view.State != "active" {
		return errors.New("Face ID session inactive or not owned by caller")
	}
	return nil
}

func registerGitProviderTools(r *toolRegistry) {
	closed := false
	addTool(r, &mcp.Tool{
		Name:        "git_provider_query",
		Description: "Read typed GitHub, GitVerse, MosHub repository metadata, branches, CI runs, supported operations, authenticated principal or credential readiness. Provider endpoints are fixed and request scope cannot supply arbitrary URLs; no secret contents returned.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GitProviderQueryInput) (*mcp.CallToolResult, map[string]any, error) {
		c, err := gitprovider.New(gitprovider.Site(in.Provider))
		if err != nil {
			return nil, nil, err
		}
		switch in.Action {
		case "capabilities":
			return nil, map[string]any{"capabilities": c.Capability()}, nil
		case "whoami":
			login, err := c.WhoAmI(ctx)
			return nil, map[string]any{"provider": in.Provider, "login": login}, err
		case "list":
			repos, err := c.List(ctx)
			return nil, map[string]any{"provider": in.Provider, "repositories": repos}, err
		case "get":
			out, err := c.Get(ctx, in.Owner, in.Repo)
			return nil, map[string]any{"provider": in.Provider, "repository": out}, err
		case "branches":
			out, err := c.Branches(ctx, in.Owner, in.Repo)
			return nil, map[string]any{"provider": in.Provider, "branches": out}, err
		case "ci_runs":
			out, err := c.CIRuns(ctx, in.Owner, in.Repo)
			return nil, map[string]any{"provider": in.Provider, "runs": out}, err
		}
		return nil, nil, gitprovider.ErrUnsupported
	})
	addTool(r, &mcp.Tool{
		Name:        "git_provider_change",
		Description: "Administer a specific GitHub, GitVerse or MosHub repository with scoped credentials: idempotent create with read-back, typed update or collaborator grant. Requires an active owner-bound Face ID session and durable idempotency key. Never accepts arbitrary API URL, token, shell or repository deletion. UNKNOWN effects are held for reconciliation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GitProviderChangeInput) (*mcp.CallToolResult, GitProviderChangeResult, error) {
		if in.IdempotencyKey == "" || len(in.IdempotencyKey) > 180 {
			return nil, GitProviderChangeResult{}, errors.New("idempotency_key required, at most 180 bytes")
		}
		if err := gitProviderAdmin(ctx, in.AdminSessionID); err != nil {
			return nil, GitProviderChangeResult{}, err
		}
		c, err := gitprovider.New(gitprovider.Site(in.Provider))
		if err != nil {
			return nil, GitProviderChangeResult{}, err
		}
		switch in.Action {
		case "create":
			if in.Private == nil {
				return nil, GitProviderChangeResult{}, errors.New("explicit private parameter required")
			}
		case "update":
			if len(in.Changes) == 0 {
				return nil, GitProviderChangeResult{}, errors.New("explicit update fields required")
			}
		case "collaborator":
			if in.Collaborator == "" || in.Permission == "" {
				return nil, GitProviderChangeResult{}, errors.New("account and permission required")
			}
		default:
			return nil, GitProviderChangeResult{}, gitprovider.ErrUnsupported
		}
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, GitProviderChangeResult{}, err
		}
		key := "git-provider:" + owner + ":" + in.IdempotencyKey
		out, err := runIdempotent(r.store, key, "git_provider_change", in, func() (GitProviderChangeResult, error) {
			result := GitProviderChangeResult{Action: in.Action, Provider: in.Provider}
			switch in.Action {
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
				result.State = "SUBMITTED"
				if e == nil {
					// Avoid claiming an authenticated grant without independent ACL read-back.
					result.State = "ACCEPTED_UNVERIFIED"
				}
				return result, e
			}
			return result, fmt.Errorf("unsupported Git provider operation")
		})
		return nil, out, err
	})
}
