package capabilities

import "encoding/json"

// NextCall is the exact call a client should make after tool_resolve: a chat
// that only saw schemas described a plan instead of calling (MCP-307).
type NextCall struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	Note      string         `json:"note"`
}

const nextCallNote = "tool_resolve only finds tools and executes nothing. Make this call now: replace each <type> placeholder with a real value; a refusal names its next_safe_action — do that, do not answer with a plan."

// lexicalNote: a word match is a guess, not an order — on «Google Drive» the
// top lexical hit was knowledge_import_chat (audit 07.12, A-2).
const lexicalNote = "Word match only, not a verified route: call it only if this tool's description does what your goal needs; otherwise take the next candidate or tool_resolve with a more exact goal."

func nextCall(c CapabilityCandidate) *NextCall {
	args := SkeletonArgs(c.InputSchema)
	if args == nil {
		args = map[string]any{}
	}
	note := nextCallNote
	if c.Confidence == "lexical" {
		note = lexicalNote
	}
	return &NextCall{Tool: "tool_invoke", Arguments: map[string]any{"name": c.Name, "arguments": args}, Note: note}
}

// SkeletonArgs fills each required field (at most 12) with "<type>", the
// first enum value, or "<value>"; nil when the schema has no required fields.
func SkeletonArgs(schema any) map[string]any {
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil
	}
	var s struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(raw, &s) != nil || len(s.Required) == 0 {
		return nil
	}
	out := map[string]any{}
	for _, name := range s.Required {
		if len(out) == 12 {
			break
		}
		out[name] = placeholder(s.Properties[name])
	}
	return out
}

func placeholder(raw json.RawMessage) any {
	var p struct {
		Type json.RawMessage `json:"type"`
		Enum []any           `json:"enum"`
	}
	_ = json.Unmarshal(raw, &p)
	if len(p.Enum) > 0 {
		return p.Enum[0]
	}
	var one string
	if json.Unmarshal(p.Type, &one) == nil && one != "" {
		return "<" + one + ">"
	}
	var many []string
	_ = json.Unmarshal(p.Type, &many)
	for _, t := range many {
		if t != "null" {
			return "<" + t + ">"
		}
	}
	return "<value>"
}
