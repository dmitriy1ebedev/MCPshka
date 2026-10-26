package mcpserver

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/readiness"
	"mcpshka/internal/toolcontract"
	"mcpshka/internal/toolforge"
)

type ToolForgeInput struct {
	Action         string               `json:"action" jsonschema:"audit, list, compose, remove or request"`
	Composite      *toolforge.Composite `json:"composite,omitempty" jsonschema:"compose: x_name, description, inputs, steps [{tool, args with {{input.k}} / {{steps.N.k}}}]"`
	Name           string               `json:"name,omitempty" jsonschema:"remove: x_ composite name"`
	Request        *toolforge.Request   `json:"request,omitempty" jsonschema:"request: goal, missing, acceptance for a capability that needs new code"`
	SessionID      string               `json:"admin_session_id,omitempty" jsonschema:"compose/remove: active Face ID session"`
	IdempotencyKey string               `json:"idempotency_key,omitempty"`
}

type ToolForgeResult struct {
	Findings   []toolforge.Finding   `json:"findings,omitempty"`
	Composites []toolforge.Composite `json:"composites,omitempty"`
	Done       string                `json:"done,omitempty"`
	Next       string                `json:"next,omitempty"`
}

// defaultAuditPath mirrors the server's audit log location.
func defaultAuditPath() string {
	if p := os.Getenv("MCPSHKA_AUDIT_PATH"); p != "" {
		return p
	}
	state := os.Getenv("MCPSHKA_STATE_DIR")
	if state == "" {
		state = "/var/lib/mcpshka/jobs"
	}
	return filepath.Join(filepath.Dir(state), "audit.jsonl")
}

// auditCalls counts audited calls per tool (mutations and job/lease events)
// over the live log and its newest rotations: the live file alone covers a
// few hours and called tools looked unused.
func auditCalls(path string) map[string]int {
	out := map[string]int{}
	files, _ := filepath.Glob(path + ".*")
	sort.Slice(files, func(i, j int) bool { return files[i] > files[j] }) // rotations are named by time
	if len(files) > 8 {
		files = files[:8]
	}
	for _, name := range append([]string{path}, files...) {
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var e struct {
				Type    string `json:"type"`
				Details struct {
					Tool string `json:"tool"`
				} `json:"details"`
			}
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				out[e.Type]++
				if e.Details.Tool != "" {
					out[e.Details.Tool]++
				}
			}
		}
		f.Close()
	}
	return out
}

func (r *toolRegistry) forgeCatalog(auditPath string) map[string]toolforge.Tool {
	calls := auditCalls(auditPath)
	out := map[string]toolforge.Tool{}
	for name, t := range r.catalog {
		ro := r.tools[name]
		_, contract := mutationContracts[name]
		ready := readiness.Declared(name)
		n := calls[name]
		// Reads and mutations without a contract leave no audit record:
		// their usage is unknown, not zero.
		if ro || (!contract && n == 0) {
			n = -1
		}
		out[name] = toolforge.Tool{Name: name, Description: t.Description, ReadOnly: ro, HasContract: contract, HasReady: ready, Calls: n}
	}
	return out
}

// registerComposite exposes an approved chain as a tool; every step runs
// through the step tool's own wrapped handler, so its gates still apply.
func (r *toolRegistry) registerComposite(c toolforge.Composite) {
	if _, ok := r.catalog[c.Name]; ok {
		return
	}
	if !c.ReadOnly {
		mutationContracts[c.Name] = toolcontract.Replay(c.Name)
	}
	props := map[string]any{"idempotency_key": map[string]any{"type": "string"}}
	for _, in := range c.Inputs {
		props[in] = map[string]any{}
	}
	tool := &mcp.Tool{Name: c.Name, Description: "[composite] " + c.Description, InputSchema: map[string]any{"type": "object", "properties": props}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: c.ReadOnly}}
	addTool(r, tool, func(ctx context.Context, req *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, map[string]any, error) {
		var outputs []map[string]any
		for i, s := range c.Steps {
			invoke := r.invokers[s.Tool]
			if invoke == nil {
				return nil, nil, fmt.Errorf("step %d: %s is no longer registered", i, s.Tool)
			}
			args := toolforge.Expand(s.Args, in, outputs)
			if key, ok := in["idempotency_key"].(string); ok && key != "" {
				sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", c.Name, i, key)))
				args["idempotency_key"] = hex.EncodeToString(sum[:16])
			}
			_, out, err := invoke(ctx, args)
			if err != nil {
				return nil, map[string]any{"failed_step": i, "outputs": outputs}, fmt.Errorf("step %d (%s): %w", i, s.Tool, err)
			}
			m, _ := object(out)
			outputs = append(outputs, m)
		}
		return nil, map[string]any{"steps": outputs}, nil
	})
}

func registerToolForge(r *toolRegistry, auditPath string) {
	if list, err := toolforge.Load(); err == nil {
		for _, c := range list {
			r.registerComposite(c)
		}
	}
	addTool(r, &mcp.Tool{Name: "tool_forge", Description: "Improve MCPshka's own toolset. audit: catalog findings (overlapping tools to merge, mutations without contracts, tools without readiness, unused mutations). list: approved composites. compose (Face ID): register a composite tool x_* chaining existing tools with {{input.k}}/{{steps.N.k}} arguments — available immediately, every step keeps its own gates. remove (Face ID): drop a composite. request: record a capability that needs new code (goal, missing, acceptance) for an agent and a release. Use when tool_resolve answers CAPABILITY_MISSING.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in ToolForgeInput) (*mcp.CallToolResult, ToolForgeResult, error) {
		var out ToolForgeResult
		switch in.Action {
		case "audit":
			var tools []toolforge.Tool
			for _, t := range r.forgeCatalog(auditPath) {
				tools = append(tools, t)
			}
			out.Findings = toolforge.Audit(tools)
		case "list":
			out.Composites, _ = toolforge.Load()
		case "compose", "remove":
			if err := requireActiveAdmin(ctx, in.SessionID); err != nil {
				return nil, out, err
			}
			if in.Action == "remove" {
				if err := toolforge.Remove(in.Name); err != nil {
					return nil, out, err
				}
				out.Done, out.Next = "removed "+in.Name, "the tool disappears after the next MCPshka restart"
				break
			}
			if in.Composite == nil {
				return nil, out, errors.New("compose needs a composite")
			}
			c, err := toolforge.Validate(*in.Composite, r.forgeCatalog(auditPath))
			if err != nil {
				return nil, out, err
			}
			c.ApprovedAt, c.Session = time.Now().UTC(), in.SessionID
			if err := toolforge.Save(c); err != nil {
				return nil, out, err
			}
			r.registerComposite(c)
			out.Done, out.Next = "registered "+c.Name, "refresh the connector or call it through tool_invoke"
		case "request":
			if in.Request == nil {
				return nil, out, errors.New("request needs goal, missing and acceptance")
			}
			rq := *in.Request
			sum := sha256.Sum256([]byte(rq.Goal + rq.Missing))
			rq.ID, rq.At, rq.State = hex.EncodeToString(sum[:8]), time.Now().UTC(), "open"
			if err := toolforge.SaveRequest(rq); err != nil {
				return nil, out, err
			}
			out.Done, out.Next = "request "+rq.ID+" recorded", "with the owner's consent an agent implements it (agent_task), then integration_ship and release"
		default:
			return nil, out, errors.New("action must be audit, list, compose, remove or request")
		}
		return nil, out, nil
	})
}
