package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpshka/internal/failure"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mcpshka/internal/approval"
	"mcpshka/internal/audit"
	"mcpshka/internal/budget"
	"mcpshka/internal/heavyqueue"
	"mcpshka/internal/policy"
	"mcpshka/internal/statestore"
)

const (
	DefaultReadLimit       = 16 * 1024
	MaxReadLimit           = 64 * 1024
	DefaultJobOutputLimit  = int64(32 * 1024 * 1024)
	MaxJobOutputLimit      = int64(64 * 1024 * 1024)
	DefaultJobTimeout      = 30 * time.Minute
	MaxJobTimeout          = 6 * time.Hour
	DefaultMaxConcurrent   = 4
	DefaultMemoryLimit     = int64(1024 * 1024 * 1024)
	MaxMemoryLimit         = int64(2 * 1024 * 1024 * 1024)
	DefaultCPUTimeLimit    = 30 * time.Minute
	MaxCPUTimeLimit        = 6 * time.Hour
	DefaultProcessLimit    = 64
	MaxProcessLimit        = 256
	DefaultCPUQuotaPercent = 200
	MaxCPUQuotaPercent     = 400
	ResourcePollInterval   = 500 * time.Millisecond
	defaultClockTicks      = uint64(100)
	metadataName           = "metadata.json"
)

type State string

const (
	Queued     State = "QUEUED"
	Running    State = "running"
	Done       State = "done"
	Failed     State = "failed"
	Cancelling State = "cancelling"
	Cancelled  State = "cancelled"
	TimedOut   State = "timed_out"
	Unknown    State = "unknown"
)

type StartOptions struct {
	LowPriority        bool   // Internal: project test/build wrappers also run at low priority.
	DisableLowPriority bool   // Internal escape hatch; never exposed by MCP inputs.
	ReservedID         string // Internal managed workflow identity; never supplied by exec_start.
	PrivateTemp        bool   // Internal: temporary files live within the durable job directory.
	OutputLimitBytes   int64
	Timeout            time.Duration
	Env                map[string]string
	MemoryLimitBytes   int64
	CPUTimeLimit       time.Duration
	ProcessLimit       int
	CPUQuotaPercent    int
	ApprovalToken      string
	PlanHash           string
	// HolderToken lets the current interactive lease holder run jobs in its
	// own project; it is checked at admission and never persisted.
	HolderToken string
}

type Job struct {
	Queue               *heavyqueue.Status `json:"queue,omitempty"`
	externalStarting    bool
	External            *ExternalBinding    `json:"external,omitempty"`
	ID                  string              "json:\"id\""
	Command             string              "json:\"command\""
	CommandClass        policy.CommandClass "json:\"command_class\""
	Args                []string            "json:\"args\""
	Workdir             string              "json:\"workdir\""
	State               State               "json:\"state\""
	PID                 int                 "json:\"pid\""
	BootID              string              `json:"boot_id,omitempty"`
	StartTicks          uint64              `json:"start_ticks,omitempty"`
	ResourcesReleased   bool                `json:"resources_released,omitempty"`
	ReconciledAt        time.Time           `json:"reconciled_at,omitempty"`
	ExitCode            *int                "json:\"exit_code,omitempty\""
	Error               string              "json:\"error,omitempty\""
	StartedAt           time.Time           "json:\"started_at\""
	FinishedAt          time.Time           "json:\"finished_at,omitempty\""
	TimeoutSeconds      int64               "json:\"timeout_seconds\""
	OutputLimitBytes    int64               "json:\"output_limit_bytes\""
	OutputStoredBytes   int64               "json:\"output_stored_bytes\""
	OutputDroppedBytes  int64               "json:\"output_dropped_bytes\""
	LastOutputAt        time.Time           "json:\"last_output_at,omitempty\""
	QuietSeconds        int64               "json:\"quiet_seconds\""
	MemoryLimitBytes    int64               "json:\"memory_limit_bytes\""
	CPUTimeLimitSeconds int64               "json:\"cpu_time_limit_seconds\""
	ProcessLimit        int                 "json:\"process_limit\""
	CPUQuotaPercent     int                 "json:\"cpu_quota_percent\""
	ScopeUnit           string              "json:\"scope_unit,omitempty\""
	ResourceViolation   string              "json:\"resource_violation,omitempty\""

	queueDone  chan struct{}
	cmd        *exec.Cmd
	stdoutPath string
	stderrPath string
	quota      *outputQuota
	timedOut   bool
	done       chan struct{}

	// Flexible budget (internal/budget): stall window and progress marks.
	idle       time.Duration
	budgetNote string
	lastActive time.Time // last observed CPU, disk write or output (zero: none yet)
	observed   bool
	lastTicks  uint64
	lastWrite  uint64
}

