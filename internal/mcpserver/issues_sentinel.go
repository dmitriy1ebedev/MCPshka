package mcpserver

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"mcpshka/internal/dockerops"
	"mcpshka/internal/hosttriage"
	"mcpshka/internal/issues"
	"mcpshka/internal/jobs"
	"mcpshka/internal/selfheal"
	"mcpshka/internal/systemdsvc"
)

// MCPshka files its own cards: every 15 minutes the long-running server runs
// host_triage; a critical problem seen on two passes in a row (no flapping
// restarts) becomes a card «MCP-NNN» with the evidence and the suggested
// call, once per kind+subject while a card for it is still active. The card
// then goes the usual way: fix, "Fixes MCP-NNN", the release closes it.

var (
	serverMode     bool // set by ShipIssuesOnStart: only `mcpshka mcp-http`
	sentinelOnce   sync.Once
	sentinelPeriod = 15 * time.Minute
)

func startIssueSentinel(docker *dockerops.Service, services *systemdsvc.Service, manager *jobs.Manager, heal ...*selfheal.Service) {
	if !serverMode {
		return
	}
	sentinelOnce.Do(func() {
		go func() {
			seen := map[string]bool{}
			for {
				time.Sleep(sentinelPeriod)
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				out := hosttriage.Run(ctx, docker, services, manager, heal...)
				cancel()
				var filed []string
				seen, filed = fileTriageCards(issueStore(), out.Problems, seen)
				if len(filed) > 0 {
					fmt.Fprintf(os.Stderr, "issue sentinel: filed %v\n", filed)
				}
			}
		}()
	})
}

// fileTriageCards returns the critical keys of this pass and the cards filed
// for keys that were also critical on the previous pass.
func fileTriageCards(store *issues.Store, problems []hosttriage.TriageProblem, prev map[string]bool) (map[string]bool, []string) {
	now := map[string]bool{}
	var filed []string
	for _, p := range problems {
		if p.Severity != "critical" {
			continue
		}
		key := "sentinel:" + p.Kind + ":" + p.Subject
		now[key] = true
		if !prev[key] || activeCardFrom(store, key) {
			continue
		}
		body := "Сторож MCPshka (host_triage дважды подряд с интервалом 15 мин).\n\n**Факт:** " + p.Evidence
		if p.Action != nil {
			body += fmt.Sprintf("\n**Предложенное действие:** %s %v", p.Action.Tool, p.Action.Args)
		}
		if p.Note != "" {
			body += "\n**Заметка:** " + p.Note
		}
		body += "\n\n**Приёмка:** host_triage без этой проблемы; исправляющий коммит с `Fixes <id>` закроет карточку выпуском."
		i, err := store.Create(issues.NewIssue{Title: trimTitle(p.Kind + " " + p.Subject + ": " + p.Evidence), Priority: "P1", Category: "Сторож", Body: body, Source: key}, "mcpshka")
		if err == nil {
			filed = append(filed, i.ID)
		}
	}
	return now, filed
}

func activeCardFrom(store *issues.Store, source string) bool {
	list, _, err := store.List(issues.Filter{Status: "active", Text: "Сторож", Limit: 4096})
	if err != nil {
		return true // unsure: do not file
	}
	for _, s := range list {
		if i, err := store.Get(s.ID); err == nil && i.Source == source {
			return true
		}
	}
	return false
}

func trimTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 150 {
		return string(r[:150]) + "…"
	}
	return s
}
