package gitops

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// Linked is another worktree of the same repository with commits that the
// inspected checkout does not have.
type Linked struct {
	Path        string `json:"path"`
	Branch      string `json:"branch,omitempty"`
	Head        string `json:"head"`
	Ahead       int    `json:"ahead"`
	CommittedAt string `json:"committed_at,omitempty"`
	Subject     string `json:"subject,omitempty"`
}

// LinkedAhead returns up to limit worktrees of root's repository whose HEAD
// has commits missing from root's HEAD, newest commit first. Audit 07.12:
// project_context showed main at V81 while V82/V83 lived in worktrees, and
// an agent without a hint would have redone them (A-1).
func (s *Service) LinkedAhead(root string, list []Worktree, limit int) []Linked {
	var out []Linked
	for _, w := range list {
		if w.Path == root || len(w.Head) < 7 || len(out) >= 4*limit {
			continue
		}
		count, _, _, _, err := runBounded(root, 3*time.Second, 64, "git", "rev-list", "--count", "HEAD.."+w.Head)
		ahead, aerr := strconv.Atoi(strings.TrimSpace(string(count)))
		if err != nil || aerr != nil || ahead == 0 {
			continue
		}
		l := Linked{Path: w.Path, Branch: w.Branch, Head: w.Head, Ahead: ahead}
		if info, _, _, _, err := runBounded(root, 3*time.Second, 512, "git", "log", "-1", "--format=%cI%x00%s", w.Head); err == nil {
			at, subject, _ := strings.Cut(strings.TrimSpace(string(info)), "\x00")
			l.CommittedAt, l.Subject = at, subject
			if len(l.Subject) > 120 {
				l.Subject = l.Subject[:120]
			}
		}
		out = append(out, l)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CommittedAt > out[j].CommittedAt })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
