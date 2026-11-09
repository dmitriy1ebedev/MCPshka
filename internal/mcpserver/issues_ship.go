package mcpserver

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"mcpshka/internal/issues"
)

// shipIssues closes the cards the running release fixes ("Fixes MCP-NNN" in
// a commit message, issues/ship.go). Only ancestors of this version's release
// commit ("<Version>: …" on main) count, so a fix merged but not yet released
// stays open. One pass per server start; the result goes to stderr.
var shipOnce sync.Once

var releaseSubject = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// ShipIssuesOnStart is called by the long-running server only (cmd/mcpshka serve).
func ShipIssuesOnStart() {
	serverMode = true
	shipOnce.Do(func() {
		go func() {
			time.Sleep(30 * time.Second) // let the release verify first
			r, err := shipIssues(context.Background(), releaseRoot, Version)
			if err != nil {
				fmt.Fprintf(os.Stderr, "issue ship %s: %.300s\n", Version, err)
				return
			}
			if len(r.Accepted)+len(r.Skipped) > 0 {
				fmt.Fprintf(os.Stderr, "issue ship %s: accepted %v skipped %v\n", Version, r.Accepted, r.Skipped)
			}
		}()
	})
}

func shipIssues(ctx context.Context, repo, version string) (issues.ShipResult, error) {
	if !releaseSubject.MatchString(version) {
		return issues.ShipResult{}, fmt.Errorf("version %q is not a release", version)
	}
	git := func(args ...string) (string, error) {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(c, "git", append([]string{"-C", repo}, args...)...).Output()
		return string(out), err
	}
	head, err := git("log", "--format=%H", "-n", "1", "--grep=^"+regexp.QuoteMeta(version)+":", "main")
	head = strings.TrimSpace(head)
	if err != nil || head == "" {
		return issues.ShipResult{}, fmt.Errorf("no %s: release commit on main", version)
	}
	raw, err := git("log", "--format=%H%x00%B%x1e", "-n", "400", head)
	if err != nil {
		return issues.ShipResult{}, err
	}
	fixed := issueStore().Shipped(version)
	for id, sha := range issues.FixedBy(issues.ParseLog(raw)) {
		fixed[id] = sha
	}
	r := issueStore().Ship(fixed, version, func(i issues.Issue, ev string) error { return verifyIssueEvidence(i, ev, false) })
	for _, id := range r.Accepted {
		if i, err := issueStore().Get(id); err == nil {
			if lesson := issueLesson(i); lesson != "" {
				_ = issueStore().SetLesson(id, lesson)
			}
		}
	}
	return r, nil
}
