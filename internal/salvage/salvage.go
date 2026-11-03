// Package salvage inventories agent branches against the base branch by
// patch identity (git cherry), so finished work is neither lost nor
// cherry-picked twice (MCP-054). It is strictly read-only.
package salvage

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	Integrated  = "integrated"   // tip is an ancestor of base
	Superseded  = "superseded"   // every commit has a patch-equivalent in base
	NotReleased = "not_released" // commits whose change is absent from base
	WIP         = "wip"          // a worktree of the branch has uncommitted changes
	MaxBranches = 64
	MaxCommits  = 200
)

type Commit struct {
	SHA        string `json:"sha"`
	Subject    string `json:"subject"`
	Equivalent bool   `json:"equivalent_in_base"`
}

type Candidate struct {
	Branch    string   `json:"branch"`
	Head      string   `json:"head"`
	State     string   `json:"state"`
	Worktree  string   `json:"worktree,omitempty"`
	Dirty     bool     `json:"dirty,omitempty"`
	Pending   int      `json:"pending_commits"`
	Commits   []Commit `json:"commits,omitempty"`
	NextSafe  string   `json:"next_safe_action"`
	Truncated bool     `json:"truncated,omitempty"`
}

type Report struct {
	Repo       string         `json:"repo"`
	Base       string         `json:"base"`
	BaseHead   string         `json:"base_head"`
	Candidates []Candidate    `json:"candidates"`
	Summary    map[string]int `json:"summary"`
}

var branchName = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

// Git runs git read-only in repo; swappable in tests.
var Git = func(ctx context.Context, repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "--no-optional-locks"}, args...)...)
	out, err := cmd.Output()
	return string(out), err
}

// DefaultPrefixes are the branch families agents write to.
var DefaultPrefixes = []string{"codex/", "claude/", "release/", "agent/"}

func Preview(ctx context.Context, repo, base string, branches []string) (Report, error) {
	if base == "" {
		base = "main"
	}
	if !branchName.MatchString(base) {
		return Report{}, errors.New("invalid base branch")
	}
	rep := Report{Repo: repo, Base: base, Summary: map[string]int{}}
	head, err := Git(ctx, repo, "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return rep, errors.New("base branch not found: " + base)
	}
	rep.BaseHead = strings.TrimSpace(head)
	if len(branches) == 0 {
		out, err := Git(ctx, repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/")
		if err != nil {
			return rep, err
		}
		for _, b := range strings.Fields(out) {
			for _, p := range DefaultPrefixes {
				if strings.HasPrefix(b, p) {
					branches = append(branches, b)
					break
				}
			}
		}
	}
	if len(branches) > MaxBranches {
		branches = branches[:MaxBranches]
	}
	trees := worktrees(ctx, repo)
	for _, b := range branches {
		if !branchName.MatchString(b) || b == base {
			continue
		}
		c, err := inspect(ctx, repo, base, b, trees[b])
		if err != nil {
			continue
		}
		rep.Summary[c.State]++
		rep.Candidates = append(rep.Candidates, c)
	}
	return rep, nil
}

func inspect(ctx context.Context, repo, base, branch, tree string) (Candidate, error) {
	c := Candidate{Branch: branch, Worktree: tree}
	head, err := Git(ctx, repo, "rev-parse", "--verify", branch+"^{commit}")
	if err != nil {
		return c, err
	}
	c.Head = strings.TrimSpace(head)
	if tree != "" {
		if st, err := Git(ctx, tree, "status", "--porcelain", "--untracked-files=no"); err == nil && strings.TrimSpace(st) != "" {
			c.Dirty = true
		}
	}
	if _, err := Git(ctx, repo, "merge-base", "--is-ancestor", c.Head, base); err == nil {
		c.State = Integrated
	} else {
		out, err := Git(ctx, repo, "cherry", "-v", base, branch)
		if err != nil {
			return c, err
		}
		sc := bufio.NewScanner(strings.NewReader(out))
		for sc.Scan() {
			f := strings.SplitN(sc.Text(), " ", 3)
			if len(f) < 2 {
				continue
			}
			if len(c.Commits) >= MaxCommits {
				c.Truncated = true
				break
			}
			cm := Commit{SHA: f[1], Equivalent: f[0] == "-"}
			if len(f) == 3 {
				cm.Subject = f[2]
			}
			if !cm.Equivalent {
				c.Pending++
			}
			c.Commits = append(c.Commits, cm)
		}
		c.State = Superseded
		if c.Pending > 0 {
			c.State = NotReleased
		}
	}
	switch {
	case c.Dirty:
		c.State = WIP
		c.NextSafe = "uncommitted work in " + tree + ": the owning agent commits it (project_commit); never reset or delete"
	case c.State == NotReleased:
		c.NextSafe = "review only the commits with equivalent_in_base=false, then integration_ship from this branch; skip equivalent ones"
	default:
		c.NextSafe = "nothing to salvage; the branch may be archived after owner review"
	}
	return c, nil
}

// worktrees maps a branch to the worktree that has it checked out.
func worktrees(ctx context.Context, repo string) map[string]string {
	m := map[string]string{}
	out, err := Git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return m
	}
	path := ""
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
		} else if b, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
			m[b] = path
		}
	}
	return m
}
