package cardlane

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"mcpshka/internal/hosttriage"
	"mcpshka/internal/toolstats"
)

type Sample struct {
	Problems []Issue               `json:"problems,omitempty"`
	Tools    map[string]ToolSample `json:"tools,omitempty"`
}

type Issue struct{ Kind, Subject, Severity string }

type ToolSample struct {
	Calls, Errors int
	P95MS         int64
}

// Measure uses host_triage and result-envelope spans, which carry timing and
// outcome without tool inputs or response payloads.
func Measure(ctx context.Context, since time.Time, triage func(context.Context) (hosttriage.HostTriageResult, error)) (Sample, error) {
	host, err := triage(ctx)
	if err != nil {
		return Sample{}, err
	}
	out := Sample{Tools: map[string]ToolSample{}}
	for _, p := range host.Problems {
		if (p.Severity == "warning" || p.Severity == "critical") && p.Kind != "face_id" && p.Kind != "diagnosis" {
			out.Problems = append(out.Problems, Issue{p.Kind, p.Subject, p.Severity})
		}
	}
	if host.Execution != nil && host.Execution.State != "ok" && host.Execution.State != "unknown" {
		out.Problems = append(out.Problems, Issue{"execution", "executor/broker", "warning"})
	}
	_, _, spans := toolstats.Default.Report(nil, -1)
	timings := map[string][]int64{}
	for _, span := range spans {
		if span.StartedAt.Before(since) || span.Tool == "host_triage" || span.Tool == "module_ship" {
			continue
		}
		item := out.Tools[span.Tool]
		item.Calls++
		if span.Outcome == "error" {
			item.Errors++
		}
		out.Tools[span.Tool] = item
		timings[span.Tool] = append(timings[span.Tool], span.DurationMS)
	}
	for tool, values := range timings {
		sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
		item := out.Tools[tool]
		item.P95MS = values[(95*len(values)+99)/100-1]
		out.Tools[tool] = item
	}
	return out, nil
}

func degradation(before, after Sample) string {
	known := map[Issue]bool{}
	for _, p := range before.Problems {
		known[p] = true
		if p.Severity == "critical" {
			known[Issue{p.Kind, p.Subject, "warning"}] = true
		}
	}
	for _, p := range after.Problems {
		if !known[p] {
			return "host_triage: " + shortLabel(p.Kind)
		}
	}
	var tools []string
	for tool := range after.Tools {
		tools = append(tools, tool)
	}
	sort.Strings(tools)
	for _, tool := range tools {
		old, next := before.Tools[tool], after.Tools[tool]
		if old.Calls < 5 || next.Calls < 5 {
			continue
		}
		if next.Errors >= 3 && float64(next.Errors)/float64(next.Calls) >= float64(old.Errors)/float64(old.Calls)+0.25 {
			return fmt.Sprintf("%s: рост доли ошибок", shortLabel(tool))
		}
		if next.P95MS >= old.P95MS+1000 && next.P95MS >= 2*old.P95MS {
			return fmt.Sprintf("%s: p95 вырос с %d до %d мс", shortLabel(tool), old.P95MS, next.P95MS)
		}
	}
	return ""
}

func shortLabel(label string) string {
	label = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, label)
	if len(label) > 80 {
		return label[:80]
	}
	return label
}