type Snapshot struct {
	Queue               *heavyqueue.Status  `json:"queue,omitempty"`
	External            *ExternalBinding    `json:"external,omitempty"`
	ID                  string              "json:\"id\""
	Command             string              "json:\"command\""
	CommandClass        policy.CommandClass "json:\"command_class\""
	Args                []string            "json:\"args\""
	Workdir             string              "json:\"workdir\""
	State               State               "json:\"state\""
	PID                 int                 "json:\"pid\""
	BootID              string              `json:"boot_id,omitempty"`
	StartTicks          uint64              `json:"start_ticks,omitempty"`
	ResourcesReleased   bool                `json:"resources_released,omitempty"`
	ReconciledAt        time.Time           `json:"reconciled_at,omitempty"`
	ExitCode            *int                "json:\"exit_code,omitempty\""
	Error               string              "json:\"error,omitempty\""
	StartedAt           time.Time           "json:\"started_at\""
	FinishedAt          time.Time           "json:\"finished_at,omitempty\""
	TimeoutSeconds      int64               "json:\"timeout_seconds\""
	OutputLimitBytes    int64               "json:\"output_limit_bytes\""
	OutputStoredBytes   int64               "json:\"output_stored_bytes\""
	OutputDroppedBytes  int64               "json:\"output_dropped_bytes\""
	LastOutputAt        time.Time           "json:\"last_output_at,omitempty\""
	QuietSeconds        int64               "json:\"quiet_seconds\""
	MemoryLimitBytes    int64               "json:\"memory_limit_bytes\""
	CPUTimeLimitSeconds int64               "json:\"cpu_time_limit_seconds\""
	ProcessLimit        int                 "json:\"process_limit\""
	CPUQuotaPercent     int                 "json:\"cpu_quota_percent\""
	ScopeUnit           string              "json:\"scope_unit,omitempty\""
	ResourceViolation   string              "json:\"resource_violation,omitempty\""
	Process             *ProcessObservation "json:\"process,omitempty\""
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
	heavyQueue          heavyqueue.Queue
	cacheMaintenance    bool
	external            ExternalRuntime
	mu                  sync.RWMutex
	leaseGuard          func(string, string) error
	holderGuard         func(string, string) error
	holderKeepalive     func(string, string) error
	reapReferences      func() (map[string]bool, error)
	jobs                map[string]*Job
	ephemeral           map[string]*ephemeralReceipt
	root                string
	policy              *policy.Policy
	audit               *audit.Logger
	home                string
	seq                 uint64
	starting            int
	reconcileCursor     string
	maxConcurrent       int
	defaultOutputCap    int64
	defaultTimeout      time.Duration
	loadAvg             func() float64 // host load for the flexible budget; tests pin it
	defaultMemoryLimit  int64
	defaultCPUTimeLimit time.Duration
	defaultProcessLimit int
	clockTicksPerSecond uint64
	scopeEnabled        bool
	approvals           *approval.Store
	closing             bool
	database            *statestore.DB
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
	home := filepath.Join(root, ".home")
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	db, err := statestore.Active(filepath.Dir(root))
	if err != nil {
		return nil, err
	}
	m := &Manager{
		database: db,
		// Library managers stay within their own state root (including CI and
		// sandbox fixtures). The daemon explicitly enables the shared host queue.
		heavyQueue:          heavyqueue.Queue{Dir: filepath.Join(root, ".heavy-queue"), Poll: 5 * time.Second, Ready: func() (bool, string) { return true, "" }},
		jobs:                make(map[string]*Job),
		root:                root,
		policy:              p,
		audit:               logger,
		home:                home,
		maxConcurrent:       DefaultMaxConcurrent,
		defaultOutputCap:    DefaultJobOutputLimit,
		defaultTimeout:      DefaultJobTimeout,
		loadAvg:             loadAverage,
		defaultMemoryLimit:  DefaultMemoryLimit,
		defaultCPUTimeLimit: DefaultCPUTimeLimit,
		defaultProcessLimit: DefaultProcessLimit,
		clockTicksPerSecond: defaultClockTicks,
	}
	if err := m.loadExisting(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) Start(command string, args []string, workdir string) (Snapshot, error) {
	return m.StartWithOptions(command, args, workdir, StartOptions{})
}

func (m *Manager) StartWithOptions(command string, args []string, workdir string, opts StartOptions) (outSnapshot Snapshot, launchErr error) {
	mayHaveStarted := false
	defer func() {
		if launchErr != nil && !mayHaveStarted {
			launchErr = rejectBeforeLaunch(launchErr)
		}
	}()
	cwd, err := m.policy.CheckWorkdir(workdir)
	if err != nil {
		m.log(audit.Event{Type: "job_rejected", Command: command, Args: args, Workdir: workdir, Result: err.Error()})
		return Snapshot{}, err
	}
	m.mu.RLock()
	external := m.external
	m.mu.RUnlock()
	matchedExternal := external != nil && external.Match(command, args, cwd)
	decision, err := m.commandDecision(command, args, cwd, matchedExternal)
	approvalID := ""
	if err != nil && decision.Class == policy.ClassDestructive &&
		decision.Reason == "command class is not enabled" &&
		decision.Profile == policy.ProfileOperator &&
		opts.ApprovalToken != "" && m.approvals != nil {
		approved, approvalErr := m.approvals.ValidateWithPlan(opts.ApprovalToken, command, args, cwd, opts.PlanHash)
		if approvalErr == nil {
			approvalID = approved.ID
			decision.Allowed = true
			decision.Reason = "one-time destructive approval"
			err = nil
		} else {
			err = fmt.Errorf("destructive approval rejected: %w", approvalErr)
		}
	}
	if err != nil {
		err = withPolicyHint(err, command)
		m.log(audit.Event{
			Type: "job_rejected", Command: command, Args: args, Workdir: cwd, Result: err.Error(),
			Details: map[string]any{"command_class": decision.Class, "policy_reason": decision.Reason, "role_profile": decision.Profile},
		})
		return Snapshot{}, err
	}
	if err := checkTasksHeadroom(); err != nil {
		m.log(audit.Event{Type: "job_rejected", Command: command, Args: args, Workdir: cwd, Result: err.Error()})
		return Snapshot{}, err
	}
	outputLimit := opts.OutputLimitBytes
	if outputLimit <= 0 {
		outputLimit = m.defaultOutputCap
	}
	if outputLimit > MaxJobOutputLimit {
		outputLimit = MaxJobOutputLimit
	}
	// One flexible rule for every job (internal/budget): history, host load,
	// stall watchdog, extension while progressing, one ceiling.
	plan := m.Budget(command, args, cwd, opts.Timeout)
	timeout := min(plan.Wall, MaxJobTimeout)
	baseTimeout := opts.Timeout
	if baseTimeout <= 0 {
		baseTimeout = m.defaultTimeout
	}
	memoryLimit := opts.MemoryLimitBytes
	if memoryLimit <= 0 {
		memoryLimit = m.defaultMemoryLimit
	}
	if memoryLimit > MaxMemoryLimit {
		memoryLimit = MaxMemoryLimit
	}
	cpuTimeLimit := opts.CPUTimeLimit
	cpuBase := baseTimeout
	if cpuTimeLimit <= 0 {
		// The default CPU budget belongs to the default wall time: an explicit
		// timeout_seconds=7200 kept 1800 CPU-s and could end a CPU-heavy
		// matrix the wall budget allowed (DIAG ACTIVE-06, MCP-122).
		cpuTimeLimit, cpuBase = m.defaultCPUTimeLimit, m.defaultTimeout
	}
	// A budget raised by history or load raises the CPU ceiling with it, or
	// the CPU limit would end the very run the wall budget allows.
	if timeout > cpuBase && cpuBase > 0 {
		cpuTimeLimit = time.Duration(float64(cpuTimeLimit) * float64(timeout) / float64(cpuBase))
	}
	if cpuTimeLimit > MaxCPUTimeLimit {
		cpuTimeLimit = MaxCPUTimeLimit
	}
	processLimit := opts.ProcessLimit
	if processLimit <= 0 {
		processLimit = m.defaultProcessLimit
	}
	if processLimit > MaxProcessLimit {
		processLimit = MaxProcessLimit
	}
	cpuQuotaPercent := opts.CPUQuotaPercent
	if cpuQuotaPercent <= 0 {
		cpuQuotaPercent = DefaultCPUQuotaPercent
	}
	if cpuQuotaPercent > MaxCPUQuotaPercent {
		cpuQuotaPercent = MaxCPUQuotaPercent
	}

	m.ReconcileUnknown(16)
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		err := errors.New("job manager is shutting down")
		m.log(audit.Event{Type: "job_rejected", Command: command, Args: args, Workdir: cwd, Result: err.Error()})
		return Snapshot{}, err
	}
	if m.cacheMaintenance {
		m.mu.Unlock()
		return Snapshot{}, errors.New("Go cache maintenance in progress: retry later")
	}
	active := m.starting
	queued := 0
	for _, j := range m.jobs {
		if j.State == Queued {
			queued++
		}
		if pendingWriter(j) && j.State != Queued {
			active++
		}
	}
	if queued >= 32 && heavyJobPriority(command, args, opts) {
		m.mu.Unlock()
		return Snapshot{}, errors.New("heavy task queue capacity reached: 32")
	}
	if active >= m.maxConcurrent && !heavyJobPriority(command, args, opts) {
		m.mu.Unlock()
		err := fmt.Errorf("concurrent job limit reached: %d", m.maxConcurrent)
		m.log(audit.Event{Type: "job_rejected", Command: command, Args: args, Workdir: cwd, Result: err.Error()})
		return Snapshot{}, err
	}
	if opts.HolderToken != "" {
		if opts.ReservedID != "" || m.holderGuard == nil {
			m.mu.Unlock()
			return Snapshot{}, errors.New("lease holder admission unavailable: HOLD")
		}
		if err := m.holderGuard(cwd, opts.HolderToken); err != nil {
			m.mu.Unlock()
			return Snapshot{}, holderRefusal(cwd, err)
		}
	} else if m.leaseGuard != nil {
		if err := m.leaseGuard(cwd, opts.ReservedID); err != nil {
			m.mu.Unlock()
			return Snapshot{}, err
		}
	}
	if opts.ReservedID != "" && !validReservedID(opts.ReservedID) {
		m.mu.Unlock()
		return Snapshot{}, errors.New("invalid managed job identity")
	}
	if opts.ReservedID != "" && m.database == nil {
		m.mu.Unlock()
		return Snapshot{}, errors.New("managed launch requires SQLite")
	}
	m.starting++
	m.seq++
	id := strconv.FormatInt(time.Now().UnixMilli(), 36) + "-" + strconv.FormatUint(m.seq, 36)
	if opts.ReservedID != "" {
		id = opts.ReservedID
	}
	m.mu.Unlock()

	releaseReservation := func() {
		m.mu.Lock()
		if m.starting > 0 {
			m.starting--
		}
		m.mu.Unlock()
	}

	if matchedExternal {
		opts.OutputLimitBytes = outputLimit
		opts.Timeout = timeout
		opts.MemoryLimitBytes = memoryLimit
		opts.CPUTimeLimit = cpuTimeLimit
		opts.ProcessLimit = processLimit
		opts.CPUQuotaPercent = cpuQuotaPercent
		mayHaveStarted = true
		s, err := m.startExternal(external, id, command, args, cwd, opts)
		if err == nil && opts.HolderToken != "" {
			go m.keepHolderAlive(s.ID, cwd, opts.HolderToken)
		}
		return s, err
	}

	jobDir := filepath.Join(m.root, id)
	if err := os.Mkdir(jobDir, 0700); err != nil {
		releaseReservation()
		return Snapshot{}, err
	}
	stdoutPath := filepath.Join(jobDir, "stdout.log")
	stderrPath := filepath.Join(jobDir, "stderr.log")
	stdout, err := os.OpenFile(stdoutPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		releaseReservation()
		_ = os.RemoveAll(jobDir)
		return Snapshot{}, err
	}
	stderr, err := os.OpenFile(stderrPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		releaseReservation()
		_ = stdout.Close()
		_ = os.RemoveAll(jobDir)
		return Snapshot{}, err
	}

	quota := &outputQuota{limit: outputLimit}
	cmd := exec.Command(command, args...)
	scopeUnit := ""
	if cmd.Err == nil {
		launchCommand, launchArgs := cmd.Path, args
		if heavyJobPriority(command, args, opts) {
			launchCommand, launchArgs = lowPriorityCommand(cmd.Path, args)
		}
		if m.SystemdScopesEnabled() {
			scopeUnit, cmd = buildScopedCommand(id, launchCommand, launchArgs, memoryLimit, cpuQuotaPercent, processLimit)
		} else {
			cmd = exec.Command(launchCommand, launchArgs...)
		}
	}

	cmd, gateReader, gateWriter, err := permitCommand(cmd)
	if err != nil {
		releaseReservation()
		_ = stdout.Close()
		_ = stderr.Close()
		_ = os.RemoveAll(jobDir)
		return Snapshot{}, err
	}
	defer gateReader.Close()
	defer gateWriter.Close()
	var ticket *heavyqueue.Ticket
	handedOff := false
	if heavyJobPriority(command, args, opts) {
		queue := m.heavyQueue
		ready := queue.Ready
		queue.Ready = func() (bool, string) {
			m.mu.RLock()
			active := m.starting
			for _, job := range m.jobs {
				if pendingWriter(job) && job.State != Queued {
					active++
				}
			}
			limit := m.maxConcurrent
			m.mu.RUnlock()
			if active >= limit {
				return false, "concurrent job slots occupied"
			}
			if ready != nil {
				return ready()
			}
			return heavyqueue.HostReady()
		}
		ticket, err = queue.EnqueueScoped("job:"+id, cwd)
		if err != nil {
			releaseReservation()
			stdout.Close()
			stderr.Close()
			os.RemoveAll(jobDir)
			return Snapshot{}, err
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, ticket.File)
		defer func() {
			if !handedOff {
				ticket.Close()
			}
		}()
	}

	cmd.Dir = cwd
	jobEnv := opts.Env
	if opts.PrivateTemp {
		if _, supplied := opts.Env["TMPDIR"]; supplied {
			releaseReservation()
			_ = stdout.Close()
			_ = stderr.Close()
			_ = os.RemoveAll(jobDir)
			return Snapshot{}, errors.New("managed temporary directory cannot be overridden")
		}
		tmpDir := filepath.Join(jobDir, "tmp")
		if err := os.Mkdir(tmpDir, 0700); err != nil {
			releaseReservation()
			_ = stdout.Close()
			_ = stderr.Close()
			_ = os.RemoveAll(jobDir)
			return Snapshot{}, err
		}
		jobEnv = make(map[string]string, len(opts.Env)+1)
		for key, value := range opts.Env {
			jobEnv[key] = value
		}
		jobEnv["TMPDIR"] = tmpDir
	}
	env, err := policy.ExtendEnv(policy.MinimalEnv(m.home), jobEnv)
	if err != nil {
		releaseReservation()
		_ = stdout.Close()
		_ = stderr.Close()
		_ = os.RemoveAll(jobDir)
		return Snapshot{}, err
	}
	cmd.Env = env
	cmd.Stdout = &quotaWriter{dst: stdout, quota: quota}
	cmd.Stderr = &quotaWriter{dst: stderr, quota: quota}

	if approvalID != "" {
		if _, err := m.approvals.ConsumeWithPlan(opts.ApprovalToken, command, args, cwd, opts.PlanHash); err != nil {
			releaseReservation()
			_ = stdout.Close()
			_ = stderr.Close()
			_ = os.RemoveAll(jobDir)
			return Snapshot{}, fmt.Errorf("consume destructive approval: %w", err)
		}
	}

	j := &Job{
		ID: id, Command: command, CommandClass: decision.Class,
		Args: append([]string(nil), args...), Workdir: cwd,
		State: Running, StartedAt: time.Now().UTC(), cmd: cmd,
		stdoutPath: stdoutPath, stderrPath: stderrPath,
		quota: quota, done: make(chan struct{}),
		idle: plan.Idle, budgetNote: plan.String(),
		TimeoutSeconds:      int64(timeout / time.Second),
		OutputLimitBytes:    outputLimit,
		MemoryLimitBytes:    memoryLimit,
		CPUTimeLimitSeconds: int64(cpuTimeLimit / time.Second),
		ProcessLimit:        processLimit,
		CPUQuotaPercent:     cpuQuotaPercent,
		ScopeUnit:           scopeUnit,
	}
	if ticket != nil {
		j.State = Queued
		j.queueDone = make(chan struct{})
		status, _ := ticket.Status()
		j.Queue = &status
	}
	m.mu.Lock()
	if m.closing {
		if m.starting > 0 {
			m.starting--
		}
		m.mu.Unlock()
		_ = stdout.Close()
		_ = stderr.Close()
		_ = os.RemoveAll(jobDir)
		return Snapshot{}, errors.New("job manager is shutting down")
	}
	mayHaveStarted = true
	if err := cmd.Start(); err != nil {
		if m.starting > 0 {
			m.starting--
		}
		m.mu.Unlock()
		_ = stdout.Close()
		_ = stderr.Close()
		_ = os.RemoveAll(jobDir)
		return Snapshot{}, err
	}
	j.PID = cmd.Process.Pid
	j.BootID, j.StartTicks, err = processIdentity(j.PID)
	if m.starting > 0 {
		m.starting--
	}
	m.jobs[id] = j
	initial := snapshot(j)
	m.mu.Unlock()

	if err == nil {
		err = m.persist(initial)
	}
	if err == nil && opts.ReservedID != "" {
		err = m.persistLaunch(initial)
	}
	if err == nil && ticket == nil {
		_, err = gateWriter.Write([]byte{'1'})
	}
	if err != nil {
		if j.ScopeUnit != "" {
			terminateScope(j.ScopeUnit, syscall.SIGKILL)
		}
		_ = syscall.Kill(-j.PID, syscall.SIGKILL)
		_ = cmd.Wait()
		if j.queueDone != nil {
			close(j.queueDone)
		}
		_ = stdout.Close()
		_ = stderr.Close()
		m.mu.Lock()
		delete(m.jobs, id)
		m.mu.Unlock()
		_ = os.RemoveAll(jobDir)
		return Snapshot{}, fmt.Errorf("persist job metadata: %w", err)
	}
	m.log(audit.Event{
		Type: "job_started", JobID: id, Command: command, Args: args,
		Workdir: cwd, Result: string(initial.State),
		Details: map[string]any{
			"command_class":          decision.Class,
			"timeout_seconds":        timeout / time.Second,
			"budget":                 plan.String(),
			"output_limit_bytes":     outputLimit,
			"memory_limit_bytes":     memoryLimit,
			"cpu_time_limit_seconds": cpuTimeLimit / time.Second,
			"process_limit":          processLimit,
			"cpu_quota_percent":      cpuQuotaPercent,
			"scope_unit":             scopeUnit,
			"approval_id":            approvalID,
		},
	})

	if opts.HolderToken != "" {
		go m.keepHolderAlive(id, cwd, opts.HolderToken)
	}
	if ticket == nil {
		go m.watchTimeout(j, timeout)
		go m.watchResources(j)
	} else {
		dup, e := syscall.Dup(int(gateWriter.Fd()))
		if e != nil {
			close(j.queueDone)
			syscall.Kill(-j.PID, syscall.SIGKILL)
		} else {
			syscall.CloseOnExec(dup)
			handedOff = true
			go m.admitHeavyJob(j, ticket, os.NewFile(uintptr(dup), "queued-permit"), timeout)
		}
	}
	go m.wait(j, stdout, stderr)
	return initial, nil
}

