package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/heavyqueue"
)

// TaskDir holds delegated agent tasks: <id>.prompt written by the MCPshka
// service, <id>.json written by the root task unit.
const TaskDir = "/var/lib/mcpshka/agent-tasks"

var taskID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidTaskID reports a well-formed delegated task id.
func ValidTaskID(id string) bool { return taskID.MatchString(id) }

var taskHeavyQueue = heavyqueue.Host()

// Task is the durable record of one delegated agent session.
type Task struct {
	Queue      *heavyqueue.Status `json:"queue,omitempty"`
	ID         string             `json:"id"`
	Agent      string             `json:"agent"`
	Path       string             `json:"path"`
	State      string             `json:"state"` // QUEUED, running, done, failed, quota
	StartedAt  time.Time          `json:"started_at"`
	FinishedAt time.Time          `json:"finished_at,omitempty"`
	ResetAt    time.Time          `json:"reset_at,omitempty"`
	Tail       string             `json:"tail,omitempty"`
	Error      string             `json:"error,omitempty"`
	NextAction string             `json:"next_action,omitempty"`
}

// MarkInterrupted turns a task the host reboot killed into state
// "interrupted": the record still says running (killed before it could
// write) or failed by a signal shortly before boot.
func MarkInterrupted(t Task, boot time.Time) Task {
	if boot.IsZero() || !t.StartedAt.Before(boot) {
		return t
	}
	killed := (t.State == "running" || t.State == "QUEUED") ||
		(t.State == "failed" && strings.HasPrefix(t.Error, "signal: ") && boot.Sub(t.FinishedAt) < 15*time.Minute)
	if !killed {
		return t
	}
	t.State = "interrupted"
	t.NextAction = "the host rebooted during this task; continue it with agent_task resume_of=" + t.ID + " (same agent and path; prompt optional)"
	return t
}

// ResumePrompt prefixes the interrupted task's prompt so the new session
// picks up the uncommitted work instead of starting over.
func ResumePrompt(prev Task, original, extra string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Это продолжение задачи %s (%s, %s), прерванной перезагрузкой хоста (запуск %s). "+
		"В репозитории может быть незакоммиченная работа прошлого запуска: сначала git status и git diff, затем продолжай с того места, не начинай заново и не откатывай сделанное. "+
		"Lease прошлого запуска мог остаться: project_lease_status покажет владельца; после ребута он освобождается через 20 минут (project_lease_admin_stale_preview).\n\n",
		prev.ID, prev.Agent, prev.Path, prev.StartedAt.Format(time.RFC3339))
	if strings.TrimSpace(extra) != "" {
		b.WriteString("Дополнение к задаче:\n" + extra + "\n\n")
	}
	b.WriteString("Исходная задача:\n")
	b.WriteString(original)
	if b.Len() > 64<<10 {
		return "", errors.New("resumed prompt exceeds 64 KiB")
	}
	return b.String(), nil
}

// ReadPrompt loads the prompt of an earlier task.
func ReadPrompt(id string) (string, error) {
	if !ValidTaskID(id) {
		return "", errors.New("invalid task id")
	}
	raw, err := os.ReadFile(filepath.Join(taskDir, id+".prompt"))
	return string(raw), err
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
	t := Task{ID: id, Agent: agent, Path: path, State: "QUEUED", StartedAt: time.Now().UTC()}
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
	ticket, err := taskHeavyQueue.EnqueueScoped("agent:"+id, path)
	if err != nil {
		return t, err
	}
	defer ticket.Close()
	waitCtx, cancelWait := context.WithCancel(ctx)
	defer cancelWait()
	var statusErr error
	t.State = "QUEUED"
	err = ticket.Wait(waitCtx, func(s heavyqueue.Status) {
		t.Queue = &s
		t.State = s.State
		if s.State == "RUNNING" {
			t.State = "running"
			t.StartedAt = time.Now().UTC()
		}
		if statusErr = saveTask(t); statusErr != nil {
			cancelWait()
		}
	})
	if statusErr != nil {
		return t, statusErr
	}
	if err != nil {
		t.State, t.Error, t.FinishedAt = "failed", err.Error(), time.Now().UTC()
		return t, saveTask(t)
	}
	runCtx, stopRun := context.WithTimeout(ctx, 3*time.Hour)
	defer stopRun()
	tail, rerr := run(runCtx, agent, path, string(prompt), filepath.Join(taskDir, id+".report.md"))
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

// EndedTaskCovering finds the finished task that held a lease on path: the
// lease was taken while the task ran and its heartbeat stopped by the time
// the task ended. A Codex stopped mid-run left the DIAG lease blocked for two
// hours although its unit was gone. Unit liveness is checked by the caller.
// shortcut: task records are service-writable, so this only shortens the wait
// under the owner's Face ID and next to the process evidence; bind leases to
// tasks when agents get their own MCP identity.
func EndedTaskCovering(path string, acquired, last time.Time) (Task, bool) {
	entries, err := os.ReadDir(taskDir)
	if err != nil {
		return Task{}, false
	}
	var found Task
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !ValidTaskID(id) {
			continue
		}
		t, err := ReadTask(id)
		if err != nil || filepath.Clean(t.Path) != path {
			continue
		}
		// A live task on the path may hold it, unless it started after the
		// lease was taken: then it is the successor waiting for this very
		// lease, and blocking on it kept a resumed Codex out (BUG-20261024-91).
		if t.State == "running" {
			if t.StartedAt.After(acquired) {
				continue
			}
			return Task{}, false
		}
		if !t.FinishedAt.IsZero() && !t.StartedAt.After(acquired) && !t.FinishedAt.Before(last) {
			found = t
		}
	}
	return found, found.ID != ""
}
