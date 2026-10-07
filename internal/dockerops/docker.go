package dockerops

import (
	"context"
	"encoding/json"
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
	dockerPath         = "/usr/bin/docker"
	commandTimeout     = 20 * time.Second
	DefaultListEntries = 64
	MaxListEntries     = 128
	DefaultLogLines    = 100
	MaxLogLines        = 500
	DefaultLogBytes    = 32 * 1024
	MaxLogBytes        = 64 * 1024
	DefaultLogSince    = 15 * time.Minute
	MaxLogSince        = 24 * time.Hour
	MaxCommandBytes    = 64 * 1024
)

type ContainerSummary struct {
	Name   string `json:"name"`
	Image  string `json:"image,omitempty"`
	State  string `json:"state,omitempty"`
	Status string `json:"status,omitempty"`
}

type ListResult struct {
	Containers []ContainerSummary `json:"containers"`
	Truncated  bool               `json:"truncated"`
}

type Status struct {
	Name         string `json:"name"`
	Status       string `json:"status,omitempty"`
	Running      bool   `json:"running"`
	Restarting   bool   `json:"restarting"`
	OOMKilled    bool   `json:"oom_killed"`
	Dead         bool   `json:"dead"`
	PID          int    `json:"pid,omitempty"`
	ExitCode     int    `json:"exit_code,omitempty"`
	Error        string `json:"error,omitempty"`
	StartedAt    string `json:"started_at,omitempty"`
	FinishedAt   string `json:"finished_at,omitempty"`
	HealthStatus string `json:"health_status,omitempty"`
}

type Logs struct {
	Name         string   `json:"name"`
	SinceSeconds int64    `json:"since_seconds"`
	Lines        []string `json:"lines"`
	Bytes        int      `json:"bytes"`
	Truncated    bool     `json:"truncated"`
}

type runner func(context.Context, int, ...string) ([]byte, bool, error)

type Service struct {
	restartAllowed map[string]struct{}
	run            runner
}

func NewFromEnvironment() *Service {
	restart := map[string]struct{}{}
	for _, item := range strings.Split(os.Getenv("MCPSHKA_DOCKER_RESTART_CONTAINERS"), ",") {
		item = strings.TrimSpace(item)
		if validContainerName(item) {
			restart[item] = struct{}{}
		}
	}
	return newService(restart, runDocker)
}

func newService(restartAllowed map[string]struct{}, run runner) *Service {
	if restartAllowed == nil {
		restartAllowed = map[string]struct{}{}
	}
	out := make(map[string]struct{}, len(restartAllowed))
	for name := range restartAllowed {
		out[name] = struct{}{}
	}
	return &Service{restartAllowed: out, run: run}
}

func (s *Service) List(ctx context.Context, maxEntries int) (ListResult, error) {
	if maxEntries <= 0 {
		maxEntries = DefaultListEntries
	}
	if maxEntries > MaxListEntries {
		maxEntries = MaxListEntries
	}
	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	raw, outputTruncated, err := s.run(child, MaxCommandBytes,
		"ps", "-a", "--no-trunc", "--format", "{{json .}}",
	)
	if err != nil {
		return ListResult{}, fmt.Errorf("docker ps: %w: %s", err, bounded(raw))
	}
	result := ListResult{Truncated: outputTruncated}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if len(result.Containers) >= maxEntries {
			result.Truncated = true
			break
		}
		var row struct {
			Names  string
			Image  string
			State  string
			Status string
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return ListResult{}, fmt.Errorf("decode docker ps row: %w", err)
		}
		if !validContainerName(row.Names) {
			continue
		}
		result.Containers = append(result.Containers, ContainerSummary{
			Name: row.Names, Image: row.Image, State: row.State, Status: row.Status,
		})
	}
	return result, nil
}

func (s *Service) Status(ctx context.Context, name string) (Status, error) {
	if !validContainerName(name) {
		return Status{}, fmt.Errorf("invalid container name %q", name)
	}
	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	raw, truncated, err := s.run(child, MaxCommandBytes,
		"inspect", "--format", "{{json .State}}", name,
	)
	if err != nil {
		return Status{}, fmt.Errorf("docker inspect %s: %w: %s", name, err, bounded(raw))
	}
	if truncated {
		return Status{}, errors.New("docker inspect state exceeded bounded output")
	}
	var state struct {
		Status     string
		Running    bool
		Restarting bool
		OOMKilled  bool
		Dead       bool
		Pid        int
		ExitCode   int
		Error      string
		StartedAt  string
		FinishedAt string
		Health     *struct {
			Status string
		}
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &state); err != nil {
		return Status{}, fmt.Errorf("decode docker state: %w", err)
	}
	out := Status{
		Name: name, Status: state.Status, Running: state.Running, Restarting: state.Restarting,
		OOMKilled: state.OOMKilled, Dead: state.Dead, PID: state.Pid, ExitCode: state.ExitCode,
		Error: state.Error, StartedAt: state.StartedAt, FinishedAt: state.FinishedAt,
	}
	if state.Health != nil {
		out.HealthStatus = state.Health.Status
	}
	return out, nil
}

func (s *Service) Logs(ctx context.Context, name string, since time.Duration, lines, maxBytes int) (Logs, error) {
	if !validContainerName(name) {
		return Logs{}, fmt.Errorf("invalid container name %q", name)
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
	raw, truncated, err := s.run(child, maxBytes,
		"logs",
		"--since", strconv.FormatInt(int64(since/time.Second), 10)+"s",
		"--tail", strconv.Itoa(lines),
		name,
	)
	if err != nil {
		return Logs{}, fmt.Errorf("docker logs %s: %w: %s", name, err, bounded(raw))
	}
	text := strings.TrimRight(string(raw), "\n")
	var entries []string
	if text != "" {
		entries = strings.Split(text, "\n")
	}
	return Logs{
		Name: name, SinceSeconds: int64(since / time.Second),
		Lines: entries, Bytes: len(raw), Truncated: truncated,
	}, nil
}

func (s *Service) Restart(ctx context.Context, name string) (Status, error) {
	if !validContainerName(name) {
		return Status{}, fmt.Errorf("invalid container name %q", name)
	}
	if _, ok := s.restartAllowed[name]; !ok {
		return Status{}, fmt.Errorf("container %q is not in the restart allowlist", name)
	}
	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	raw, _, err := s.run(child, 4096, "restart", "--time", "10", name)
	if err != nil {
		return Status{}, fmt.Errorf("docker restart %s: %w: %s", name, err, bounded(raw))
	}
	return s.Status(ctx, name)
}

func validContainerName(name string) bool {
	if len(name) < 1 || len(name) > 128 {
		return false
	}
	for i, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			continue
		}
		if i > 0 && (r == '_' || r == '-' || r == '.') {
			continue
		}
		return false
	}
	return true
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

func runDocker(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
	buf := &cappedBuffer{limit: maxBytes}
	cmd := exec.CommandContext(ctx, dockerPath, args...)
	cmd.Stdout = buf
	cmd.Stderr = buf
	err := cmd.Run()
	return append([]byte(nil), buf.buf...), buf.truncated, err
}

func bounded(data []byte) string {
	if len(data) > 2048 {
		data = data[:2048]
	}
	return strings.TrimSpace(string(data))
}
