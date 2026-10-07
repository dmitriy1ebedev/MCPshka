package systemdsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	systemctlPath   = "/usr/bin/systemctl"
	journalctlPath  = "/usr/bin/journalctl"
	commandTimeout  = 15 * time.Second
	maxErrorBytes   = 2048
	DefaultLogLines = 100
	MaxLogLines     = 500
	DefaultLogBytes = 32 * 1024
	MaxLogBytes     = 64 * 1024
	DefaultLogSince = 15 * time.Minute
	MaxLogSince     = 24 * time.Hour
)

type Status struct {
	Service        string `json:"service"`
	LoadState      string `json:"load_state,omitempty"`
	ActiveState    string `json:"active_state,omitempty"`
	SubState       string `json:"sub_state,omitempty"`
	UnitFileState  string `json:"unit_file_state,omitempty"`
	MainPID        int    `json:"main_pid,omitempty"`
	NRestarts      int    `json:"n_restarts,omitempty"`
	ExecMainStatus int    `json:"exec_main_status,omitempty"`
}

type Logs struct {
	Service      string   `json:"service"`
	SinceSeconds int64    `json:"since_seconds"`
	Lines        []string `json:"lines"`
	Bytes        int      `json:"bytes"`
	Truncated    bool     `json:"truncated"`
}

type JournalPage struct {
	Service      string   `json:"service"`
	SinceSeconds int64    `json:"since_seconds"`
	Lines        []string `json:"lines"`
	NextCursor   string   `json:"next_cursor,omitempty"`
	Bytes        int      `json:"bytes"`
	Truncated    bool     `json:"truncated"`
}

type runner func(context.Context, ...string) ([]byte, error)
type journalRunner func(context.Context, int, ...string) ([]byte, bool, error)

type Service struct {
	statusAllowed  map[string]struct{}
	restartAllowed map[string]struct{}
	run            runner
	journal        journalRunner
}

func NewFromEnvironment() *Service {
	status := map[string]struct{}{
		"mcpshka.service":        {},
		"mcpshka-tunnel.service": {},
	}
	restart := map[string]struct{}{}
	addList(status, os.Getenv("MCPSHKA_SYSTEMD_SERVICES"))
	addList(restart, os.Getenv("MCPSHKA_SYSTEMD_RESTART_SERVICES"))
	for name := range restart {
		status[name] = struct{}{}
	}
	delete(restart, "mcpshka.service")
	return newService(status, restart, runSystemctl)
}

func newService(statusAllowed, restartAllowed map[string]struct{}, run runner, journal ...journalRunner) *Service {
	if statusAllowed == nil {
		statusAllowed = map[string]struct{}{}
	}
	if restartAllowed == nil {
		restartAllowed = map[string]struct{}{}
	}
	jr := runJournalctl
	if len(journal) > 0 && journal[0] != nil {
		jr = journal[0]
	}
	return &Service{
		statusAllowed:  cloneSet(statusAllowed),
		restartAllowed: cloneSet(restartAllowed),
		run:            run,
		journal:        jr,
	}
}

func (s *Service) Status(ctx context.Context, name string) (Status, error) {
	if err := s.requireAllowed(name, false); err != nil {
		return Status{}, err
	}
	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := s.run(child,
		"show",
		"--no-pager",
		"--property=Id,LoadState,ActiveState,SubState,UnitFileState,MainPID,NRestarts,ExecMainStatus",
		name,
	)
	if err != nil {
		return Status{}, fmt.Errorf("systemctl show %s: %w: %s", name, err, bounded(out))
	}
	status := Status{Service: name}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "Id":
			if value != "" && value != name {
				return Status{}, fmt.Errorf("systemctl returned unexpected unit %q", value)
			}
		case "LoadState":
			status.LoadState = value
		case "ActiveState":
			status.ActiveState = value
		case "SubState":
			status.SubState = value
		case "UnitFileState":
			status.UnitFileState = value
		case "MainPID":
			status.MainPID, _ = strconv.Atoi(value)
		case "NRestarts":
			status.NRestarts, _ = strconv.Atoi(value)
		case "ExecMainStatus":
			status.ExecMainStatus, _ = strconv.Atoi(value)
		}
	}
	if status.LoadState == "" && status.ActiveState == "" {
		return Status{}, errors.New("systemctl status response is incomplete")
	}
	return status, nil
}

func (s *Service) Logs(ctx context.Context, name string, since time.Duration, lines, maxBytes int) (Logs, error) {
	if err := s.requireAllowed(name, false); err != nil {
		return Logs{}, err
	}
	if since <= 0 {
		since = DefaultLogSince
	}
	if since > MaxLogSince {
		since = MaxLogSince
	}
	if lines <= 0 {
		lines = DefaultLogLines
	}
	if lines > MaxLogLines {
		lines = MaxLogLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultLogBytes
	}
	if maxBytes > MaxLogBytes {
		maxBytes = MaxLogBytes
	}

	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	sinceUnix := time.Now().Add(-since).Unix()
	out, truncated, err := s.journal(child, maxBytes,
		"--no-pager",
		"--output=short-iso-precise",
		"--unit="+name,
		"--since=@"+strconv.FormatInt(sinceUnix, 10),
		"--lines="+strconv.Itoa(lines),
	)
	if err != nil {
		return Logs{}, fmt.Errorf("journalctl %s: %w: %s", name, err, bounded(out))
	}
	text := strings.TrimRight(string(out), "\n")
	var entries []string
	if text != "" {
		entries = strings.Split(text, "\n")
	}
	return Logs{
		Service: name, SinceSeconds: int64(since / time.Second),
		Lines: entries, Bytes: len(out), Truncated: truncated,
	}, nil
}

