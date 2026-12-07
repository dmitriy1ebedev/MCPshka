package memory

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mcpshka/internal/knowledge"
	"mcpshka/internal/runoutcome"
)

// Session archive sync (ROADMAP S4.K2.4). Claude Code and Codex keep every
// session as JSONL under root's home; the root CLI (memory-sync, run by the
// session hook) reads them where they are — nothing is copied — and adds
// only the owner's words and final answers, secrets
// masked, as pending inbox chunks. Each file keeps its byte offset in
// mem_inbox_seen: a JSONL only grows, so a rerun or an interrupted sync
// continues from there and never duplicates a chunk. The importer runs locally.

// SessionKeep is how long a fully synced transcript stays on disk (Claude
// Code's own default retention).
var SessionKeep = 30 * 24 * time.Hour

var SessionRoots = []string{"/root/.claude/projects", "/root/.codex/sessions", "/root/.codex/archived_sessions"}

const (
	sessionChunk = 3000     // UTF-8 bytes per inbox chunk
	syncBudget   = 64 << 20 // bytes read per run; the next run continues
)

const seenSchema = "CREATE TABLE IF NOT EXISTS mem_inbox_seen(file TEXT PRIMARY KEY, offset INTEGER NOT NULL, at TEXT NOT NULL);\n"

// SyncReport is one sync run.
type SyncReport struct {
	runoutcome.Result
	Files     int         `json:"files"`
	Chunks    int         `json:"chunks"`
	Bytes     int64       `json:"bytes"`
	Remaining bool        `json:"remaining,omitempty"` // budget reached: run again
	Pruned    int         `json:"pruned,omitempty"`    // fully synced session files past SessionKeep
	Inbox     InboxReport `json:"inbox"`
}

type sessionLine struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Sidechain bool            `json:"isSidechain"`
	Meta      bool            `json:"isMeta"`
	Message   *sessionMessage `json:"message"`
	Payload   *sessionMessage `json:"payload"`
}

