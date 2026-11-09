package mcpserver

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/failure"
	"mcpshka/internal/forgeci"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectci"
)

type ForgeCIInput struct {
	Provider       string `json:"provider" jsonschema:"gitverse, moshub, sourcecraft, gitflic or github — interchangeable CI sites; github pushes as the mcpshka service user over HTTPS with its own token."`
	Mode           string `json:"mode" jsonschema:"plan (local identity only), publish (push the immutable snapshot mcpshka-snapshots/<commit>, which starts that site's CI) or status (read that site's CI for the snapshot); gitverse rerun dispatches snapshot-contracts on the immutable snapshot branch, moshub rerun retries a failed snapshot pipeline; gitverse/sourcecraft/github mirror fast-forwards that site's main to this commit, which must be local main (never forced); github pr opens the pull request into main that GitHub's gating workflows need."`
	Commit         string `json:"commit" jsonschema:"Full 40-hex SHA of any commit in the canonical MCPshka repository, including worktree branches."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key; reusing it returns the original job."`
	LeaseToken     string `json:"lease_token,omitempty" jsonschema:"Optional current interactive lease token: the holder may run CI jobs in its own leased project."`
	Path           string `json:"path,omitempty" jsonschema:"Another H96 project (/root/repos/<name>, e.g. diag, lane): provider=gitverse mode=publish mirrors that commit to its PRIVATE GitVerse repo (created on first use, never public; a mirror: its main is set exactly to this commit, H96 is the source of truth) and starts its .gitverse/workflows CI; mode=status reads that CI (state NO_RUN/RUNNING/PASS/FAIL). Full checks run there instead of loading H96."`
	Workdir        string `json:"workdir,omitempty" jsonschema:"Optional clean immediate sibling worktree sharing the canonical Git store, with its current holder token and HEAD pinned to commit; only plan/publish/status. Never for protected main mirror/PR or deployment."`
}

var forgeSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func forgeJobInput(in ForgeCIInput) ([]string, jobs.StartOptions, error) {
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, jobs.StartOptions{}, errors.New("forge_ci requires retry key")
	}
	if in.Path != "" && filepath.Clean(in.Path) != forgeci.Root {
		if _, err := projectci.RepoName(in.Path); err != nil || in.Provider != "gitverse" || !slices.Contains([]string{"publish", "status", "rerun", "wait"}, in.Mode) || !forgeSHA.MatchString(in.Commit) {
			return nil, jobs.StartOptions{}, failure.Rejected("FORGE_CI_INPUT", "forge_ci", "project CI: provider=gitverse, mode=publish|status|rerun|wait, full 40-hex commit, path=/root/repos/<project>; nothing started", err)
		}
		timeout := 5 * time.Minute
		if in.Mode == "wait" {
			timeout = 30 * time.Minute // one job holds a whole project CI run
		}
		return []string{forgeci.Sub, in.Provider, in.Mode, in.Commit, filepath.Clean(in.Path)}, jobs.StartOptions{
			HolderToken: in.LeaseToken, Timeout: timeout, OutputLimitBytes: 32768, MemoryLimitBytes: 256 << 20,
			CPUTimeLimit: 120 * time.Second, CPUQuotaPercent: 100, ProcessLimit: 64, PrivateTemp: true,
		}, nil
	}
	if _, err := forgeci.Argv(in.Provider, in.Mode, in.Commit); err != nil {
		return nil, jobs.StartOptions{}, failure.Rejected("FORGE_CI_INPUT", "forge_ci", "input rejected before any job started; correct it and retry with the same key", err)
	}
	timeout := 120 * time.Second
	if in.Provider == "gitverse" && in.Mode == "publish" {
		timeout = forgeci.PublishTimeout + 30*time.Second
	}
	// Go runtime threads count against ProcessLimit: 16 made the forge-ci
	// subcommand fail pthread_create at start (BUG-20261024-103).
	return []string{forgeci.Sub, in.Provider, in.Mode, in.Commit}, jobs.StartOptions{
		HolderToken: in.LeaseToken,
		Timeout:     timeout, OutputLimitBytes: 32768, MemoryLimitBytes: 256 << 20,
		CPUTimeLimit: 60 * time.Second, CPUQuotaPercent: 100, ProcessLimit: 64, PrivateTemp: true,
	}, nil
}

