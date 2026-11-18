package issuetools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/agents"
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
	probe := func() []issues.Finding {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return append(hosttriage.Findings(hosttriage.Run(ctx, docker, services, manager, heal...).Problems), issues.ExecFacadeFindings(time.Now())...)
	}
	svc.sentinelOnce.Do(func() {
		go svc.Store().Watch(15*time.Minute, probe, func(ids []string) { fmt.Fprintf(os.Stderr, "issue sentinel: filed %v\n", ids) })
		go svc.nightLoop(probe)
	})
}

// nightLoop runs the night review (P29.N1) once per night on a quiet host.
func (svc *Service) nightLoop(probe func() []issues.Finding) {
	for {
		time.Sleep(10 * time.Minute)
		if svc.FixesNight != nil {
			if err := svc.FixesNight(context.Background()); err != nil {
				fmt.Fprintf(os.Stderr, "FreeLLM night scheduling: %.200v\n", err)
			}
		}
		last := issues.ReadNight(issues.NightPath(svc.StatePath)).At
		if !issues.NightDue(time.Now(), last, loadPerCPU()) {
			continue
		}
		rep, err := svc.Store().NightReview(issues.NightInput{Now: time.Now(), Findings: probe(), Prod: svc.deps.Version, Agent: agentState})
		fmt.Fprintf(os.Stderr, "issue night review: %d cards %v\n", len(rep.Cards), err)
	}
}

func loadPerCPU() float64 {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 99
	}
	f := strings.Fields(string(raw))
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 99
	}
	return v / float64(runtime.NumCPU())
}

// agentState reads the agent task record's state ("" when unknown).
func agentState(task string) string {
	if len(task) != 16 || strings.Trim(task, "0123456789abcdef") != "" {
		return ""
	}
	var rec struct {
		State string `json:"state"`
	}
	data, err := os.ReadFile(filepath.Join(agents.TaskDir, task+".json"))
	if err != nil || json.Unmarshal(data, &rec) != nil {
		return ""
	}
	return rec.State
}
