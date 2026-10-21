package agents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// TaskDir holds delegated agent tasks: <id>.prompt written by the MCPshka
// service, <id>.json written by the root task unit.
const TaskDir = "/var/lib/mcpshka/agent-tasks"

var taskID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidTaskID reports a well-formed delegated task id.
func ValidTaskID(id string) bool { return taskID.MatchString(id) }

// Task is the durable record of one delegated agent session.
type Task struct {
	ID         string    `json:"id"`
	Agent      string    `json:"agent"`
	Path       string    `json:"path"`
	State      string    `json:"state"` // running, done, failed, quota
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	ResetAt    time.Time `json:"reset_at,omitempty"`
	Tail       string    `json:"tail,omitempty"`
	Error      string    `json:"error,omitempty"`
}

var taskDir = TaskDir

func saveTask(t Task) error {
	raw, err := json.MarshalIndent(t, "", " ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(taskDir, t.ID+".json.tmp")
	if err := os.WriteFile(tmp, raw, 0640); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(tmp, 994, 994)
	}
	return os.Rename(tmp, filepath.Join(taskDir, t.ID+".json"))
}

// ReadTask loads one task record.
func ReadTask(id string) (Task, error) {
	var t Task
	if !ValidTaskID(id) {
		return t, errors.New("invalid task id")
	}
	raw, err := os.ReadFile(filepath.Join(taskDir, id+".json"))
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(raw, &t)
}

// RunTask executes a delegated prompt with the requested agent and records
// the outcome; run is Run in production.
func RunTask(ctx context.Context, id, agent, path string, run func(ctx context.Context, agent, dir, prompt, report string) (string, error)) (Task, error) {
	t := Task{ID: id, Agent: agent, Path: path, State: "running", StartedAt: time.Now().UTC()}
	if !ValidTaskID(id) {
		return t, errors.New("invalid task id")
	}
	prompt, err := os.ReadFile(filepath.Join(taskDir, id+".prompt"))
	if err != nil || len(prompt) == 0 || len(prompt) > 64<<10 {
		t.State, t.Error = "failed", "prompt missing or larger than 64 KiB"
		return t, saveTask(t)
	}
	if err := saveTask(t); err != nil {
		return t, err
	}
	tail, rerr := run(ctx, agent, path, string(prompt), filepath.Join(taskDir, id+".report.md"))
	if len(tail) > 8<<10 {
		tail = tail[len(tail)-8<<10:]
	}
	t.Tail, t.FinishedAt, t.State = tail, time.Now().UTC(), "done"
	if q, ok := IsQuota(rerr); ok {
		t.State, t.ResetAt, t.Error = "quota", q.Reset, q.Error()
	} else if rerr != nil {
		t.State, t.Error = "failed", rerr.Error()
	}
	return t, saveTask(t)
}
