package mcpserver

import (
	"context"
	"embed"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The agent guide ships inside the binary so every AI client reads the same
// operating rules from MCPshka itself, not from a chat's memory.
//
//go:embed guide/*.md
var guideFiles embed.FS

type GuideInput struct {
	Topic string `json:"topic,omitempty" jsonschema:"index (default), rules, roadmap, recovery, tests, host, providers, tools."`
}

type GuideResult struct {
	Topic  string   `json:"topic"`
	Text   string   `json:"text"`
	Topics []string `json:"topics"`
}

// guideCategories groups tools for the generated "tools" index; the first
// matching prefix wins, unmatched tools land in "other".
var guideCategories = []struct{ name, prefixes string }{
	{"Проект и roadmap", "project_ phase_gate workflow_ roadmap_"},
	{"Файлы и git", "fs_ git_"},
	{"Задания и тесты", "job_ exec_"},
	{"Интеграция в main", "integration_ executor_"},
	{"Деплой и релиз", "release_ broker_install state_"},
	{"Хост", "host_ service_ docker_ journal_ health_ network_ device_ control_path traffic_ rescue_"},
	{"Умный дом", "ha_"},
	{"Провайдеры и облако", "providers_ cloud_ codex_"},
	{"Администрирование (Face ID)", "admin_ root_task_ approval_ mutation_"},
	{"Знания и поиск", "knowledge_ search_ index_"},
	{"Справка", "mcpshka_guide capabilities_ tool_resolve"},
}

func (r *toolRegistry) toolIndex() string {
	groups := map[string][]string{}
	for _, name := range r.capabilityNames() {
		cat := "Прочее"
		for _, c := range guideCategories {
			for _, p := range strings.Fields(c.prefixes) {
				if strings.HasPrefix(name, p) {
					cat = c.name
					break
				}
			}
			if cat != "Прочее" {
				break
			}
		}
		desc := r.catalog[name].Description
		if i := strings.IndexAny(desc, ".:"); i > 0 && i < 140 {
			desc = desc[:i]
		} else if len(desc) > 140 {
			desc = desc[:140] + "…"
		}
		groups[cat] = append(groups[cat], "- `"+name+"` — "+desc)
	}
	var b strings.Builder
	b.WriteString("# Инструменты MCPshka по категориям\n")
	order := append([]string{}, func() []string {
		var o []string
		for _, c := range guideCategories {
			o = append(o, c.name)
		}
		return append(o, "Прочее")
	}()...)
	for _, cat := range order {
		items := groups[cat]
		if len(items) == 0 {
			continue
		}
		sort.Strings(items)
		fmt.Fprintf(&b, "\n## %s\n%s\n", cat, strings.Join(items, "\n"))
	}
	return b.String()
}

func registerGuideTool(r *toolRegistry) {
	closed := false
	addTool(r, &mcp.Tool{
		Name:        "mcpshka_guide",
		Description: "Справка для ИИ-агента: правила работы (не останавливаться ради отчётов, вердикты брать у MCPshka, повтор с тем же idempotency_key), цикл фазы roadmap, восстановление, тесты, хост, площадки и индекс инструментов по категориям. Начни с topic=rules.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in GuideInput) (*mcp.CallToolResult, GuideResult, error) {
		topics := []string{"index", "rules", "roadmap", "recovery", "tests", "host", "providers", "tools"}
		topic := strings.TrimSpace(in.Topic)
		if topic == "" {
			topic = "index"
		}
		out := GuideResult{Topic: topic, Topics: topics}
		if topic == "tools" {
			out.Text = r.toolIndex()
			return nil, out, nil
		}
		raw, err := guideFiles.ReadFile("guide/" + topic + ".md")
		if err != nil {
			return nil, GuideResult{}, fmt.Errorf("unknown topic %q; topics: %s", topic, strings.Join(topics, ", "))
		}
		out.Text = string(raw)
		return nil, out, nil
	})
}