// Budget is the flexible budget a start of this command would get; callers
// show its explanation (budget.Decision.String) to the AI.
func (m *Manager) Budget(command string, args []string, workdir string, requested time.Duration) budget.Decision {
	return budget.Decide(budget.Input{Requested: requested, Default: m.defaultTimeout, History: m.successDurations(command, args, workdir), Load: m.load(), CPUs: runtime.NumCPU()})
}

// progressWindow is how recent progress must be for a job at its budget to be
// extended instead of ended.
const progressWindow = 5 * time.Minute

func (m *Manager) watchTimeout(j *Job, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		timer := time.NewTimer(time.Until(deadline))
		select {
		case <-j.done:
			timer.Stop()
			return
		case <-timer.C:
		}

		m.mu.Lock()
		if j.State != Running && j.State != Queued {
			m.mu.Unlock()
			return
		}
		now := time.Now()
		if add := budget.Extension(j.StartedAt, deadline, now); add > 0 && !j.lastActive.IsZero() && now.Sub(j.lastActive) < progressWindow {
			deadline = now.Add(add)
			j.TimeoutSeconds = int64(deadline.Sub(j.StartedAt) / time.Second)
			if j.CPUTimeLimitSeconds > 0 && j.CPUQuotaPercent > 0 {
				j.CPUTimeLimitSeconds = min(j.CPUTimeLimitSeconds+int64(add/time.Second)*int64(j.CPUQuotaPercent)/100, int64(MaxCPUTimeLimit/time.Second))
			}
			s := snapshot(j)
			m.mu.Unlock()
			_ = m.persist(s)
			m.log(audit.Event{
				Type: "job_extended", JobID: s.ID, Command: s.Command, Args: s.Args, Workdir: s.Workdir,
				Result: "extended", Details: map[string]any{"added_seconds": int64(add / time.Second), "timeout_seconds": s.TimeoutSeconds},
			})
			continue
		}
		j.timedOut = true
		j.State = Cancelling
		s := snapshot(j)
		pid := j.PID
		scopeUnit := j.ScopeUnit
		m.mu.Unlock()

		_ = m.persist(s)
		m.log(audit.Event{
			Type: "job_timeout", JobID: s.ID, Command: s.Command, Args: s.Args,
			Workdir: s.Workdir, Result: "termination_requested",
		})
		m.terminateJob(pid, scopeUnit, j.done)
		return
	}
}

