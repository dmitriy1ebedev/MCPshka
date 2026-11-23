package mcpserver

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/audit"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/jobs"
	"mcpshka/internal/memory"
)

var memoryNightRunning atomic.Bool

func registerMemory(r *toolRegistry, m *jobs.Manager) {
	open := func() (*memory.Store, error) { return memory.Open(m.StateDir()) }
	if brokerclient.Enabled() && memoryNightRunning.CompareAndSwap(false, true) {
		go memory.Night(m.StateDir(), func(line string) { _ = m.AuditLogger().Log(audit.Event{Type: "memory_consolidate", Result: line}) })
	}
	addTool(r, &mcp.Tool{Name: "memory_write", Description: "«Запиши в базу …»: one distilled record (decision, lesson, problem, fact, preference, note); «напомни …» is kind=reminder with remind_at. Give questions: 5–10 ways the owner would ask for it. The same title with a new body supersedes the old one and keeps its history; question_sets only adds questions to existing records by source; «забудь …» is forget=<id> (leaves recall, stays in history; erase=true removes it with its index). Requires retry key.", Annotations: &mcp.ToolAnnotations{}}, func(ctx context.Context, _ *mcp.CallToolRequest, in memory.WriteInput) (*mcp.CallToolResult, memory.WriteResult, error) {
		if in.Optimize != "" || in.OptimizeUndo != "" {
			if err := memoryFaceID(ctx, in.AdminSessionID); err != nil {
				return nil, memory.WriteResult{}, err
			}
		}
		out, e := memory.WriteWith(ctx, open, in)
		return nil, out, e
	})
	addTool(r, &mcp.Tool{Name: "memory_recall", Description: "«Вспомни», «поищи в базе знаний», «мы уже находили/решали», «как в прошлый раз» — call this before answering: best records for plain words from the whole memory (own records and knowledge) with source, date and why ranked; as_of answers what was true then; id inspects one record with its questions; kind and tag narrow the answer (kind=problem — incidents, kind=preference — how the owner works, tag — a device or artifact); due=true lists reminders whose time has come; without_questions lists records still lacking recall questions; inbox=true gives the next chat-archive chunks to distil. Words (BM25) and meaning (word vectors) fused; no model or network call.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, in memory.Query) (*mcp.CallToolResult, memory.RecallResult, error) {
		out, e := memory.RecallWith(ctx, open, in)
		return nil, out, e
	})
}

// memoryFaceID: optimize rewrites what the owner's memory answers, so it acts
// as the owner (reversible, but not without the Face ID window).
func memoryFaceID(ctx context.Context, id string) error {
	type view struct {
		State string `json:"state"`
	}
	if owner, err := adminOwner(ctx); err == nil {
		if s, err := runAdminSession[view](ctx, "status", id, owner); err == nil && s.State == "active" {
			return nil
		}
	}
	return errors.New("memory optimize acts as the owner: an active Face ID window (admin_session_id) is required")
}
