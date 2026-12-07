package e2e

// Постоянный набор сквозных испытаний (ROADMAP P5, docs/audit/E2E.md).
// Каждый тест поднимает настоящий HTTP MCP-сервер MCPshka (HTTPHandler) на
// временном каталоге состояния и ходит в него MCP-клиентом go-sdk — тем же
// транспортом, что ChatGPT/Claude/Codex. Внутренние пакеты не вызываются,
// кроме подготовки фикстур.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/audit"
	"mcpshka/internal/jobs"
	"mcpshka/internal/mcpserver"
	"mcpshka/internal/policy"
	"mcpshka/internal/statestore"
)

const bearer = "e2e-token"

type stand struct {
	t       *testing.T
	manager *jobs.Manager
	work    string
	srv     *httptest.Server
}

func newStand(t *testing.T) *stand {
	t.Helper()
	return newStandWithHandler(t, func(m *jobs.Manager) http.Handler { return mcpserver.HTTPHandler(m, bearer) })
}

func newStandWithHandler(t *testing.T, handler func(*jobs.Manager) http.Handler, journal ...bool) *stand {
	t.Helper()
	return newStandWithPolicy(t, handler, &policy.Policy{}, journal...)
}

func newStandWithPolicy(t *testing.T, handler func(*jobs.Manager) http.Handler, p *policy.Policy, journal ...bool) *stand {
	t.Helper()
	base, work := t.TempDir(), t.TempDir()
	p.AllowedWorkdirs = []string{work}
	// The production layout: SQLite authority next to the jobs root (as
	// /var/lib/mcpshka/{state.db,state.mode,jobs}); without it leases are
	// file-only and refuse interactive holders.
	if _, err := statestore.Open(filepath.Join(base, "state.db")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "state.mode"), []byte("sqlite-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var log *audit.Logger
	if len(journal) > 0 && journal[0] {
		var err error
		log, err = audit.New(filepath.Join(base, "audit.jsonl"), 0)
		if err != nil {
			t.Fatal(err)
		}
	}
	manager, err := jobs.NewWithAudit(filepath.Join(base, "jobs"), p, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler(manager))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { manager.Close(5 * time.Second) })
	return &stand{t: t, manager: manager, work: work, srv: srv}
}

type authTransport struct {
	base  http.RoundTripper
	token string
}

func (a authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+a.token)
	return a.base.RoundTrip(r)
}

// connect opens a fresh MCP session; closing it models a dropped client.
func (s *stand) connect() *mcp.ClientSession {
	s.t.Helper()
	return s.connectWithBearer(bearer)
}

func (s *stand) connectWithBearer(token string) *mcp.ClientSession {
	s.t.Helper()
	ct := &mcp.StreamableClientTransport{Endpoint: s.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: authTransport{base: http.DefaultTransport, token: token}, Timeout: 2 * time.Minute}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	return cs
}

// call invokes a tool directly or, when the default catalog hides it, through
// tool_invoke — the documented route for every client. raw is the reply size.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) (raw int, toolErr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "tool_invoke", Arguments: map[string]any{"name": name, "arguments": args}})
	}
	if err != nil {
		t.Fatalf("%s: transport: %v", name, err)
	}
	body, _ := json.Marshal(res)
	if res.IsError {
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				return len(body), tc.Text
			}
		}
		return len(body), "error"
	}
	data, _ := json.Marshal(res.StructuredContent)
	var wrapped struct {
		Output json.RawMessage `json:"output"`
		Tool   string          `json:"tool"`
	}
	if json.Unmarshal(data, &wrapped) == nil && wrapped.Tool == name && len(wrapped.Output) > 0 {
		data = wrapped.Output
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s: decode %s: %v", name, data, err)
		}
	}
	return len(body), ""
}