// noteProgress records CPU, disk writes or output as progress and reports a
// stall when none was seen for the job's stall window.
func (m *Manager) noteProgress(j *Job, obs ProcessObservation, now time.Time) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j.observed && (obs.CPUTicks > j.lastTicks || obs.WriteBytes > j.lastWrite) {
		j.lastActive = now
	}
	j.observed = true
	j.lastTicks, j.lastWrite = max(j.lastTicks, obs.CPUTicks), max(j.lastWrite, obs.WriteBytes)
	out := j.LastOutputAt
	if j.quota != nil {
		out = j.quota.lastActivity()
	}
	if out.After(j.lastActive) {
		j.lastActive = out
	}
	quietFrom := j.StartedAt
	if j.lastActive.After(quietFrom) {
		quietFrom = j.lastActive
	}
	if j.idle > 0 && j.State == Running && !quietFrom.IsZero() && now.Sub(quietFrom) > j.idle {
		return fmt.Sprintf("stalled: no output, CPU or disk writes for %s (stall window of the flexible budget)", j.idle.Round(time.Second))
	}
	return ""
}

func (m *Manager) load() float64 {
	if m.loadAvg == nil {
		return 0
	}
	return m.loadAvg()
}

func loadAverage() float64 {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(raw))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// successDurations are the wall times of recent successful runs of the same
// command, arguments and workdir, oldest first.
func (m *Manager) successDurations(command string, args []string, workdir string) []time.Duration {
	m.mu.RLock()
	defer m.mu.RUnlock()
	type run struct {
		at time.Time
		d  time.Duration
	}
	var runs []run
	for _, j := range m.jobs {
		if j.State != Done || j.FinishedAt.IsZero() || j.StartedAt.IsZero() || j.Command != command || j.Workdir != workdir || strings.Join(j.Args, "\x00") != strings.Join(args, "\x00") {
			continue
		}
		runs = append(runs, run{j.FinishedAt, j.FinishedAt.Sub(j.StartedAt)})
	}
	sort.Slice(runs, func(a, b int) bool { return runs[a].at.Before(runs[b].at) })
	out := make([]time.Duration, 0, len(runs))
	for _, r := range runs {
		out = append(out, r.d)
	}
	return out
}

