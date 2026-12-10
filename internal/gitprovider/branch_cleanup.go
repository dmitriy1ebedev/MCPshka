package gitprovider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mcpshka/internal/failure"
)

const maxBranchCleanup = 32

var cleanupBranchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,159}$`)

type CleanupBranch struct {
	Name        string `json:"name"`
	ExpectedSHA string `json:"expected_sha"`
}

type CleanupInput struct {
	Path          string          `json:"path"`
	ArchivePrefix string          `json:"archive_prefix"`
	Branches      []CleanupBranch `json:"branches"`
}

type CleanupPlan struct {
	Repository    string          `json:"repository"`
	Path          string          `json:"path"`
	ArchivePrefix string          `json:"archive_prefix"`
	Branches      []CleanupBranch `json:"branches"`
	SHA256        string          `json:"plan_sha256"`
	State         string          `json:"state"`
}

func safeCleanupName(s string) bool {
	if !cleanupBranchName.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, ".") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func (in CleanupInput) normalized() ([]CleanupBranch, error) {
	if !strings.HasPrefix(in.ArchivePrefix, "refs/archive/") || !safeCleanupName(strings.TrimPrefix(in.ArchivePrefix, "refs/archive/")) {
		return nil, errors.New("exact private refs/archive/ prefix required (no trailing slash)")
	}
	if len(in.Branches) == 0 || len(in.Branches) > maxBranchCleanup {
		return nil, errors.New("select 1 to 32 branches")
	}
	branches := append([]CleanupBranch(nil), in.Branches...)
	sort.Slice(branches, func(i, j int) bool { return branches[i].Name < branches[j].Name })
	for i, b := range branches {
		name := strings.ToLower(b.Name)
		if !safeCleanupName(b.Name) || name == "main" || name == "master" || name == "release" || strings.HasPrefix(name, "release/") ||
			!validReleaseCommit(b.ExpectedSHA) || (i > 0 && branches[i-1].Name == b.Name) {
			return nil, errors.New("invalid, reserved, repeated or unpinned branch")
		}
	}
	return branches, nil
}

type cleanupRemoteBranch struct {
	Name      string `json:"name"`
	Protected *bool  `json:"protected"`
	Commit    struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}

func (c *Client) cleanupBranches(ctx context.Context, route string) (map[string]cleanupRemoteBranch, error) {
	var list []cleanupRemoteBranch
	if err := c.request(ctx, http.MethodGet, route+"/branches?per_page=100", nil, &list); err != nil {
		return nil, err
	}
	if list == nil || len(list) >= 100 {
		return nil, errors.New("branch list incomplete or exceeds safe cleanup limit")
	}
	out := make(map[string]cleanupRemoteBranch, len(list))
	for _, b := range list {
		if b.Name == "" || b.Protected == nil || !validReleaseCommit(b.Commit.SHA) || out[b.Name].Name != "" {
			return nil, errors.New("invalid provider branch list")
		}
		out[b.Name] = b
	}
	return out, nil
}

func (c *Client) cleanupOpenPulls(ctx context.Context, route, repo string) (map[string]bool, error) {
	type side struct {
		Ref  string `json:"ref"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	}
	var data []struct {
		Head  side
		Base  side
		State string
	}
	if err := c.request(ctx, http.MethodGet, route+"/pulls?state=open&per_page=100", nil, &data); err != nil {
		return nil, err
	}
	if data == nil || len(data) >= 100 {
		return nil, errors.New("open PR inventory incomplete or exceeds limit")
	}
	out := map[string]bool{}
	for _, p := range data {
		if p.State != "open" || p.Base.Repo == nil || p.Base.Ref == "" || p.Head.Ref == "" || !strings.EqualFold(p.Base.Repo.FullName, repo) {
			return nil, errors.New("invalid open PR inventory")
		}
		out[p.Base.Ref] = true
		if p.Head.Repo != nil && strings.EqualFold(p.Head.Repo.FullName, repo) {
			out[p.Head.Ref] = true
		}
	}
	return out, nil
}

func cleanupCheck(ctx context.Context, in CleanupInput, branches []CleanupBranch, remote string) error {
	if err := checkWorkdir(in.Path); err != nil {
		return err
	}
	got, err := runGit(ctx, in.Path, "", "rev-parse", "--show-toplevel")
	if err != nil || got != in.Path {
		return errors.New("archive must be in the exact repository checkout")
	}
	// Compare the stored URL, not a local rewrite of it. Never send provider
	// credentials in a Git process that reads this checkout's Git configuration.
	got, err = runGit(ctx, in.Path, "", "config", "--local", "--get", "remote.origin.url")
	if err != nil || (got != remote && got != strings.TrimSuffix(remote, ".git")) {
		got, err = runGit(ctx, in.Path, "", "config", "--local", "--get", "remote.github.url")
		if err != nil || (got != remote && got != strings.TrimSuffix(remote, ".git")) {
			return errors.New("archive checkout is not bound to approved GitHub repository")
		}
	}
	walk := []string{"--no-replace-objects", "-c", "protocol.allow=never", "rev-list", "--objects", "--missing=error", "--quiet"}
	for _, b := range branches {
		got, err = runGit(ctx, in.Path, "", "--no-replace-objects", "show-ref", "--verify", "--hash", in.ArchivePrefix+"/"+b.Name)
		if err != nil || got != b.ExpectedSHA {
			return fmt.Errorf("missing or changed recovery ref for %s", b.Name)
		}
		walk = append(walk, b.ExpectedSHA)
	}
	if _, err := runGit(ctx, in.Path, "", walk...); err != nil {
		return errors.New("archive object graph is incomplete")
	}
	return nil
}

