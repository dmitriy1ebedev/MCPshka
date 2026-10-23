package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/selfheal"
)

type SelfHealSummary struct {
	Active    bool               `json:"active"`
	Last      *selfheal.Incident `json:"last,omitempty"`
	Escalated int                `json:"escalated"`
}

func selfHealSummary(ctx context.Context, s *selfheal.Service) (SelfHealSummary, error) {
	st, e := s.Status(ctx)
	return summarizeSelfHeal(st), e
}
func summarizeSelfHeal(st selfheal.Status) SelfHealSummary {
	out := SelfHealSummary{Active: st.Active}
	if n := len(st.Incidents); n > 0 {
		out.Last = &st.Incidents[n-1]
	}
	for _, c := range st.Containers {
		if strings.HasPrefix(c.Phase, "escalated") {
			out.Escalated++
		}
	}
	return out
}

func attachSelfHealTriage(ctx context.Context, out *HostTriageResult, s *selfheal.Service) {
	st, e := s.Status(ctx)
	if e != nil {
		out.Problems = append(out.Problems, TriageProblem{Severity: "warning", Kind: "self_heal", Subject: "self-healing", Evidence: e.Error()})
		return
	}
	summary := summarizeSelfHeal(st)
	out.LastSelfHeal = summary.Last
	for i, p := range out.Problems {
		if p.Kind == "container" && strings.HasPrefix(st.Containers[p.Subject].Phase, "escalated") {
			out.Problems[i].Action = &TriageAction{Tool: "self_heal_status", Approval: "none"}
			out.Problems[i].Note = "automatic repair escalated; investigate before any manual restart"
		}
	}
	if summary.Escalated > 0 {
		out.Problems = append(out.Problems, TriageProblem{Severity: "warning", Kind: "self_heal", Subject: "self-healing", Evidence: fmt.Sprintf("%d container repairs escalated; further repairs blocked", summary.Escalated), Action: &TriageAction{Tool: "self_heal_status", Approval: "none"}})
	}
}

type SelfHealStatusInput struct {
	Cursor int `json:"cursor,omitempty" jsonschema:"Container offset; at most four container histories per page."`
}
type SelfHealStatusResult struct {
	selfheal.Status
	NextCursor int  `json:"next_cursor,omitempty"`
	Truncated  bool `json:"truncated"`
}

func selfHealPage(ctx context.Context, s *selfheal.Service, cursor int) (SelfHealStatusResult, error) {
	if cursor < 0 {
		return SelfHealStatusResult{}, errors.New("cursor must be nonnegative")
	}
	st, e := s.Status(ctx)
	if e != nil {
		return SelfHealStatusResult{}, e
	}
	names := make([]string, 0, len(st.Containers))
	for name := range st.Containers {
		names = append(names, name)
	}
	sort.Strings(names)
	page := map[string]selfheal.Container{}
	end := cursor
	for end < len(names) && end-cursor < 4 {
		page[names[end]] = st.Containers[names[end]]
		end++
	}
	st.Containers = page
	return SelfHealStatusResult{Status: st, NextCursor: end, Truncated: end < len(names)}, nil
}
func registerSelfHealTool(r *toolRegistry, s *selfheal.Service) {
	addTool(r, &mcp.Tool{Name: "self_heal_status", Description: "Read-only Docker self-healing configuration, exact restart allowlist, failure fingerprints, repair history, hourly limits and latest 128 durable incidents. Four container histories per page; continue with next_cursor when truncated. Escalated repairs stay blocked until observed healthy. Does not poll Docker or trigger repairs.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in SelfHealStatusInput) (*mcp.CallToolResult, SelfHealStatusResult, error) {
		out, e := selfHealPage(ctx, s, in.Cursor)
		return nil, out, e
	})
}