func (m *Manager) watchResources(j *Job) {
	ticker := time.NewTicker(ResourcePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-j.done:
			return
		case <-ticker.C:
		}

		obs := m.observeJob(j)
		if !obs.Alive {
			continue
		}
		m.mu.RLock()
		violation := resourceViolation(j, obs, m.clockTicksPerSecond)
		m.mu.RUnlock()
		if stall := m.noteProgress(j, obs, time.Now()); violation == "" {
			violation = stall
		}
		if violation == "" {
			continue
		}

		m.mu.Lock()
		if j.State != Running && j.State != Queued {
			m.mu.Unlock()
			return
		}
		j.ResourceViolation = violation
		j.State = Cancelling
		s := snapshot(j)
		pid := j.PID
		scopeUnit := j.ScopeUnit
		m.mu.Unlock()

		_ = m.persist(s)
		m.log(audit.Event{
			Type: "job_resource_limit", JobID: s.ID, Command: s.Command, Args: s.Args,
			Workdir: s.Workdir, Result: "termination_requested",
			Details: map[string]any{"violation": violation},
		})
		m.terminateJob(pid, scopeUnit, j.done)
		return
	}
}

func (m *Manager) observeJob(j *Job) ProcessObservation {
	if j.ScopeUnit != "" {
		if obs := observeScope(j.ScopeUnit); obs.Alive {
			return obs
		}
	}
	return observeProcessGroup(j.PID)
}

func resourceViolation(j *Job, obs ProcessObservation, clockTicksPerSecond uint64) string {
	switch {
	case j.MemoryLimitBytes > 0 && obs.RSSBytes > uint64(j.MemoryLimitBytes):
		return fmt.Sprintf("memory rss %d > %d bytes", obs.RSSBytes, j.MemoryLimitBytes)
	case j.ProcessLimit > 0 && obs.ProcessCount > j.ProcessLimit:
		return fmt.Sprintf("process count %d > %d", obs.ProcessCount, j.ProcessLimit)
	case j.CPUTimeLimitSeconds > 0 && clockTicksPerSecond > 0 &&
		obs.CPUTicks > uint64(j.CPUTimeLimitSeconds)*clockTicksPerSecond:
		return fmt.Sprintf("cpu time ticks %d > %d", obs.CPUTicks, uint64(j.CPUTimeLimitSeconds)*clockTicksPerSecond)
	default:
		return ""
	}
}

func (m *Manager) wait(j *Job, stdout, stderr *os.File) {
	err := j.cmd.Wait()
	_ = stdout.Close()
	_ = stderr.Close()

	m.mu.Lock()
	j.FinishedAt = time.Now().UTC()
	switch {
	case j.timedOut:
		j.State = TimedOut
		if err != nil {
			j.Error = "job exceeded wall-clock timeout"
		}
	case j.ResourceViolation != "":
		j.State = Failed
		j.Error = "job exceeded resource limit: " + j.ResourceViolation
	case j.State == Cancelling:
		j.State = Cancelled
	case err == nil:
		j.State = Done
	case strings.HasPrefix(j.Error, "heavy queue admission: "):
		// The queue killed the gate; its reason must survive the exit status,
		// or a refused admission reads as a bare "signal: killed".
		j.State = Failed
	default:
		j.State = Failed
		j.Error = err.Error()
	}
	if ps := j.cmd.ProcessState; ps != nil {
		code := ps.ExitCode()
		j.ExitCode = &code
	}
	s := snapshot(j)
	_ = m.persist(s)
	close(j.done)
	m.mu.Unlock()

	m.log(audit.Event{
		Type: "job_finished", JobID: s.ID, Command: s.Command, Args: s.Args,
		Workdir: s.Workdir, Result: string(s.State),
		Duration: s.FinishedAt.Sub(s.StartedAt).Milliseconds(),
		Details: map[string]any{
			"output_stored_bytes":  s.OutputStoredBytes,
			"output_dropped_bytes": s.OutputDroppedBytes,
		},
	})
}

func (m *Manager) Get(id string) (Snapshot, error) {
	m.mu.Lock()
	if j := m.jobs[id]; j != nil && j.External != nil {
		s, e := m.observeExternal(j, false)
		m.mu.Unlock()
		return s, e
	}
	m.mu.Unlock()
	m.mu.RLock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.RUnlock()
		return Snapshot{}, errors.New("job not found")
	}
	s := snapshot(j)
	pid := j.PID
	scopeUnit := j.ScopeUnit
	state := j.State
	m.mu.RUnlock()

	if pid > 0 && (state == Running || state == Cancelling) {
		var obs ProcessObservation
		if scopeUnit != "" {
			obs = observeScope(scopeUnit)
			if !obs.Alive {
				obs = observeProcessGroup(pid)
			}
		} else {
			obs = observeProcessGroup(pid)
		}
		s.Process = &obs
	}
	return s, nil
}

func (m *Manager) Read(id, stream string, cursor int64, limit int) (Output, error) {
	m.mu.Lock()
	if j := m.jobs[id]; j != nil && j.External != nil {
		if _, err := m.observeExternal(j, false); err != nil {
			m.mu.Unlock()
			return Output{}, err
		}
	}
	m.mu.Unlock()
	m.mu.RLock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.RUnlock()
		return Output{}, errors.New("job not found")
	}
	state := j.State
	ephemeralView := j.Command == "mcpshka-knowledge-view"
	path := j.stdoutPath
	if stream == "stderr" {
		path = j.stderrPath
	} else if stream != "" && stream != "stdout" {
		m.mu.RUnlock()
		return Output{}, errors.New("stream must be stdout or stderr")
	}
	m.mu.RUnlock()
	if ephemeralView {
		return m.readEphemeral(id, stream, cursor, limit, state)
	}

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
	if j.External != nil {
		s, e := m.observeExternal(j, true)
		m.mu.Unlock()
		return s, e
	}
	if j.State == Unknown {
		m.mu.Unlock()
		return Snapshot{}, errors.New("job ownership is unknown: reconcile before cancellation")
	}
	if j.State != Running && j.State != Queued {
		s := snapshot(j)
		m.mu.Unlock()
		return s, nil
	}
	j.State = Cancelling
	pid := j.PID
	scopeUnit := j.ScopeUnit
	done := j.done
	s := snapshot(j)
	m.mu.Unlock()
	_ = m.persist(s)

	m.log(audit.Event{
		Type: "job_cancel_requested", JobID: s.ID, Command: s.Command,
		Args: s.Args, Workdir: s.Workdir, Result: string(Cancelling),
	})
	m.terminateJob(pid, scopeUnit, done)
	return m.Get(id)
}

