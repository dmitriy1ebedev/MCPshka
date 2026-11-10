package mcpserver

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/audit"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/jobs"
	"mcpshka/internal/memory"
)

var memoryNightRunning atomic.Bool

// memoryNight consolidates the memory once a night after 03:00 local time:
// duplicates folded, day/week summaries written (0.11.2).
func memoryNight(m *jobs.Manager) {
	last := ""
	for {
		now := time.Now()
		if day := now.Format("2006-01-02"); now.Hour() >= 3 && last != day {
			last = day
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			result := "ok"
			if s, err := memory.OpenExisting(m.StateDir()); err == nil {
				rep, err := s.Consolidate(ctx)
				result = rep.Day + " dup " + strconv.Itoa(rep.Duplicates)
				if err != nil {
					result = err.Error()
				}
			}
			cancel()
			if l := m.AuditLogger(); l != nil {
				_ = l.Log(audit.Event{Type: "memory_consolidate", Result: result})
			}
		}
		time.Sleep(10 * time.Minute)
	}
}

func registerMemory(r *toolRegistry, m *jobs.Manager) {
	open := func() (*memory.Store, error) { return memory.Open(m.StateDir()) }
	if brokerclient.Enabled() && memoryNightRunning.CompareAndSwap(false, true) {
		go memoryNight(m)
	}
	addTool(r, &mcp.Tool{Name: "memory_write", Description: "«Запиши в базу …»: one distilled record (decision, lesson, problem, fact, note); «напомни …» is kind=reminder with remind_at. The same title with a new body supersedes the old one and keeps its history. Requires retry key.", Annotations: &mcp.ToolAnnotations{}}, func(ctx context.Context, _ *mcp.CallToolRequest, in memory.WriteInput) (*mcp.CallToolResult, memory.WriteResult, error) {
		out, e := memory.WriteWith(ctx, open, in)
		return nil, out, e
	})
	addTool(r, &mcp.Tool{Name: "memory_recall", Description: "«Вспомни / как решали …»: best records for plain words from the whole memory (own records and knowledge) with source, date and why ranked; as_of answers what was true then; due=true lists reminders whose time has come. No model or network call.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, in memory.Query) (*mcp.CallToolResult, memory.RecallResult, error) {
		out, e := memory.RecallWith(ctx, open, in)
		return nil, out, e
	})
}
