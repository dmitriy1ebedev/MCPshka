package cardcandidate

import (
	"context"
	"fmt"
	"strings"

	"mcpshka/internal/versionbump"
)

type Delta struct{ Base, Code string }

// TrainCommit builds a version bump or an inverse-delta commit without
// touching a checkout. Reverse deltas are applied newest first.
func TrainCommit(ctx context.Context, repo, branch, tip, version string, deltas []Delta) (string, error) {
	if !strings.HasPrefix(branch, "train/") || !fullSHA.MatchString(tip) {
		return "", fmt.Errorf("invalid train ref or tip")
	}
	return withIndex(ctx, repo, func(run gitInput) (string, error) {
		git := func(args ...string) ([]byte, error) { return run(nil, args...) }
		ref := "refs/heads/" + branch
		if _, err := git("check-ref-format", ref); err != nil {
			return "", err
		}
		if _, err := git("read-tree", tip); err != nil {
			return "", err
		}
		for i := len(deltas) - 1; i >= 0; i-- {
			d := deltas[i]
			if !fullSHA.MatchString(d.Base) || !fullSHA.MatchString(d.Code) {
				return "", fmt.Errorf("invalid card delta")
			}
			if _, err := git("merge-base", "--is-ancestor", d.Code, tip); err != nil {
				return "", err
			}
			patch, err := git("diff", "--binary", "--no-ext-diff", "--no-renames", d.Base, d.Code, "--")
			if err != nil {
				return "", err
			}
			if _, err = run(patch, "apply", "--reverse", "--cached", "--3way"); err != nil {
				return "", fmt.Errorf("reverse card %s: %w", d.Code, err)
			}
		}
		if version != "" {
			read := func(path string) ([]byte, error) { return git("show", tip+":"+path) }
			raw, err := read("VERSION")
			if err != nil {
				return "", err
			}
			from, err := versionbump.Parse(strings.TrimSpace(string(raw)))
			if err != nil {
				return "", err
			}
			to, err := versionbump.Parse(version)
			if err != nil {
				return "", err
			}
			if to.Patch != 0 || to.Minor != from.Minor+1 {
				return "", fmt.Errorf("invalid next train version %s after %s", to, from)
			}
			edits, err := versionbump.PlanFrom(read, from, to)
			if err != nil {
				return "", err
			}
			if err := writeEdits(run, edits); err != nil {
				return "", err
			}
		}
		raw, err := git("write-tree")
		if err != nil {
			return "", err
		}
		tree := strings.TrimSpace(string(raw))
		if old, err := git("rev-parse", "--verify", ref); err == nil {
			head := strings.TrimSpace(string(old))
			actual, e := git("show", "-s", "--format=%T %P", head)
			if e != nil || strings.TrimSpace(string(actual)) != tree+" "+tip {
				return "", fmt.Errorf("train ref is already pinned to another candidate")
			}
			return head, nil
		}
		raw, err = git("commit-tree", tree, "-p", tip, "-m", branch)
		if err != nil {
			return "", err
		}
		head := strings.TrimSpace(string(raw))
		_, err = git("update-ref", ref, head, strings.Repeat("0", 40))
		return head, err
	})
}