func (m *Manager) terminateJob(pid int, scopeUnit string, _ <-chan struct{}) {
	if scopeUnit != "" {
		terminateScope(scopeUnit, syscall.SIGTERM)
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	go func() {
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		<-timer.C
		// The process-group leader may exit before its descendants. j.done tracks
		// cmd.Wait() for that leader, so it is not evidence that the whole group
		// is gone. Always perform an idempotent hard cleanup after the grace
		// period; ESRCH is harmless when the group already exited.
		if scopeUnit != "" {
			terminateScope(scopeUnit, syscall.SIGKILL)
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}()
}

func (m *Manager) Reap(retention time.Duration, now time.Time) (int, error) {
	if retention < 0 {
		return 0, errors.New("retention must be >= 0")
	}
	cutoff := now.Add(-retention)
	var doomed []string

	m.mu.RLock()
	for id, j := range m.jobs {
		if isTerminal(j.State) && j.Error != "mcpshka restarted while job was active" && !j.FinishedAt.IsZero() && !j.FinishedAt.After(cutoff) {
			doomed = append(doomed, id)
		}
	}
	m.mu.RUnlock()

	referenced := m.reapReferencedJobs(doomed)
	removed := 0
	for _, id := range doomed {
		m.mu.Lock()
		j, ok := m.jobs[id]
		if !ok || !isTerminal(j.State) || (j.External != nil && !j.ResourcesReleased) {
			m.mu.Unlock()
			continue
		}
		if m.leaseGuard != nil && m.leaseGuard(j.Workdir, "") != nil && !vanishedUnreferenced(j, referenced) {
			m.mu.Unlock()
			continue
		}
		if j.External != nil {
			if _, err := m.observeExternal(j, false); err != nil || !isTerminal(j.State) || !j.ResourcesReleased {
				m.mu.Unlock()
				continue
			}
		}
		// Wait proves only leader exit. Keep receipts and private temporary
		// files until the bound process group and scope are proven gone.
		if j.PID > 0 || j.ScopeUnit != "" {
			gone, err := unknownGroupGone(j)
			if err != nil || !gone {
				m.mu.Unlock()
				continue
			}
		}
		delete(m.jobs, id)
		m.mu.Unlock()

		var deleted []byte
		key := "jobs/" + id + "/" + metadataName
		restoreMemory := func() { m.mu.Lock(); m.jobs[id] = j; m.mu.Unlock() }
		if m.database != nil {
			data, err := m.database.Get(key)
			if err != nil {
				restoreMemory()
				return removed, err
			}
			if ok, err := m.database.Delete(key, data); err != nil || !ok {
				restoreMemory()
				return removed, errors.New("job metadata changed during reap")
			}
			deleted = data
		}
		if err := os.RemoveAll(filepath.Join(m.root, id)); err != nil {
			restoreMemory()
			if m.database != nil {
				if restoreErr := m.database.Put(key, deleted); restoreErr != nil {
					return removed, errors.New("job cleanup failed; durable recovery required")
				}
			}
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
				m.ReconcileUnknown(16)
				_, _ = m.Reap(retention, now)
				_ = m.maintainGoCache(context.Background())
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
	var names []string
	scanned := map[string][]byte{}
	if m.database != nil {
		err := m.database.Scan("jobs/", func(key string, payload []byte) error {
			if !strings.HasSuffix(key, "/"+metadataName) {
				return errors.New("unexpected job state key")
			}
			name := strings.TrimSuffix(strings.TrimPrefix(key, "jobs/"), "/"+metadataName)
			if name == "" || strings.Contains(name, "/") {
				return errors.New("invalid persisted job path")
			}
			names = append(names, name)
			scanned[name] = payload
			return nil
		})
		if err != nil {
			return err
		}
	} else {
		entries, err := os.ReadDir(m.root)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				names = append(names, entry.Name())
			}
		}
	}
	for _, name := range names {
		path := filepath.Join(m.root, name, metadataName)
		var b []byte
		var err error
		if m.database != nil {
			b = scanned[name]
		} else {
			b, err = os.ReadFile(path)
		}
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
		if s.ID == "" || s.ID != name {
			return fmt.Errorf("invalid persisted job id in %s", path)
		}
		if s.State == Running || s.State == Queued || s.State == Cancelling {
			s.State = Unknown
			s.Error = "mcpshka restarted while job was active: outcome and process ownership require reconciliation"
			s.FinishedAt = time.Time{}
			if err := m.persist(s); err != nil {
				return err
			}
		}
		if s.CommandClass == "" {
			s.CommandClass = m.policy.ClassifyCommand(s.Command, s.Args)
		}
		m.jobs[s.ID] = &Job{
			External: s.External, ID: s.ID, Command: s.Command, CommandClass: s.CommandClass,
			Args:    append([]string(nil), s.Args...),
			Workdir: s.Workdir, State: s.State, PID: s.PID, ExitCode: s.ExitCode,
			BootID: s.BootID, StartTicks: s.StartTicks, ResourcesReleased: s.ResourcesReleased, ReconciledAt: s.ReconciledAt,
			Error: s.Error, StartedAt: s.StartedAt, FinishedAt: s.FinishedAt,
			TimeoutSeconds: s.TimeoutSeconds, OutputLimitBytes: s.OutputLimitBytes,
			OutputStoredBytes: s.OutputStoredBytes, OutputDroppedBytes: s.OutputDroppedBytes,
			LastOutputAt: s.LastOutputAt, QuietSeconds: s.QuietSeconds,
			MemoryLimitBytes: s.MemoryLimitBytes, CPUTimeLimitSeconds: s.CPUTimeLimitSeconds,
			ProcessLimit: s.ProcessLimit, CPUQuotaPercent: s.CPUQuotaPercent,
			ScopeUnit: s.ScopeUnit, ResourceViolation: s.ResourceViolation,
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
	if m.database != nil {
		return m.database.Put("jobs/"+s.ID+"/"+metadataName, b)
	}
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
	stored := j.OutputStoredBytes
	dropped := j.OutputDroppedBytes
	lastOutputAt := j.LastOutputAt
	if j.quota != nil {
		stored, dropped = j.quota.stats()
		lastOutputAt = j.quota.lastActivity()
	}
	quietFrom := j.StartedAt
	if !lastOutputAt.IsZero() {
		quietFrom = lastOutputAt
	}
	quietUntil := time.Now().UTC()
	if !j.FinishedAt.IsZero() {
		quietUntil = j.FinishedAt
	}
	quietSeconds := int64(0)
	if !quietFrom.IsZero() && quietUntil.After(quietFrom) {
		quietSeconds = int64(quietUntil.Sub(quietFrom) / time.Second)
	}
	return Snapshot{
		Queue: cloneQueue(j.Queue), External: cloneExternal(j.External), ID: j.ID, Command: j.Command, CommandClass: j.CommandClass,
		Args:    append([]string(nil), j.Args...),
		Workdir: j.Workdir, State: j.State, PID: j.PID, ExitCode: j.ExitCode,
		BootID: j.BootID, StartTicks: j.StartTicks, ResourcesReleased: j.ResourcesReleased, ReconciledAt: j.ReconciledAt,
		Error: j.Error, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
		TimeoutSeconds: j.TimeoutSeconds, OutputLimitBytes: j.OutputLimitBytes,
		OutputStoredBytes: stored, OutputDroppedBytes: dropped,
		LastOutputAt: lastOutputAt, QuietSeconds: quietSeconds,
		MemoryLimitBytes: j.MemoryLimitBytes, CPUTimeLimitSeconds: j.CPUTimeLimitSeconds,
		ProcessLimit: j.ProcessLimit, CPUQuotaPercent: j.CPUQuotaPercent,
		ScopeUnit: j.ScopeUnit, ResourceViolation: j.ResourceViolation,
	}
}

func streamOrDefault(s string) string {
	if s == "" {
		return "stdout"
	}
	return s
}

func isTerminal(s State) bool {
	return s == Done || s == Failed || s == Cancelled || s == TimedOut
}

func (m *Manager) Policy() *policy.Policy {
	return m.policy
}

func (m *Manager) AuditLogger() *audit.Logger {
	return m.audit
}

func (m *Manager) StateDir() string {
	return m.root
}

func (m *Manager) SetApprovalStore(store *approval.Store) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.approvals = store
}

func (m *Manager) ApprovalStore() *approval.Store {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.approvals
}

type outputQuota struct {
	mu           sync.Mutex
	limit        int64
	stored       int64
	dropped      int64
	lastOutputAt time.Time
}

func (q *outputQuota) stats() (int64, int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stored, q.dropped
}

func (q *outputQuota) lastActivity() time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastOutputAt
}

type quotaWriter struct {
	dst   io.Writer
	quota *outputQuota
}

func (w *quotaWriter) Write(p []byte) (int, error) {
	w.quota.mu.Lock()
	defer w.quota.mu.Unlock()
	w.quota.lastOutputAt = time.Now().UTC()

	remaining := w.quota.limit - w.quota.stored
	keep := len(p)
	if remaining <= 0 {
		keep = 0
	} else if int64(keep) > remaining {
		keep = int(remaining)
	}

	if keep > 0 {
		n, err := w.dst.Write(p[:keep])
		w.quota.stored += int64(n)
		if err != nil {
			return n, err
		}
		if n != keep {
			return n, io.ErrShortWrite
		}
	}
	if keep < len(p) {
		w.quota.dropped += int64(len(p) - keep)
	}
	return len(p), nil
}

type shutdownTarget struct {
	id        string
	pid       int
	scopeUnit string
	done      <-chan struct{}
}

func (m *Manager) Close(grace time.Duration) (result error) {
	if grace <= 0 {
		grace = 5 * time.Second
	}
	defer func() { result = errors.Join(result, m.drainHeavyRunners(grace+2*time.Second)) }()

	m.mu.Lock()
	m.closing = true
	for id, v := range m.ephemeral {
		wipeReceipt(v)
		delete(m.ephemeral, id)
	}
	targets := make([]shutdownTarget, 0)
	snapshots := make([]Snapshot, 0)
	for _, j := range m.jobs {
		if j.External != nil {
			if !isTerminal(j.State) {
				j.State = Unknown
				j.Error = "external runtime detached during shutdown"
				snapshots = append(snapshots, snapshot(j))
			}
			continue
		}
		if j.State != Running && j.State != Queued && j.State != Cancelling {
			continue
		}
		if j.State == Running || j.State == Queued {
			j.State = Cancelling
		}
		if j.Error == "" {
			j.Error = "mcpshka shutting down"
		}
		targets = append(targets, shutdownTarget{id: j.ID, pid: j.PID, scopeUnit: j.ScopeUnit, done: j.done})
		snapshots = append(snapshots, snapshot(j))
	}
	m.mu.Unlock()

	for _, s := range snapshots {
		_ = m.persist(s)
		m.log(audit.Event{
			Type: "job_shutdown_cancel", JobID: s.ID, Command: s.Command, Args: s.Args,
			Workdir: s.Workdir, Result: "termination_requested",
			Details: map[string]any{"command_class": s.CommandClass},
		})
	}
	for _, target := range targets {
		if target.scopeUnit != "" {
			terminateScope(target.scopeUnit, syscall.SIGTERM)
		}
		if target.pid > 0 {
			if err := syscall.Kill(-target.pid, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
				m.log(audit.Event{
					Type: "job_shutdown_signal_error", JobID: target.id,
					Result: err.Error(),
				})
			}
		}
	}

	deadline := time.Now().Add(grace)
	for _, target := range targets {
		if doneClosed(target.done) {
			continue
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		timer := time.NewTimer(remaining)
		select {
		case <-target.done:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}

	var stuck []shutdownTarget
	for _, target := range targets {
		if !doneClosed(target.done) {
			stuck = append(stuck, target)
			if target.scopeUnit != "" {
				terminateScope(target.scopeUnit, syscall.SIGKILL)
			}
			if target.pid > 0 {
				_ = syscall.Kill(-target.pid, syscall.SIGKILL)
			}
		}
	}
	if len(stuck) == 0 {
		return nil
	}

	killDeadline := time.Now().Add(2 * time.Second)
	for _, target := range stuck {
		if doneClosed(target.done) {
			continue
		}
		remaining := time.Until(killDeadline)
		if remaining <= 0 {
			break
		}
		timer := time.NewTimer(remaining)
		select {
		case <-target.done:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}

	var remaining []string
	for _, target := range stuck {
		if !doneClosed(target.done) {
			remaining = append(remaining, target.id)
		}
	}
	if len(remaining) > 0 {
		return fmt.Errorf("jobs did not stop during shutdown: %s", strings.Join(remaining, ","))
	}
	return nil
}

func doneClosed(done <-chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (m *Manager) Database() *statestore.DB { return m.database }

// ProjectActivity exposes bounded, sanitized reconciliation evidence. A live
// job is evidence against recovery; an empty list never proves owner death.
type ProjectActivity struct {
	Count        int           `json:"count"`
	UnknownCount int           `json:"unknown_count"`
	Truncated    bool          `json:"truncated"`
	Jobs         []JobActivity `json:"jobs"`
}
type JobActivity struct {
	ID            string `json:"id"`
	State         State  `json:"state"`
	PID           int    `json:"pid"`
	CurrentWaiter bool   `json:"current_waiter"`
}

func (m *Manager) ProjectActivity(root string, limit int) ProjectActivity {
	m.ReconcileUnknown(16)
	return m.ProjectActivityReadOnly(root, limit)
}

// ProjectActivityReadOnly observes registry state without process probes or reconciliation.
func (m *Manager) ProjectActivityReadOnly(root string, limit int) ProjectActivity {
	root = filepath.Clean(root)
	if limit < 1 || limit > 64 {
		limit = 16
	}
	out := ProjectActivity{Jobs: []JobActivity{}}
	m.mu.RLock()
	for _, j := range m.jobs {
		work := filepath.Clean(j.Workdir)
		if work != root && !strings.HasPrefix(work, strings.TrimRight(root, string(os.PathSeparator))+string(os.PathSeparator)) {
			continue
		}
		state := j.State
		if (j.External != nil && !j.ResourcesReleased && isTerminal(state)) || (state == Failed && j.Error == "mcpshka restarted while job was active") {
			state = Unknown
		}
		if state != Running && state != Queued && state != Cancelling && state != Unknown {
			continue
		}
		out.Count++
		if state == Unknown {
			out.UnknownCount++
		}
		out.Jobs = append(out.Jobs, JobActivity{ID: j.ID, State: state, PID: j.PID, CurrentWaiter: j.cmd != nil})
	}
	m.mu.RUnlock()
	sort.Slice(out.Jobs, func(i, j int) bool { return out.Jobs[i].ID < out.Jobs[j].ID })
	if len(out.Jobs) > limit {
		out.Jobs = out.Jobs[:limit]
		out.Truncated = true
	}
	return out
}

// StoreReceipt persists a bounded control-plane response without consuming a
// process slot. A receipt completing does not mean the detached operation did.
func (m *Manager) StoreReceipt(command string, args []string, workdir, output string) (Snapshot, error) {
	cwd, err := m.policy.CheckWorkdir(workdir)
	if err != nil {
		return Snapshot{}, err
	}
	if len(output) > MaxReadLimit {
		return Snapshot{}, errors.New("receipt output exceeds cap")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return Snapshot{}, errors.New("job manager is shutting down")
	}
	m.seq++
	id := strconv.FormatInt(time.Now().UnixMilli(), 36) + "-" + strconv.FormatUint(m.seq, 36)
	dir := filepath.Join(m.root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return Snapshot{}, err
	}
	stdout, stderr := filepath.Join(dir, "stdout.log"), filepath.Join(dir, "stderr.log")
	if err := os.WriteFile(stdout, []byte(output), 0600); err != nil {
		_ = os.RemoveAll(dir)
		return Snapshot{}, err
	}
	if err := os.WriteFile(stderr, nil, 0600); err != nil {
		_ = os.RemoveAll(dir)
		return Snapshot{}, err
	}
	now := time.Now().UTC()
	j := &Job{ID: id, Command: command, CommandClass: policy.ClassReadOnly, Args: append([]string(nil), args...),
		Workdir: cwd, State: Done, StartedAt: now, FinishedAt: now, OutputLimitBytes: MaxReadLimit,
		OutputStoredBytes: int64(len(output)), stdoutPath: stdout, stderrPath: stderr}
	s := snapshot(j)
	if err := m.persist(s); err != nil {
		_ = os.RemoveAll(dir)
		return Snapshot{}, err
	}
	m.jobs[id] = j
	return s, nil
}

func (m *Manager) Reconcile(id string) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return Snapshot{}, errors.New("job not found")
	}
	if j.External != nil {
		return m.observeExternal(j, false)
	}
	if j.State != Unknown {
		return Snapshot{}, errors.New("only unknown jobs can be reconciled")
	}
	if j.ResourcesReleased {
		return snapshot(j), nil
	}
	gone, err := unknownGroupGone(j)
	if err != nil || !gone {
		return Snapshot{}, err
	}
	before := j.ReconciledAt
	j.ResourcesReleased = true
	j.ReconciledAt = time.Now().UTC()
	s := snapshot(j)
	if err := m.persist(s); err != nil {
		j.ResourcesReleased = false
		j.ReconciledAt = before
		return Snapshot{}, err
	}
	return s, nil
}

// RegistrySummary has no commands, arguments, environment or holder secrets.
func (m *Manager) RegistrySummary(limit int) ProjectActivity {
	return m.ProjectActivity(string(os.PathSeparator), limit)
}

func (m *Manager) ReconcileUnknown(limit int) {
	if limit < 1 || limit > 64 {
		limit = 16
	}
	m.mu.Lock()
	// Rotate a bounded page through all UNKNOWN entries. A persistent HOLD
	// must not starve later entries during periodic reconciliation.
	ids := make([]string, 0)
	for id, j := range m.jobs {
		if (j.State == Unknown && !j.ResourcesReleased) || (j.External != nil && !isTerminal(j.State)) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	start := sort.SearchStrings(ids, m.reconcileCursor)
	if start < len(ids) && ids[start] == m.reconcileCursor {
		start++
	}
	if start >= len(ids) {
		start = 0
	}
	selected := make([]string, 0, limit)
	for i := 0; i < len(ids) && i < limit; i++ {
		selected = append(selected, ids[(start+i)%len(ids)])
	}
	if len(selected) > 0 {
		m.reconcileCursor = selected[len(selected)-1]
	}
	m.mu.Unlock()
	for _, id := range selected {
		_, _ = m.Reconcile(id)
	}
}

// projectRunners are interpreters and build tools exec_start refuses as
// privileged while the sealed project_test/project_build profile runs them
// (27.10: "node ... not allowed" read as a dead end).
var projectRunners = map[string]bool{"node": true, "npm": true, "npx": true, "pnpm": true, "yarn": true, "python": true, "python3": true, "pytest": true, "go": true, "make": true, "cargo": true, "bash": true, "sh": true}

func withPolicyHint(err error, command string) error {
	if !projectRunners[filepath.Base(command)] {
		return err
	}
	return fmt.Errorf("%w; hint: a project's tests and builds run in the sealed trusted profile — use project_test / project_build (or project_run for a registered command), not exec_start", err)
}

// holderRefusal marks a lease-holder admission refusal as made before any
// job started, so the caller's retry key survives (BUG-20261103-5: a stale
// heartbeat or a token for another worktree burnt project_test and
// forge_ci keys on 0.3.1).
func holderRefusal(cwd string, err error) error {
	if failure.IsNoEffect(err) {
		return err
	}
	if e := failure.Details(err); e != nil {
		e.NoEffect = true
		return err
	}
	e := failure.Rejected("LEASE_HOLDER_REFUSED", "jobs.holderGuard", "no job started", err)
	e.Class = failure.EvidenceMissing
	e.NextSafeAction = failure.Action{Tool: "project_lease_status", Arguments: map[string]any{"path": cwd}}
	return e
}