// forgeCIWorkdir permits only a pinned, independently leased sibling of the
// canonical repository for immutable CI observations/snapshot publication.
// It does NOT make mirror, PR, protected integration, or deploy independent.
func forgeCIWorkdir(in ForgeCIInput, root string) (string, error) {
	if in.Workdir == "" || in.Workdir == root {
		return root, nil
	}
	reject := func() (string, error) {
		return "", failure.Rejected("FORGE_CI_WORKTREE", "forge_ci",
			"invalid sibling CI scope: no job started; retain protected main writer and reconcile the holder",
			errors.New("requires an immediate non-symlink sibling of the protected Git root, matching Git store and exact HEAD, a holder token, and immutable plan/publish/status"))
	}
	path := filepath.Clean(in.Workdir)
	if path != in.Workdir || !filepath.IsAbs(path) || path == root ||
		filepath.Dir(path) != filepath.Dir(root) || in.LeaseToken == "" ||
		(in.Mode != "plan" && in.Mode != "publish" && in.Mode != "status") {
		return reject()
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return reject()
	}
	git := func(dir string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		argv := append([]string{"-C", dir}, args...)
		raw, err := exec.CommandContext(ctx, "/usr/bin/git", argv...).Output()
		return strings.TrimSpace(string(raw)), err
	}
	rootCommon, err := git(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return reject()
	}
	siblingCommon, err := git(path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || siblingCommon != rootCommon {
		return reject()
	}
	head, err := git(path, "rev-parse", "HEAD")
	if err != nil || head != in.Commit {
		return reject()
	}
	return path, nil
}

func registerForgeCI(r *toolRegistry, m *jobs.Manager, store *idempotency.Store) {
	closed := false
	addTool(r, &mcp.Tool{
		Name:        "forge_ci",
		Description: "Test any MCPshka commit on another CI site without GitHub minutes: publish its immutable snapshot to GitVerse, MosHub, SourceCraft or GitFlic (their CI starts on the snapshot branch), retry the same snapshot with gitverse mode=rerun (workflow_dispatch), keep the site's main in step with mode=mirror (gitverse, sourcecraft, github), then read that CI with mode=status. The sites are interchangeable: when one is down, use another. One bounded job; wait with job_wait, result is the JSON line of job_output. An independent immediate sibling Git worktree may provide its own lease_token and workdir for immutable plan/publish/status only; root writer remains required for mirror/PR/integration/deploy. Any other H96 project (DIAG, Lane…): pass path=/root/repos/<project> with provider=gitverse mode=publish, then mode=wait and job_wait until it ends (a whole CI run in one job; status = one look; infra=true: the CI site failed, not the code → mode=rerun, same commit) — its private GitVerse repo runs the full checks so H96 is not loaded. A passing GitVerse run is sealed for integration with integration_test_prepare evidence=gitverse. UNTRUSTED observation; never authorizes deployment.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ForgeCIInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		args, opts, err := forgeJobInput(in)
		if err != nil {
			return nil, jobs.Snapshot{}, err
		}
		workdir, err := forgeCIWorkdir(in, forgeci.Root)
		if len(args) == 5 { // another project: its own directory
			workdir, err = filepath.Clean(in.Path), nil
		}
		if err != nil {
			return nil, jobs.Snapshot{}, err
		}
		key := uploadOwner(ctx) + "\x00" + in.IdempotencyKey
		payload := in
		payload.LeaseToken = holderTokenDigest(in.LeaseToken)
		out, err := runIdempotent(store, key, "forge_ci", payload, func() (jobs.Snapshot, error) {
			return m.StartWithOptions(forgeci.Command, args, workdir, opts)
		})
		return nil, out, err
	})
}