func (s *Service) JournalRead(ctx context.Context, name string, since time.Duration, lines, maxBytes int, cursor string) (JournalPage, error) {
	if err := s.requireAllowed(name, false); err != nil {
		return JournalPage{}, err
	}
	if since <= 0 {
		since = DefaultLogSince
	}
	if since > MaxLogSince {
		since = MaxLogSince
	}
	if lines <= 0 {
		lines = DefaultLogLines
	}
	if lines > MaxLogLines {
		lines = MaxLogLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultLogBytes
	}
	if maxBytes > MaxLogBytes {
		maxBytes = MaxLogBytes
	}
	cursor = strings.TrimSpace(cursor)
	if cursor != "" && !validJournalCursor(cursor) {
		return JournalPage{}, errors.New("invalid journal cursor")
	}

	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	args := []string{
		"--no-pager",
		"--output=short-iso-precise",
		"--unit=" + name,
		"--show-cursor",
		"--lines=" + strconv.Itoa(lines),
	}
	if cursor == "" {
		sinceUnix := time.Now().Add(-since).Unix()
		args = append(args, "--since=@"+strconv.FormatInt(sinceUnix, 10))
	} else {
		args = append(args, "--after-cursor="+cursor)
	}

	out, truncated, err := s.journal(child, maxBytes, args...)
	if err != nil {
		return JournalPage{}, fmt.Errorf("journalctl %s: %w: %s", name, err, bounded(out))
	}
	entries, nextCursor := parseJournalPage(out)
	return JournalPage{
		Service: name, SinceSeconds: int64(since / time.Second),
		Lines: entries, NextCursor: nextCursor, Bytes: len(out), Truncated: truncated,
	}, nil
}

func validJournalCursor(cursor string) bool {
	if len(cursor) == 0 || len(cursor) > 1024 {
		return false
	}
	return !strings.ContainsAny(cursor, "\x00\r\n")
}

func parseJournalPage(out []byte) ([]string, string) {
	rawLines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	lines := make([]string, 0, len(rawLines))
	nextCursor := ""
	for _, line := range rawLines {
		if strings.HasPrefix(line, "-- cursor: ") {
			candidate := strings.TrimSpace(strings.TrimPrefix(line, "-- cursor: "))
			if validJournalCursor(candidate) {
				nextCursor = candidate
			}
			continue
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nextCursor
}

func (s *Service) Restart(ctx context.Context, name string) (Status, error) {
	if err := s.requireAllowed(name, true); err != nil {
		return Status{}, err
	}
	if name == "mcpshka.service" {
		return Status{}, errors.New("mcpshka.service restart is reserved for guarded self-deploy")
	}
	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := s.run(child, "restart", name)
	if err != nil {
		return Status{}, fmt.Errorf("systemctl restart %s: %w: %s", name, err, bounded(out))
	}
	return s.Status(ctx, name)
}

func (s *Service) requireAllowed(name string, restart bool) error {
	if !validServiceName(name) {
		return fmt.Errorf("invalid systemd service name %q", name)
	}
	allowed := s.statusAllowed
	kind := "status"
	if restart {
		allowed = s.restartAllowed
		kind = "restart"
	}
	if _, ok := allowed[name]; !ok {
		return fmt.Errorf("systemd service %q is not in the %s allowlist", name, kind)
	}
	return nil
}

func addList(dst map[string]struct{}, raw string) {
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if validServiceName(item) {
			dst[item] = struct{}{}
		}
	}
}

func validServiceName(name string) bool {
	if len(name) < len("a.service") || len(name) > 128 || !strings.HasSuffix(name, ".service") || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '@' || r == '_' || r == '-' || r == '.' || r == ':' {
			continue
		}
		return false
	}
	return true
}

func cloneSet(src map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(src))
	for k := range src {
		out[k] = struct{}{}
	}
	return out
}

func runSystemctl(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, systemctlPath, args...)
	return cmd.CombinedOutput()
}

type cappedBuffer struct {
	mu        sync.Mutex
	limit     int
	buf       []byte
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - len(b.buf)
	if remaining > 0 {
		keep := len(p)
		if keep > remaining {
			keep = remaining
		}
		b.buf = append(b.buf, p[:keep]...)
	}
	if remaining <= 0 || len(p) > remaining {
		b.truncated = true
	}
	return len(p), nil
}

func runJournalctl(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
	buf := &cappedBuffer{limit: maxBytes}
	cmd := exec.CommandContext(ctx, journalctlPath, args...)
	cmd.Stdout = buf
	cmd.Stderr = buf
	err := cmd.Run()
	return append([]byte(nil), buf.buf...), buf.truncated, err
}

func bounded(data []byte) string {
	if len(data) > maxErrorBytes {
		data = data[:maxErrorBytes]
	}
	return strings.TrimSpace(string(data))
}