func (c *Client) PreviewCleanup(ctx context.Context, owner, name string, in CleanupInput) (CleanupPlan, error) {
	if c.site != GitHub {
		return CleanupPlan{}, ErrUnsupported
	}
	branches, err := in.normalized()
	if err != nil {
		return CleanupPlan{}, err
	}
	u, err := remoteURL(c.site, owner, name)
	if err != nil {
		return CleanupPlan{}, err
	}
	repo := owner + "/" + name
	route, _ := repoPath(c.site, owner, name)
	r, err := c.Get(ctx, owner, name)
	if err != nil || r.Archived || r.DefaultBranch == "" || !strings.EqualFold(r.FullName, repo) || !r.Permissions["push"] {
		return CleanupPlan{}, errors.New("repository identity, default branch or write scope unverified")
	}
	if err := cleanupCheck(ctx, in, branches, u); err != nil {
		return CleanupPlan{}, err
	}
	live, err := c.cleanupBranches(ctx, route)
	if err != nil {
		return CleanupPlan{}, err
	}
	protected, err := c.cleanupOpenPulls(ctx, route, repo)
	if err != nil {
		return CleanupPlan{}, err
	}
	for _, b := range branches {
		observed, ok := live[b.Name]
		if b.Name == r.DefaultBranch || protected[b.Name] || !ok || *observed.Protected || observed.Commit.SHA != b.ExpectedSHA {
			return CleanupPlan{}, fmt.Errorf("branch %s is protected, in an open PR, absent, or moved", b.Name)
		}
	}
	plan := CleanupPlan{Repository: repo, Path: in.Path, ArchivePrefix: in.ArchivePrefix, Branches: branches, State: "READY"}
	encoded, _ := json.Marshal(plan)
	sum := sha256.Sum256(encoded)
	plan.SHA256 = hex.EncodeToString(sum[:])
	return plan, nil
}

func cleanupPushArgs(remote string, branches []CleanupBranch) []string {
	args := []string{"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "http.followRedirects=false", "push", "--atomic", "--no-verify"}
	for _, b := range branches {
		args = append(args, "--force-with-lease=refs/heads/"+b.Name+":"+b.ExpectedSHA)
	}
	args = append(args, remote)
	for _, b := range branches {
		args = append(args, ":refs/heads/"+b.Name)
	}
	return args
}

func (c *Client) ApplyCleanup(ctx context.Context, owner, name string, in CleanupInput, digest string) (CleanupPlan, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// Isolated trusted Git configuration; no credential helper, hooks, user or
	// repo config, no extra protocols and no credential in CLI or output.
	dir, err := os.MkdirTemp("", "mcpshka-branch-cleanup-")
	if err != nil {
		return CleanupPlan{}, err
	}
	defer os.RemoveAll(dir)
	if _, err := runGit(ctx, dir, "", "init", "--bare", "--template="); err != nil {
		return CleanupPlan{}, err
	}
	plan, err := c.PreviewCleanup(ctx, owner, name, in)
	if err != nil || plan.SHA256 != digest {
		return plan, failure.Rejected("BRANCH_CLEANUP_PREFLIGHT_REFUSED", "git_provider_change", "no branches were modified; refresh the exact cleanup preview", err)
	}
	u, _ := remoteURL(c.site, owner, name)
	token, err := c.token(c.site)
	if err != nil {
		return plan, err
	}
	_, pushErr := runGitWithAuth(ctx, filepath.Clean(dir), "http."+u+".extraHeader", authHeader(c.site, token), cleanupPushArgs(u, plan.Branches)...)
	route, _ := repoPath(c.site, owner, name)
	// Verify any actual effect even if Git lost its response. Don't retry.
	post, err := c.cleanupBranches(ctx, route)
	if err == nil {
		absent, intact := 0, 0
		for _, b := range plan.Branches {
			p, ok := post[b.Name]
			if !ok {
				absent++
			} else if p.Commit.SHA == b.ExpectedSHA {
				intact++
			}
		}
		if absent == len(plan.Branches) {
			plan.State = "DELETED"
			return plan, nil
		}
		if pushErr != nil && intact == len(plan.Branches) {
			return plan, failure.Rejected("BRANCH_CLEANUP_PUSH_REFUSED", "git_provider_change", "GitHub did not remove the pinned branches; examine remote policy", nil)
		}
	}
	plan.State = "UNKNOWN"
	return plan, fmt.Errorf("%w: branch removal cannot be verified; observe remote refs before any further mutation", ErrUnknownEffect)
}
