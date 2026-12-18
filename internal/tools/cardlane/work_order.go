package cardlane

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/issues"
	"mcpshka/internal/tooldef"
)

type WorkOrderInput struct {
	Card string `json:"card" jsonschema:"Card ID MCP-NNN."`
}

type WorkOrder struct {
	Card  string   `json:"card"`
	Title string   `json:"title"`
	Text  string   `json:"text"`
	Exit  string   `json:"exit"`
	Rules []string `json:"rules"`
	Steps []string `json:"steps"`
}

func cardExit(body string) string {
	var lines []string
	active := false
	for _, line := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(line)
		heading := strings.Trim(strings.TrimLeft(trim, "#-+ "), "* ")
		label, inline, colon := strings.Cut(heading, ":")
		if strings.EqualFold(strings.Trim(label, "* "), "exit") {
			active = true
			if colon && strings.Trim(inline, "* ") != "" {
				return strings.Trim(inline, "* ")
			}
			continue
		}
		if active && strings.HasPrefix(trim, "#") {
			break
		}
		if active {
			lines = append(lines, line)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func RegisterWorkOrder(add func(tooldef.Def), get func(string) (issues.Issue, error)) {
	add(tooldef.New(&mcp.Tool{Name: "card_next", Description: "Read the work order for an MCP-NNN card, including its text, Exit, rules and code-to-module_ship steps.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, _ *mcp.CallToolRequest, in WorkOrderInput) (*mcp.CallToolResult, WorkOrder, error) {
			if !cardflag.Valid(in.Card) {
				return nil, WorkOrder{}, errors.New("card must be MCP-NNN")
			}
			card, err := get(in.Card)
			if err != nil {
				return nil, WorkOrder{}, err
			}
			return nil, WorkOrder{
				Card: card.ID, Title: card.Title, Text: card.Body, Exit: cardExit(card.Body),
				Rules: []string{"Работайте по AGENTS.md под lease проекта.", "Изменения защищённых путей выпускаются поездом.", "Добавьте проверку Exit и используйте флаг карточки для отключаемого поведения."},
				Steps: []string{"Подготовьте и закоммитьте код карточки в рабочей ветке.", "Вызовите module_ship с ID карточки, веткой, полным SHA коммита, активной сессией Face ID и ключом повтора."},
			}, nil
		}))
}