type sessionMessage struct {
	Type    string          `json:"type"`
	Phase   string          `json:"phase"`
	Stop    string          `json:"stop_reason"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// turnText reads one JSONL line of either tool: user and assistant text only;
// tool calls, tool results and injected context are not the owner's words.
func turnText(raw []byte) (role, text string, at time.Time) {
	var l sessionLine
	if json.Unmarshal(raw, &l) != nil || l.Sidechain || l.Meta {
		return "", "", at
	}
	at, _ = time.Parse(time.RFC3339Nano, l.Timestamp)
	m := l.Message
	if l.Type == "response_item" {
		m = l.Payload
		if m == nil {
			return "", "", at
		}
		switch m.Type {
		case "function_call", "custom_tool_call", "web_search_call":
			return "tool", "", at
		case "message":
		default:
			return "", "", at
		}
	} else if l.Type != "user" && l.Type != "assistant" {
		return "", "", at
	}
	if m == nil || (m.Role != "user" && m.Role != "assistant") {
		return "", "", at
	}
	role = m.Role
	if role == "assistant" {
		switch {
		case m.Phase == "final_answer", m.Stop == "end_turn":
			role = "final"
		case m.Phase != "", m.Stop != "":
			return "tool", "", at
		}
	}
	var s string
	if json.Unmarshal(m.Content, &s) != nil {
		var parts []struct{ Type, Text string }
		if json.Unmarshal(m.Content, &parts) != nil {
			return "", "", at
		}
		var b []string
		for _, p := range parts {
			switch p.Type {
			case "text", "input_text", "output_text":
				b = append(b, p.Text)
			case "tool_result", "tool_use", "server_tool_use":
				return "tool", "", at
			}
		}
		s = strings.Join(b, "\n")
	}
	s = strings.TrimSpace(s)
	if role == "user" {
		for _, prefix := range []string{"<environment_context>", "<permissions instructions>", "<collaboration_mode>", "<skills_instructions>", "<system-reminder>", "<local-command-", "<command-name>", "<task-notification>", "<bash-"} {
			if strings.HasPrefix(s, prefix) {
				return "", "", at
			}
		}
		if l.Type == "response_item" && strings.HasPrefix(s, "# AGENTS.md instructions\n") && strings.Contains(s, "<INSTRUCTIONS>") {
			return "", "", at
		}
	}
	if s == "" {
		return "", "", at
	}
	return role, s, at
}

// SyncSessions adds new turns of every *.jsonl under roots to the inbox.
func (s *Store) SyncSessions(ctx context.Context, roots []string) (rep SyncReport, runErr error) {
	input := false
	blocker, next := "", ""
	defer func() {
		if runErr != nil && blocker == "" {
			blocker, next = "session_sync_failed", "inspect the sync error before retrying"
		}
		rep.Result = runoutcome.Resolve(rep.Chunks, input, blocker, next)
	}()
	if _, err := s.exec(ctx, inboxSchema+"\n"+seenSchema); err != nil {
		return rep, err
	}
	rows, err := s.exec(ctx, "SELECT file, offset FROM mem_inbox_seen;")
	if err != nil {
		return rep, err
	}
	seen := map[string]int64{}
	for _, r := range rows {
		n, _ := r["offset"].(float64)
		seen[str(r, "file")] = int64(n)
	}
	var files []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() && strings.HasSuffix(p, ".jsonl") {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			blocker, next = "session_source_unreadable", "restore archive directory access and rerun memory-sync"
			continue
		}
	}
	sort.Strings(files)
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			blocker, next = "session_file_unreadable", "check session file before retrying memory-sync"
			continue
		}
		key := f
		// Codex moves rollouts to archived_sessions without renaming them.
		// Reuse a cursor created by earlier binaries at the old location.
		if strings.HasPrefix(filepath.Base(f), "rollout-") {
			key = "codex:" + filepath.Base(f)
			if _, ok := seen[key]; !ok {
				for path := range seen {
					if filepath.Base(path) == filepath.Base(f) {
						key = path
						break
					}
				}
			}
		}
		if info.Size() < seen[key] {
			blocker, next = "session_cursor_past_end", "inspect archive truncation and its persisted offset"
			continue
		}
		if info.Size() == seen[key] {
			// Every byte is in the inbox already: an old transcript is only
			// disk (0.27.0 R-9; 07.12 Codex held 2 GB).
			if seen[key] > 0 && time.Since(info.ModTime()) > SessionKeep && os.Remove(f) == nil {
				rep.Pruned++
			}
			continue
		}
		input = true
		if rep.Bytes >= syncBudget {
			rep.Remaining = true
			break
		}
		n, read, err := s.syncFile(ctx, f, key, seen[key], syncBudget-rep.Bytes)
		if err != nil {
			blocker, next = "session_file_read_or_commit_failed", "inspect the file and persisted offset before retrying"
			return rep, err
		}
		seen[key] += read
		rep.Remaining = rep.Remaining || rep.Bytes+read >= syncBudget
		if n == 0 && blocker == "" {
			blocker, next = "session_cursor_has_no_new_complete_turns", "wait for a complete turn or inspect the skipped input"
		}
		rep.Files++
		rep.Chunks += n
		rep.Bytes += read
	}
	if rep.Chunks > 0 && blocker == "session_cursor_has_no_new_complete_turns" {
		blocker, next = "", ""
	}
	rep.Inbox, err = s.Inbox(ctx)
	return rep, err
}

// syncFile reads complete lines from offset, turns them into chunks and
// stores chunks and the new offset in one transaction.
func (s *Store) syncFile(ctx context.Context, file, key string, offset, budget int64) (int, int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, 0, err
	}
	r := bufio.NewReaderSize(f, 1<<20)
	var chunks []string
	var chunk strings.Builder
	var first time.Time
	var owner, pending string
	flush := func() {
		text := ""
		if owner != "" {
			text = "owner: " + knowledge.MaskSecrets(owner) + "\n"
		}
		if pending != "" {
			text += "assistant: " + knowledge.MaskSecrets(pending) + "\n"
		}
		if chunk.Len() > 0 && chunk.Len()+len(text) > sessionChunk {
			chunks = append(chunks, chunk.String())
			chunk.Reset()
		}
		for len(text) > sessionChunk {
			part := truncate(text, sessionChunk)
			chunks = append(chunks, part)
			text = text[len(part):]
		}
		chunk.WriteString(text)
		owner, pending = "", ""
	}
	read := int64(0)
	for read < budget {
		if ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
		raw, err := r.ReadSlice('\n')
		size := int64(len(raw))
		oversize := err == bufio.ErrBufferFull
		for err == bufio.ErrBufferFull {
			raw, err = r.ReadSlice('\n')
			size += int64(len(raw))
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return 0, 0, err
			}
			break // a partial last line is read again next time
		}
		read += size
		if oversize {
			continue
		}
		role, text, at := turnText(raw)
		if role == "" {
			continue
		}
		if first.IsZero() {
			first = at
		}
		switch role {
		case "assistant":
			pending = text // compatibility with unphased transcripts
		case "tool":
			pending = ""
		case "final":
			pending = text
			flush()
		case "user":
			flush()
			owner = text
		}
	}
	if read == 0 {
		return 0, 0, nil
	}
	flush()
	if chunk.Len() > 0 {
		chunks = append(chunks, chunk.String())
	}
	if first.IsZero() {
		first = s.now()
	}
	name := filepath.Base(filepath.Dir(file)) + "/" + strings.TrimSuffix(filepath.Base(file), ".jsonl")
	var q strings.Builder
	q.WriteString("BEGIN IMMEDIATE;\nCREATE TEMP TABLE session_fence(ok INTEGER CHECK(ok=1));\n")
	fmt.Fprintf(&q, "INSERT INTO session_fence SELECT coalesce((SELECT offset FROM mem_inbox_seen WHERE file=%s),0)=%d;\n", lit(key), offset)
	for i, text := range chunks {
		sum := sha256.Sum256([]byte(text))
		id := "chat:" + hex.EncodeToString(sum[:8])
		title := clean(fmt.Sprintf("сессия %s %s (%d)", name, first.Format("2006-01-02"), i+1), 200)
		q.WriteString("INSERT OR IGNORE INTO mem_inbox(id,file,title,text,at) VALUES(" + lit(id) + "," + lit("session:"+file) + "," + lit(title) + "," + lit(text) + "," + litTime(&first) + ");\n")
	}
	now := s.now().UTC()
	q.WriteString(fmt.Sprintf("INSERT INTO mem_inbox_seen(file,offset,at) VALUES(%s,%d,%s) ON CONFLICT(file) DO UPDATE SET offset=excluded.offset, at=excluded.at;\nCOMMIT;\nSELECT total_changes()-2 AS inserted;", lit(key), offset+read, litTime(&now)))
	rows, err := s.execFor(ctx, 30*time.Second, q.String())
	if err != nil {
		return 0, 0, err
	}
	n, _ := rows[0]["inserted"].(float64)
	return int(n), read, nil
}
