package jobs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"remoutka/internal/policy"
)

const (
	DefaultReadLimit = 16 * 1024
	MaxReadLimit     = 64 * 1024
)

type State string

const (
	Running    State = "running"
	Done       State = "done"
	Failed     State = "failed"
	Cancelling State = "cancelling"
	Cancelled  State = "cancelled"
)

type Job struct {
	ID         string    "json:\"id\""
	Command    string    "json:\"command\""
	Args       []string  "json:\"args\""
	Workdir    string    "json:\"workdir\""
	State      State     "json:\"state\""
	PID        int       "json:\"pid\""
	ExitCode   *int      "json:\"exit_code,omitempty\""
	Error      string    "json:\"error,omitempty\""
	StartedAt  time.Time "json:\"started_at\""
	FinishedAt time.Time "json:\"finished_at,omitempty\""

	cmd        *exec.Cmd
	stdoutPath string
	stderrPath string
}

type Snapshot struct {
	ID         string    "json:\"id\""
	Command    string    "json:\"command\""
	Args       []string  "json:\"args\""
	Workdir    string    "json:\"workdir\""
	State      State     "json:\"state\""
	PID        int       "json:\"pid\""
	ExitCode   *int      "json:\"exit_code,omitempty\""
	Error      string    "json:\"error,omitempty\""
	StartedAt  time.Time "json:\"started_at\""
	FinishedAt time.Time "json:\"finished_at,omitempty\""
}

type Output struct {
	JobID      string "json:\"job_id\""
	Stream     string "json:\"stream\""
	Text       string "json:\"text\""
	Cursor     int64  "json:\"cursor\""
	NextCursor int64  "json:\"next_cursor\""
	TotalBytes int64  "json:\"total_bytes\""
	Truncated  bool   "json:\"truncated\""
	State      State  "json:\"state\""
}

type Manager struct {
	mu     sync.RWMutex
	jobs   map[string]*Job
	root   string
	policy *policy.Policy
	seq    uint64
}

func New(root string, p *policy.Policy) (*Manager, error) {
	if p == nil {
		p = policy.Default()
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	return &Manager{jobs: make(map[string]*Job), root: root, policy: p}, nil
}

func (m *Manager) Start(command string, args []string, workdir string) (Snapshot, error) {
	if err := m.policy.CheckCommand(command); err != nil {
		return Snapshot{}, err
	}
	cwd, err := m.policy.CheckWorkdir(workdir)
	if err != nil {
		return Snapshot{}, err
	}

	m.mu.Lock()
	m.seq++
	id := strconv.FormatInt(time.Now().UnixMilli(), 36) + "-" + strconv.FormatUint(m.seq, 36)
	m.mu.Unlock()

	jobDir := filepath.Join(m.root, id)
	if err := os.Mkdir(jobDir, 0700); err != nil {
		return Snapshot{}, err
	}
	stdoutPath := filepath.Join(jobDir, "stdout.log")
	stderrPath := filepath.Join(jobDir, "stderr.log")
	stdout, err := os.OpenFile(stdoutPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return Snapshot{}, err
	}
	stderr, err := os.OpenFile(stderrPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		_ = stdout.Close()
		return Snapshot{}, err
	}

	cmd := exec.Command(command, args...)
	cmd.Dir = cwd
	cmd.Env = policy.MinimalEnv("/root")
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	j := &Job{
		ID: id, Command: command, Args: append([]string(nil), args...), Workdir: cwd,
		State: Running, StartedAt: time.Now().UTC(), cmd: cmd,
		stdoutPath: stdoutPath, stderrPath: stderrPath,
	}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return Snapshot{}, err
	}
	j.PID = cmd.Process.Pid

	m.mu.Lock()
	m.jobs[id] = j
	initial := snapshot(j)
	m.mu.Unlock()

	go m.wait(j, stdout, stderr)
	return initial, nil
}

func (m *Manager) wait(j *Job, stdout, stderr *os.File) {
	err := j.cmd.Wait()
	_ = stdout.Close()
	_ = stderr.Close()

	m.mu.Lock()
	defer m.mu.Unlock()
	j.FinishedAt = time.Now().UTC()
	if j.State == Cancelling {
		j.State = Cancelled
	} else if err == nil {
		j.State = Done
	} else {
		j.State = Failed
		j.Error = err.Error()
	}
	if ps := j.cmd.ProcessState; ps != nil {
		code := ps.ExitCode()
		j.ExitCode = &code
	}
}

func (m *Manager) Get(id string) (Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[id]
	if !ok {
		return Snapshot{}, errors.New("job not found")
	}
	return snapshot(j), nil
}

func (m *Manager) Read(id, stream string, cursor int64, limit int) (Output, error) {
	m.mu.RLock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.RUnlock()
		return Output{}, errors.New("job not found")
	}
	state := j.State
	path := j.stdoutPath
	if stream == "stderr" {
		path = j.stderrPath
	} else if stream != "" && stream != "stdout" {
		m.mu.RUnlock()
		return Output{}, errors.New("stream must be stdout or stderr")
	}
	m.mu.RUnlock()

	if cursor < 0 {
		return Output{}, errors.New("cursor must be >= 0")
	}
	if limit <= 0 {
		limit = DefaultReadLimit
	}
	if limit > MaxReadLimit {
		limit = MaxReadLimit
	}

	f, err := os.Open(path)
	if err != nil {
		return Output{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Output{}, err
	}
	total := info.Size()
	if cursor > total {
		cursor = total
	}
	if _, err := f.Seek(cursor, io.SeekStart); err != nil {
		return Output{}, err
	}
	buf := make([]byte, limit)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return Output{}, err
	}
	next := cursor + int64(n)
	return Output{
		JobID: id, Stream: streamOrDefault(stream), Text: string(buf[:n]),
		Cursor: cursor, NextCursor: next, TotalBytes: total,
		Truncated: next < total, State: state,
	}, nil
}

func (m *Manager) Cancel(id string) (Snapshot, error) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return Snapshot{}, errors.New("job not found")
	}
	if j.State != Running {
		s := snapshot(j)
		m.mu.Unlock()
		return s, nil
	}
	j.State = Cancelling
	pid := j.PID
	m.mu.Unlock()

	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
		return Snapshot{}, fmt.Errorf("SIGTERM: %w", err)
	}
	go func() {
		time.Sleep(time.Second)
		m.mu.RLock()
		still := j.State == Cancelling
		m.mu.RUnlock()
		if still {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}()
	return m.Get(id)
}

func snapshot(j *Job) Snapshot {
	return Snapshot{
		ID: j.ID, Command: j.Command, Args: append([]string(nil), j.Args...),
		Workdir: j.Workdir, State: j.State, PID: j.PID, ExitCode: j.ExitCode,
		Error: j.Error, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
	}
}

func streamOrDefault(s string) string {
	if s == "" {
		return "stdout"
	}
	return s
}
