// Package calllog keeps one JSON line per MCP tool call (P0-5, audit
// 03.12.2026): the audit log records only mutations, so reads, refusals
// before a contract and whole client sessions were invisible — battle
// metrics (calls per task, waits, refusals, reply sizes) could not be
// measured. No arguments or results are stored: only who/what/how long/how
// it ended and how big the reply was.
package calllog

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Entry is one call.
type Entry struct {
	At     time.Time `json:"at"`
	Client string    `json:"client,omitempty"`
	Tool   string    `json:"tool"`
	Via    string    `json:"via,omitempty"` // tool_invoke when routed through it
	Ms     int64     `json:"ms"`
	Error  bool      `json:"error,omitempty"`
	Code   string    `json:"code,omitempty"`
	Bytes  int       `json:"bytes"`
}

// MaxBytes rotates the journal to <file>.1 (one generation is kept).
const MaxBytes = 16 << 20

type Logger struct {
	mu   sync.Mutex
	path string
}

// New logs into dir/calls.jsonl; a nil Logger logs nothing.
func New(dir string) *Logger { return &Logger{path: filepath.Join(dir, "calls.jsonl")} }

var (
	shared   sync.Map
	lastMu   sync.Mutex
	lastSeen *Logger
)

// For returns the one logger of a state directory (servers built over the
// same state share it); Last is the most recent one, for derived surfaces.
func For(dir string) *Logger {
	l, _ := shared.LoadOrStore(dir, New(dir))
	lastMu.Lock()
	defer lastMu.Unlock()
	lastSeen = l.(*Logger)
	return lastSeen
}

func Last() *Logger {
	lastMu.Lock()
	defer lastMu.Unlock()
	return lastSeen
}

var codeRE = regexp.MustCompile(`\[([A-Z_]{3,})\](?: ([A-Z_]{3,}))?`)

// Middleware bounds and records tools/call; other methods pass through untouched.
func (l *Logger) Middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		start := time.Now()
		res, err := next(ctx, method, req)
		var size int
		if tr, ok := res.(*mcp.CallToolResult); err == nil && ok && tr != nil {
			res, size = boundResult(tr)
		}
		if l == nil {
			return res, err
		}
		e := Entry{At: start.UTC(), Ms: time.Since(start).Milliseconds(), Bytes: size}
		if r, ok := req.(*mcp.CallToolRequest); ok && r.Params != nil {
			e.Tool = r.Params.Name
			if e.Tool == "tool_invoke" {
				var inner struct {
					Name string `json:"name"`
				}
				if json.Unmarshal(r.Params.Arguments, &inner) == nil && inner.Name != "" {
					e.Via, e.Tool = e.Tool, inner.Name
				}
			}
			if ss := r.Session; ss != nil {
				if p := ss.InitializeParams(); p != nil && p.ClientInfo != nil {
					e.Client = p.ClientInfo.Name
				}
			}
		}
		if err != nil {
			e.Error, e.Code = true, "PROTOCOL_ERROR"
		} else if tr, ok := res.(*mcp.CallToolResult); ok && tr != nil {
			if tr.IsError {
				e.Error = true
				for _, c := range tr.Content {
					if t, ok := c.(*mcp.TextContent); ok && t != nil {
						if m := codeRE.FindStringSubmatch(t.Text); m != nil {
							e.Code = m[1]
							if m[2] != "" {
								e.Code += "/" + m[2]
							}
						}
						break
					}
				}
			}
		}
		l.write(e)
		return res, err
	}
}

func (l *Logger) write(e Entry) {
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if st, err := os.Stat(l.path); err == nil && st.Size() > MaxBytes {
		_ = os.Rename(l.path, l.path+".1")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()
}

// Read returns the entries of the current journal (tests, metrics).
func Read(dir string) ([]Entry, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "calls.jsonl"))
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, line := range splitLines(raw) {
		var e Entry
		if json.Unmarshal(line, &e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, c := range b {
		if c == '\n' {
			if i > start {
				out = append(out, b[start:i])
			}
			start = i + 1
		}
	}
	return out
}
