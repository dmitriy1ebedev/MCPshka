package jobs

import (
	"encoding/json"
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

	"remoutka/internal/audit"
	"remoutka/internal/policy"
)

const (
	DefaultReadLimit = 16 * 1024
	MaxReadLimit     = 64 * 1024
	metadataName     = "metadata.json"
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
	audit  *audit.Logger
	seq    uint64
}

func New(root string, p *policy.Policy) (*Manager, error) {
	return NewWithAudit(root, p, nil)
}

func NewWithAudit(root string, p *policy.Policy, logger *audit.Logger) (*Manager, error) {
	if p == nil {
		p = policy.Default()
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	m := &Manager{
		jobs:   make(map[string]*Job),
		root:   root,
		policy: p,
		audit:  logger,
	}
	if err := m.loadExisting(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) Start(command string, args []string, workdir string) (Snapshot, error) {
	if err := m.policy.CheckCommand(command); err != nil {
		m.log(audit.Event{Type: "job_rejected", Command: command, Args: args, Workdir: workdir, Result: err.Error()})
		return Snapshot{}, err
	}
	cwd, err := m.policy.CheckWorkdir(workdir)
	if err != nil {
		m.log(audit.Event{Type: "job_rejected", Command: command, Args: args, Workdir: workdir, Result: err.Error()})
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

	if err := m.persist(initial); err != nil {
		_ = syscall.Kill(-j.PID, syscall.SIGKILL)
		return Snapshot{}, fmt.Errorf("persist job metadata: %w", err)
	}
	m.log(audit.Event{
		Type: "job_started", JobID: id, Command: command, Args: args,
		Workdir: cwd, Result: string(Running),
	})

	go m.wait(j, stdout, stderr)
	return initial, nil
}

func (m *Manager) wait(j *Job, stdout, stderr *os.File) {
	err := j.cmd.Wait()
	_ = stdout.Close()
	_ = stderr.Close()

	m.mu.Lock()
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
	s := snapshot(j)
	m.mu.Unlock()

	_ = m.persist(s)
	m.log(audit.Event{
		Type: "job_finished", JobID: s.ID, Command: s.Command, Args: s.Args,
		Workdir: s.Workdir, Result: string(s.State),
		Duration: s.FinishedAt.Sub(s.StartedAt).Milliseconds(),
	})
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
	s := snapshot(j)
	m.mu.Unlock()
	_ = m.persist(s)

	m.log(audit.Event{
		Type: "job_cancel_requested", JobID: s.ID, Command: s.Command,
		Args: s.Args, Workdir: s.Workdir, Result: string(Cancelling),
	})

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

func (m *Manager) Reap(retention time.Duration, now time.Time) (int, error) {
	if retention < 0 {
		return 0, errors.New("retention must be >= 0")
	}
	cutoff := now.Add(-retention)
	var doomed []string

	m.mu.RLock()
	for id, j := range m.jobs {
		if (j.State == Done || j.State == Failed || j.State == Cancelled) &&
			!j.FinishedAt.IsZero() && !j.FinishedAt.After(cutoff) {
			doomed = append(doomed, id)
		}
	}
	m.mu.RUnlock()

	removed := 0
	for _, id := range doomed {
		m.mu.Lock()
		j, ok := m.jobs[id]
		if !ok || j.State == Running || j.State == Cancelling {
			m.mu.Unlock()
			continue
		}
		delete(m.jobs, id)
		m.mu.Unlock()

		if err := os.RemoveAll(filepath.Join(m.root, id)); err != nil {
			m.mu.Lock()
			m.jobs[id] = j
			m.mu.Unlock()
			return removed, err
		}
		removed++
		m.log(audit.Event{Type: "job_reaped", JobID: id, Result: "removed"})
	}
	return removed, nil
}

func (m *Manager) StartReaper(interval, retention time.Duration) func() {
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	if retention <= 0 {
		retention = 24 * time.Hour
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				_, _ = m.Reap(retention, now)
			case <-stop:
				return
			}
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

func (m *Manager) loadExisting() error {
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(m.root, entry.Name(), metadataName)
		b, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		var s Snapshot
		if err := json.Unmarshal(b, &s); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		if s.ID == "" || s.ID != entry.Name() {
			return fmt.Errorf("invalid persisted job id in %s", path)
		}
		if s.State == Running || s.State == Cancelling {
			s.State = Failed
			s.Error = "remoutka restarted while job was active"
			s.FinishedAt = time.Now().UTC()
			if err := m.persist(s); err != nil {
				return err
			}
		}
		m.jobs[s.ID] = &Job{
			ID: s.ID, Command: s.Command, Args: append([]string(nil), s.Args...),
			Workdir: s.Workdir, State: s.State, PID: s.PID, ExitCode: s.ExitCode,
			Error: s.Error, StartedAt: s.StartedAt, FinishedAt: s.FinishedAt,
			stdoutPath: filepath.Join(m.root, s.ID, "stdout.log"),
			stderrPath: filepath.Join(m.root, s.ID, "stderr.log"),
		}
	}
	return nil
}

func (m *Manager) persist(s Snapshot) error {
	dir := filepath.Join(m.root, s.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := filepath.Join(dir, metadataName+".tmp")
	final := filepath.Join(dir, metadataName)
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (m *Manager) log(e audit.Event) {
	if m.audit != nil {
		_ = m.audit.Log(e)
	}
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

func (m *Manager) Policy() *policy.Policy {
	return m.policy
}

func (m *Manager) AuditLogger() *audit.Logger {
	return m.audit
}
