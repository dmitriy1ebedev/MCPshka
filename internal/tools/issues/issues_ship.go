package issuetools

import (
	"context"
	"fmt"
	"os"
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

// ShipIssuesOnStart accepts the cards this release fixes, after verify settles.
func (svc *Service) ShipOnStart() {
	svc.serverMode = true
	svc.shipOnce.Do(func() {
		go func() {
			time.Sleep(30 * time.Second)
			r, err := svc.Store().ShipRelease(context.Background(), svc.deps.Root, svc.deps.Version, func(i issues.Issue, ev string) error { return svc.VerifyEvidence(i, ev, false) }, svc.lesson)
			fmt.Fprintf(os.Stderr, "issue ship %s: %v %.300v\n", svc.deps.Version, r, err)
		}()
	})
}

// startIssueSentinel files cards for critical host_triage problems that persist.
func (svc *Service) StartSentinel(docker *dockerops.Service, services *systemdsvc.Service, manager *jobs.Manager, heal ...*selfheal.Service) {
	if !svc.serverMode {
		return
	}
	svc.sentinelOnce.Do(func() {
		go svc.Store().Watch(15*time.Minute, func() []issues.Finding {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			return append(hosttriage.Findings(hosttriage.Run(ctx, docker, services, manager, heal...).Problems), issues.ExecFacadeFindings(time.Now())...)
		}, func(ids []string) { fmt.Fprintf(os.Stderr, "issue sentinel: filed %v\n", ids) })
	})
}
