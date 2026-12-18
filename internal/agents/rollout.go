package agents

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	rolloutSessions    = "/root/.codex/sessions" // the delegated attempt unit sets HOME=/root
	rolloutHeaderLimit = 256 << 10
	rolloutTailLimit   = 4 << 20
)

// TokenUsage holds Codex's cumulative counters for one task attempt.
type TokenUsage struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
}

func WithTokenUsage(t Task) Task {
	if t.Agent == Codex && t.State != "QUEUED" && !t.StartedAt.IsZero() && filepath.IsAbs(t.Path) {
		t.TokenUsage = rolloutUsage(rolloutSessions, t)
	}
	return t
}

func rolloutUsage(sessions string, t Task) *TokenUsage {
	end := t.StartedAt.Add(3 * time.Hour) // the maximum lifetime of an attempt unit
	if !t.FinishedAt.IsZero() && t.FinishedAt.Before(end) {
		end = t.FinishedAt
	}
	start := t.StartedAt.In(time.Local)
	// Codex names rollouts rollout-2026-12-01T20-18-14-<uuid>.jsonl (dashes,
	// local time); the colon layout skipped every file (01.12, CX-COST).
	const filenameTime = "rollout-2006-01-02T15-04-05"
	minName, maxName := start.Format(filenameTime), end.In(start.Location()).Format(filenameTime)+"~"
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	var best *os.File
	defer func() {
		if best != nil {
			best.Close()
		}
	}()
	var earliest time.Time
	candidates := 0
	for ; !day.After(end); day = day.AddDate(0, 0, 1) {
		dir, err := os.Open(filepath.Join(sessions, day.Format("2006/01/02")))
		if err != nil {
			continue
		}
		entries, _ := dir.ReadDir(1024)
		dir.Close()
		for _, entry := range entries {
			name := entry.Name()
			if !entry.Type().IsRegular() || !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			// The filename uses local wall time to the second. The header has the exact UTC time.
			if name < minName || name > maxName {
				continue
			}
			candidates++
			if candidates > 64 {
				return nil
			}
			f, err := os.OpenFile(filepath.Join(dir.Name(), name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				continue
			}
			at := matchingRollout(f, t.Path, t.StartedAt, end)
			if at.IsZero() || (!earliest.IsZero() && !at.Before(earliest)) {
				f.Close()
				continue
			}
			if best != nil {
				best.Close()
			}
			earliest, best = at, f
		}
	}
	if best == nil {
		return nil
	}
	return lastTokenUsage(best)
}

func matchingRollout(f *os.File, path string, start, end time.Time) time.Time {
	line, err := bufio.NewReaderSize(f, rolloutHeaderLimit).ReadSlice('\n')
	if err != nil {
		return time.Time{}
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			Time   time.Time       `json:"timestamp"`
			CWD    string          `json:"cwd"`
			Source json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" || filepath.Clean(meta.Payload.CWD) != filepath.Clean(path) {
		return time.Time{}
	}
	// Explicit interactive sessions and subagents can use the same directory.
	if len(meta.Payload.Source) != 0 && string(meta.Payload.Source) != `"exec"` {
		return time.Time{}
	}
	at := meta.Payload.Time
	if at.Before(start) || at.After(end) {
		return time.Time{}
	}
	return at
}

func lastTokenUsage(f *os.File) *TokenUsage {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	offset := max(0, info.Size()-rolloutTailLimit)
	raw := make([]byte, info.Size()-offset)
	if _, err := f.ReadAt(raw, offset); err != nil {
		return nil
	}
	if offset != 0 {
		_, raw, _ = bytes.Cut(raw, []byte{'\n'})
	}
	for len(raw) != 0 {
		end := bytes.LastIndexByte(raw, '\n')
		line := raw[end+1:]
		raw = raw[:max(0, end)]
		if !bytes.Contains(line, []byte(`"token_count"`)) {
			continue
		}
		var event struct {
			Type    string `json:"type"`
			Payload struct {
				Type string `json:"type"`
				Info struct {
					Total *TokenUsage `json:"total_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &event) == nil && event.Type == "event_msg" && event.Payload.Type == "token_count" && event.Payload.Info.Total != nil {
			return event.Payload.Info.Total
		}
	}
	return nil
}
