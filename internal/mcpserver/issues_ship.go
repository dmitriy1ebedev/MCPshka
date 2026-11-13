package mcpserver

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"mcpshka/internal/dockerops"
	"mcpshka/internal/hosttriage"
	"mcpshka/internal/issues"
	"mcpshka/internal/jobs"
	"mcpshka/internal/selfheal"
	"mcpshka/internal/systemdsvc"
)

// The card loop closes itself (internal/issues release.go). Only the
// long-running server (cmd/mcpshka mcp-http) runs it, never tests or CLI.
var (
	serverMode             bool
	shipOnce, sentinelOnce sync.Once
)

// ShipIssuesOnStart accepts the cards this release fixes, after verify settles.
func ShipIssuesOnStart() {
	serverMode = true
	shipOnce.Do(func() {
		go func() {
			time.Sleep(30 * time.Second)
			r, err := issueStore().ShipRelease(context.Background(), releaseRoot, Version, func(i issues.Issue, ev string) error { return verifyIssueEvidence(i, ev, false) }, issueLesson)
			fmt.Fprintf(os.Stderr, "issue ship %s: %v %.300v\n", Version, r, err)
		}()
	})
}

// startIssueSentinel files cards for critical host_triage problems that persist.
func startIssueSentinel(docker *dockerops.Service, services *systemdsvc.Service, manager *jobs.Manager, heal ...*selfheal.Service) {
	if !serverMode {
		return
	}
	sentinelOnce.Do(func() {
		go issueStore().Watch(15*time.Minute, func() []issues.Finding {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			return append(hosttriage.Findings(hosttriage.Run(ctx, docker, services, manager, heal...).Problems), issues.ExecFacadeFindings(time.Now())...)
		}, func(ids []string) { fmt.Fprintf(os.Stderr, "issue sentinel: filed %v\n", ids) })
	})
}
