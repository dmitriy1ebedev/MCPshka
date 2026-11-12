package mcpserver

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/forgeci"
	"mcpshka/internal/jobs"
)

type GitProviderPushInput struct {
	Provider       string `json:"provider" jsonschema:"github, gitverse or moshub."`
	Owner          string `json:"owner" jsonschema:"Exact remote repository owner."`
	Repo           string `json:"repo" jsonschema:"Exact remote repository name."`
	Path           string `json:"path" jsonschema:"Canonical existing local repository root under /root/repos."`
	LeaseToken     string `json:"lease_token" jsonschema:"Current holder token for this exact repository; no parallel project writer."`
	AdminSessionID string `json:"admin_session_id" jsonschema:"Active owner-bound Face ID administrative window."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Stable task key; reconcile UNKNOWN before retry, never force push."`
}

func registerGitProviderPush(r *toolRegistry, m *jobs.Manager) {
	closed := false
	addTool(r, &mcp.Tool{
		Name:        "git_provider_push",
		Description: "Submit a bounded, non-forced full Git HEAD-history push to the exact preconfigured provider HTTPS remote. Requires owner Face ID, canonical project lease, credentials from a protected service token file, clean tree, full reachable patch-history secret scan, and remote SHA reconciliation. Safe job receipt; inspect with job_wait then job_output. Never exposes token or runs shell.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GitProviderPushInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" || strings.TrimSpace(in.LeaseToken) == "" {
			return nil, jobs.Snapshot{}, errors.New("idempotency key and current project lease required")
		}
		if err := gitProviderAdmin(ctx, in.AdminSessionID); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if _, err := gitProviderPushTarget(in); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		root, err := m.Policy().ResolveExisting(in.Path)
		if err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if filepath.Clean(in.Path) != root {
			return nil, jobs.Snapshot{}, errors.New("project path is not canonical")
		}
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, jobs.Snapshot{}, err
		}
		key := "git-provider-push:" + owner + ":" + in.IdempotencyKey
		payload := in
		payload.LeaseToken = holderTokenDigest(in.LeaseToken)
		out, err := runIdempotent(r.store, key, "git_provider_push", payload, func() (jobs.Snapshot, error) {
			args := []string{"git-provider", "push", in.Provider, in.Owner, in.Repo, root}
			return m.StartWithOptions(forgeci.Command, args, root, jobs.StartOptions{
				HolderToken: in.LeaseToken, Timeout: 5 * time.Minute, OutputLimitBytes: 8192, MemoryLimitBytes: 256 << 20,
				CPUTimeLimit: 180 * time.Second, CPUQuotaPercent: 100, ProcessLimit: 32, PrivateTemp: true,
			})
		})
		return nil, out, err
	})
}
func gitProviderPushTarget(in GitProviderPushInput) (string, error) {
	switch in.Provider {
	case "github", "gitverse", "moshub":
	default:
		return "", errors.New("unknown provider")
	}
	if in.Owner == "" || in.Repo == "" || in.Path == "" {
		return "", errors.New("provider owner repo and path required")
	}
	if len(in.Owner) > 100 || len(in.Repo) > 100 {
		return "", errors.New("provider identity too long")
	}
	return in.Provider + "/" + in.Owner + "/" + in.Repo, nil
}
