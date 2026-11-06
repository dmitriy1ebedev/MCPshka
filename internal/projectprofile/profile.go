package projectprofile

import (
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
	"syscall"

	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
	"mcpshka/internal/project"
	"mcpshka/internal/statestore"
)

const (
	SchemaV1                  = "mcpshka.project-profile/v1"
	localProfilePath          = ".mcpshka/profile.json"
	maxProfileBytes     int64 = 64 * 1024
	maxWorkflows              = 16
	maxArgs                   = 64
	maxArgBytes               = 4096
	maxNameBytes              = 64
	maxDescriptionBytes       = 512
	maxTimeoutSeconds         = 21600
	maxOutputBytes      int64 = 64 * 1024 * 1024
)

type Match struct {
	Module  string   `json:"module,omitempty"`
	Markers []string `json:"markers,omitempty"`
}

type Workflow struct {
	Artifacts        []string `json:"artifacts,omitempty"`
	Command          string   `json:"command"`
	Args             []string `json:"args,omitempty"`
	TimeoutSeconds   int64    `json:"timeout_seconds,omitempty"`
	OutputLimitBytes int64    `json:"output_limit_bytes,omitempty"`
	// RuntimePaths are host directories outside the commit a sealed test
	// needs (a project venv); root admits only owner-allowlisted prefixes.
	RuntimePaths []string          `json:"runtime_paths,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
}

type Profile struct {
	Schema      string              `json:"schema"`
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Match       Match               `json:"match,omitempty"`
	Workflows   map[string]Workflow `json:"workflows"`
	Pipelines   map[string]Pipeline `json:"pipelines,omitempty"`
}

// Pipeline references trusted workflows; it never contains executable evidence.
type Pipeline struct {
	Stages    []string `json:"stages"`
	Rollback  string   `json:"rollback"`
	Finalizer string   `json:"finalizer"`
}

type Resolution struct {
	Root    string  `json:"root"`
	Source  string  `json:"source"`
	Profile Profile `json:"profile"`
}

type Plan struct {
	Fingerprint      string   `json:"fingerprint"`
	Root             string   `json:"root"`
	Profile          string   `json:"profile"`
	Source           string   `json:"source"`
	Workflow         string   `json:"workflow"`
	Command          string   `json:"command"`
	Args             []string `json:"args,omitempty"`
	TimeoutSeconds   int64    `json:"timeout_seconds"`
	OutputLimitBytes int64    `json:"output_limit_bytes"`
}

type Service struct {
	policy   *policy.Policy
	projects *project.Service
	builtins []Profile
}

func New(p *policy.Policy) *Service {
	if p == nil {
		p = policy.Default()
	}
	return &Service{
		policy:   p,
		projects: project.New(p),
		builtins: []Profile{diagProfile(), mcpshkaProfile()},
	}
}

func (s *Service) Resolve(path string) (Resolution, error) {
	detected, err := s.projects.Detect(path)
	if err != nil {
		return Resolution{}, err
	}
	root := detected.Root

	local := filepath.Join(root, localProfilePath)
	if info, err := os.Lstat(local); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return Resolution{}, fmt.Errorf("%s must be a regular non-symlink file", localProfilePath)
		}
		profile, err := readProfile(local)
		if err != nil {
			return Resolution{}, err
		}
		if err := validateMatch(profile.Match, detected); err != nil {
			return Resolution{}, fmt.Errorf("repository profile does not match project: %w", err)
		}
		return Resolution{Root: root, Source: "repository", Profile: profile}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Resolution{}, err
	}

	if profile, ok, err := lookupRegistered(root); err != nil {
		return Resolution{}, err
	} else if ok {
		if profile.Match.Module != "" || len(profile.Match.Markers) > 0 {
			if err := validateMatch(profile.Match, detected); err != nil {
				return Resolution{}, fmt.Errorf("registered profile does not match project: %w", err)
			}
		}
		return Resolution{Root: root, Source: "registered", Profile: profile}, nil
	}

	for _, profile := range s.builtins {
		if validateMatch(profile.Match, detected) == nil {
			return Resolution{Root: root, Source: "builtin", Profile: cloneProfile(profile)}, nil
		}
	}
	return Resolution{}, fmt.Errorf("no reusable project profile matched %s", root)
}

func (s *Service) Plan(path, workflow string) (Plan, error) {
	workflow = strings.TrimSpace(workflow)
	if !validToken(workflow) {
		return Plan{}, fmt.Errorf("invalid workflow name %q", workflow)
	}
	resolved, err := s.Resolve(path)
	if err != nil {
		return Plan{}, err
	}
	return planResolved(resolved, workflow)
}

// PipelinePlans resolves the profile once so one stage poll does not repeat
// twelve Git/project probes. All references were checked by validateProfile.
func (s *Service) PipelinePlans(path, name string) (Resolution, []Plan, error) {
	resolved, err := s.Resolve(path)
	if err != nil {
		return resolved, nil, err
	}
	p, ok := resolved.Profile.Pipelines[name]
	if !ok {
		return resolved, nil, errors.New("pipeline not defined by trusted profile")
	}
	var plans []Plan
	for _, stage := range append(append([]string(nil), p.Stages...), p.Rollback, p.Finalizer) {
		plan, err := planResolved(resolved, stage)
		if err != nil {
			return resolved, nil, err
		}
		plans = append(plans, plan)
	}
	return resolved, plans, nil
}

func (r Resolution) Plan(workflow string) (Plan, error) { return planResolved(r, workflow) }

func planResolved(resolved Resolution, workflow string) (Plan, error) {
	item, ok := resolved.Profile.Workflows[workflow]
	if !ok {
		names := make([]string, 0, len(resolved.Profile.Workflows))
		for name := range resolved.Profile.Workflows {
			names = append(names, name)
		}
		sort.Strings(names)
		return Plan{}, fmt.Errorf("workflow %q is not defined by profile %q; available=%s", workflow, resolved.Profile.Name, strings.Join(names, ","))
	}
	plan := Plan{
		Root:             resolved.Root,
		Profile:          resolved.Profile.Name,
		Source:           resolved.Source,
		Workflow:         workflow,
		Command:          item.Command,
		Args:             append([]string(nil), item.Args...),
		TimeoutSeconds:   item.TimeoutSeconds,
		OutputLimitBytes: item.OutputLimitBytes,
	}
	// Bind an AI handoff to the exact resolved execution plan. The hash
	// excludes itself and changes whenever command, arguments or limits change.
	encoded, err := json.Marshal(plan)
	if err != nil {
		return Plan{}, fmt.Errorf("encode workflow plan: %w", err)
	}
	digest := sha256.Sum256(encoded)
	plan.Fingerprint = hex.EncodeToString(digest[:])
	return plan, nil
}

// Checkpoint is a compare-and-swap workflow step journal entry. A checkpoint is
// evidence of a step transition, not permission to run an arbitrary command.
type Checkpoint struct {
	WorkflowID             string `json:"workflow_id"`
	PlanFingerprint        string `json:"plan_fingerprint"`
	Step                   string `json:"step"`
	Status                 string `json:"status"`
	Revision               uint64 `json:"revision"`
	ReconciliationEvidence string `json:"reconciliation_evidence,omitempty"`
	JobID                  string `json:"job_id,omitempty"`
}

func checkpointKey(id string) (string, error) {
	if !validToken(id) {
		return "", errors.New("invalid workflow identity")
	}
	return "workflows/v1/" + id, nil
}

// StartCheckpoint creates one durable workflow identity and pins its plan.
// Duplicate starts never overwrite an existing workflow.
func StartCheckpoint(db *statestore.DB, id, fingerprint string) (Checkpoint, bool, error) {
	key, err := checkpointKey(id)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if len(fingerprint) != 64 {
		return Checkpoint{}, false, errors.New("invalid plan fingerprint")
	}
	if _, err := hex.DecodeString(fingerprint); err != nil {
		return Checkpoint{}, false, errors.New("invalid plan fingerprint")
	}
	c := Checkpoint{WorkflowID: id, PlanFingerprint: fingerprint, Step: "inspect", Status: "pending", Revision: 1}
	raw, err := json.Marshal(c)
	if err != nil {
		return Checkpoint{}, false, err
	}
	created, err := db.PutIfAbsent(key, raw)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if !created {
		current, err := LoadCheckpoint(db, id)
		if err != nil {
			return Checkpoint{}, false, err
		}
		if current.PlanFingerprint != fingerprint {
			return Checkpoint{}, false, errors.New("workflow identity conflicts with pinned plan")
		}
		return current, false, nil
	}
	return c, true, nil
}

func LoadCheckpoint(db *statestore.DB, id string) (Checkpoint, error) {
	key, err := checkpointKey(id)
	if err != nil {
		return Checkpoint{}, err
	}
	raw, err := db.Get(key)
	if err != nil {
		return Checkpoint{}, err
	}
	var c Checkpoint
	if err := json.Unmarshal(raw, &c); err != nil {
		return Checkpoint{}, err
	}
	if c.WorkflowID != id || c.Revision == 0 || len(c.PlanFingerprint) != 64 {
		return Checkpoint{}, errors.New("invalid durable workflow checkpoint")
	}
	return c, nil
}

var workflowSteps = []string{"inspect", "modify", "test", "review", "commit", "build", "deploy", "reconnect", "verify", "cleanup"}

func nextWorkflowStep(current, next string) bool {
	for i := 0; i+1 < len(workflowSteps); i++ {
		if workflowSteps[i] == current {
			return workflowSteps[i+1] == next
		}
	}
	return false
}

// AdvanceCheckpoint refuses stale writers, plan drift and invalid transitions.
// Recovery from UNKNOWN must be reconciled before a later step is claimed.
func AdvanceCheckpoint(db *statestore.DB, current Checkpoint, step, status string) (Checkpoint, bool, error) {
	key, err := checkpointKey(current.WorkflowID)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if !validToken(step) || !validToken(status) {
		return Checkpoint{}, false, errors.New("invalid step transition")
	}
	if status != "pending" && status != "running" && status != "done" && status != "failed" && status != "unknown" && status != "hold" {
		return Checkpoint{}, false, errors.New("unsupported workflow status")
	}
	raw, err := db.Get(key)
	if err != nil {
		return Checkpoint{}, false, err
	}
	var actual Checkpoint
	if err := json.Unmarshal(raw, &actual); err != nil {
		return Checkpoint{}, false, err
	}
	if actual != current || current.Revision == ^uint64(0) {
		return Checkpoint{}, false, errors.New("stale workflow checkpoint or plan mismatch")
	}
	if current.Status == "unknown" || current.Status == "hold" || current.Status == "failed" {
		return Checkpoint{}, false, errors.New("workflow requires explicit reconciliation")
	}
	if step != current.Step && (current.Status != "done" || status != "pending" || !nextWorkflowStep(current.Step, step)) {
		return Checkpoint{}, false, errors.New("step must complete before advancing")
	}
	if step == current.Step {
		allowed := (current.Status == "pending" && (status == "running" || status == "hold")) ||
			(current.Status == "running" && (status == "done" || status == "failed" || status == "unknown" || status == "hold"))
		if !allowed {
			return Checkpoint{}, false, errors.New("invalid same-step status transition")
		}
	}
	next := current
	next.Step, next.Status, next.Revision = step, status, current.Revision+1
	if step != current.Step {
		next.JobID = ""
		next.ReconciliationEvidence = ""
	}
	nextRaw, err := json.Marshal(next)
	if err != nil {
		return Checkpoint{}, false, err
	}
	ok, err := db.Replace(key, raw, nextRaw)
	return next, ok, err
}

// ReconcileCheckpoint records an explicit, evidence-backed outcome after an
// interrupted step. It never re-executes the step and cannot advance the stage.
func ReconcileCheckpoint(db *statestore.DB, current Checkpoint, evidence, outcome string) (Checkpoint, bool, error) {
	if len(evidence) < 8 || len(evidence) > 512 || strings.ContainsAny(evidence, "\x00\r\n") {
		return Checkpoint{}, false, errors.New("bounded reconciliation evidence required")
	}
	if current.Status != "unknown" && current.Status != "hold" && current.Status != "failed" {
		return Checkpoint{}, false, errors.New("only blocked workflow steps can be reconciled")
	}
	if outcome != "done" && outcome != "hold" {
		return Checkpoint{}, false, errors.New("reconciliation outcome must be done or hold")
	}
	key, err := checkpointKey(current.WorkflowID)
	if err != nil {
		return Checkpoint{}, false, err
	}
	raw, err := db.Get(key)
	if err != nil {
		return Checkpoint{}, false, err
	}
	var actual Checkpoint
	if err := json.Unmarshal(raw, &actual); err != nil {
		return Checkpoint{}, false, err
	}
	if actual != current || current.Revision == ^uint64(0) {
		return Checkpoint{}, false, errors.New("stale reconciliation or plan mismatch")
	}
	next := current
	next.Status = outcome
	next.ReconciliationEvidence = evidence
	next.Revision++
	encoded, err := json.Marshal(next)
	if err != nil {
		return Checkpoint{}, false, err
	}
	ok, err := db.Replace(key, raw, encoded)
	return next, ok, err
}

// BindCheckpointJob atomically binds a launched job to its running stage.
func BindCheckpointJob(db *statestore.DB, current Checkpoint, jobID string) (Checkpoint, bool, error) {
	if len(jobID) < 3 || len(jobID) > 96 || strings.ContainsAny(jobID, "/\\\x00\r\n") {
		return Checkpoint{}, false, errors.New("invalid job identity")
	}
	if current.Status != "running" || current.JobID != "" {
		return Checkpoint{}, false, errors.New("stage is not available for job binding")
	}
	key, err := checkpointKey(current.WorkflowID)
	if err != nil {
		return Checkpoint{}, false, err
	}
	raw, err := db.Get(key)
	if err != nil {
		return Checkpoint{}, false, err
	}
	var actual Checkpoint
	if err := json.Unmarshal(raw, &actual); err != nil {
		return Checkpoint{}, false, err
	}
	if actual != current || current.Revision == ^uint64(0) {
		return Checkpoint{}, false, errors.New("stale job association")
	}
	next := current
	next.JobID = jobID
	next.Revision++
	encoded, err := json.Marshal(next)
	if err != nil {
		return Checkpoint{}, false, err
	}
	ok, err := db.Replace(key, raw, encoded)
	return next, ok, err
}

// ReconcileCheckpointJob verifies the recorded bounded job's actual terminal
// receipt before advancing. UNKNOWN or missing jobs are never treated as success.
func ReconcileCheckpointJob(db *statestore.DB, current Checkpoint, manager *jobs.Manager) (Checkpoint, bool, error) {
	if manager == nil || current.JobID == "" {
		return Checkpoint{}, false, errors.New("recorded job and manager required")
	}
	if current.Status != "running" && current.Status != "unknown" {
		return Checkpoint{}, false, errors.New("job stage not eligible for receipt reconciliation")
	}
	job, err := manager.Get(current.JobID)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if job.State == jobs.Unknown || job.State == jobs.Queued || job.State == jobs.Running || job.State == jobs.Cancelling {
		return Checkpoint{}, false, errors.New("job not terminal: HOLD")
	}
	if job.State != jobs.Done || job.ExitCode == nil || *job.ExitCode != 0 {
		if current.Status == "unknown" {
			return ReconcileCheckpoint(db, current, "verified failed job receipt "+job.ID, "hold")
		}
		return AdvanceCheckpoint(db, current, current.Step, "hold")
	}
	if current.Status == "unknown" {
		return ReconcileCheckpoint(db, current, "verified bounded job receipt "+job.ID, "done")
	}
	return AdvanceCheckpoint(db, current, current.Step, "done")
}

// ReconcilePlannedJob refuses to accept a successful receipt from an unrelated
// command, worktree, or workflow plan. The checkpoint and plan are pinned.
func ReconcilePlannedJob(db *statestore.DB, current Checkpoint, plan Plan, manager *jobs.Manager) (Checkpoint, bool, error) {
	if manager == nil || current.PlanFingerprint != plan.Fingerprint || current.JobID == "" {
		return Checkpoint{}, false, errors.New("workflow plan or job identity mismatch: HOLD")
	}
	job, err := manager.Get(current.JobID)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if job.Command != plan.Command || filepath.Clean(job.Workdir) != filepath.Clean(plan.Root) ||
		len(job.Args) != len(plan.Args) {
		return Checkpoint{}, false, errors.New("job receipt does not match pinned execution plan: HOLD")
	}
	for i := range job.Args {
		if job.Args[i] != plan.Args[i] {
			return Checkpoint{}, false, errors.New("job arguments do not match pinned plan: HOLD")
		}
	}
	return ReconcileCheckpointJob(db, current, manager)
}

// HandoffArtifact records an immutable content-addressed transfer between AI sessions.
type HandoffArtifact struct {
	WorkflowID string `json:"workflow_id"`
	Name       string `json:"name"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
}

// PublishHandoffArtifact stores bounded data under a persistent project directory.
// The caller must first authorize root using the existing filesystem policy.
func PublishHandoffArtifact(root, workflowID, name string, source io.Reader) (HandoffArtifact, error) {
	if !validToken(workflowID) || !validToken(name) || source == nil {
		return HandoffArtifact{}, errors.New("invalid artifact identity")
	}
	dir := filepath.Join(root, workflowID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return HandoffArtifact{}, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return HandoffArtifact{}, errors.New("handoff directory must be a real directory")
	}
	f, err := os.CreateTemp(dir, ".handoff-*")
	if err != nil {
		return HandoffArtifact{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return HandoffArtifact{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(source, 8<<20+1))
	if err != nil {
		return HandoffArtifact{}, err
	}
	if n > 8<<20 {
		return HandoffArtifact{}, errors.New("handoff artifact exceeds 8 MiB")
	}
	if err := f.Sync(); err != nil {
		return HandoffArtifact{}, err
	}
	if err := f.Close(); err != nil {
		return HandoffArtifact{}, err
	}
	target := filepath.Join(dir, name)
	if err := os.Link(f.Name(), target); err != nil {
		return HandoffArtifact{}, err
	}
	return HandoffArtifact{WorkflowID: workflowID, Name: name, SHA256: hex.EncodeToString(h.Sum(nil)), Bytes: n}, nil
}

// VerifyHandoffArtifact refuses tampered, missing, oversized or symlinked data.
func VerifyHandoffArtifact(root string, a HandoffArtifact) error {
	if !validToken(a.WorkflowID) || !validToken(a.Name) || a.Bytes < 0 || a.Bytes > 8<<20 || len(a.SHA256) != 64 {
		return errors.New("invalid handoff receipt")
	}
	path := filepath.Join(root, a.WorkflowID, a.Name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != a.Bytes {
		return errors.New("handoff file mismatch")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, 8<<20+1)); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return errors.New("handoff SHA256 mismatch")
	}
	return nil
}

// ResumeCheckpoint is a fail-closed restart decision: an in-flight step
// becomes UNKNOWN and requires independent job/deploy evidence before retry.
func ResumeCheckpoint(db *statestore.DB, id, expectedFingerprint string) (Checkpoint, bool, error) {
	current, err := LoadCheckpoint(db, id)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if current.PlanFingerprint != expectedFingerprint {
		return Checkpoint{}, false, errors.New("pinned workflow plan changed; HOLD")
	}
	if current.Status != "running" {
		return current, false, nil
	}
	return AdvanceCheckpoint(db, current, current.Step, "unknown")
}

// FinishCheckpoint marks a completed cleanup as the only terminal success.
// No caller can skip any intermediate workflow stage.
func FinishCheckpoint(db *statestore.DB, id, expectedFingerprint string) (Checkpoint, error) {
	current, err := LoadCheckpoint(db, id)
	if err != nil {
		return Checkpoint{}, err
	}
	if current.PlanFingerprint != expectedFingerprint {
		return Checkpoint{}, errors.New("pinned workflow plan changed; HOLD")
	}
	if current.Step != "cleanup" || current.Status != "done" {
		return Checkpoint{}, errors.New("workflow cannot finish before verified cleanup")
	}
	return current, nil
}

func readProfile(path string) (Profile, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Profile{}, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Profile{}, err
	}
	if !info.Mode().IsRegular() {
		return Profile{}, errors.New("profile requires regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxProfileBytes+1))
	if err != nil {
		return Profile{}, err
	}
	if int64(len(data)) > maxProfileBytes {
		return Profile{}, fmt.Errorf("profile exceeds %d-byte limit", maxProfileBytes)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var profile Profile
	if err := dec.Decode(&profile); err != nil {
		return Profile{}, fmt.Errorf("decode project profile: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Profile{}, errors.New("project profile contains trailing JSON values")
		}
		return Profile{}, fmt.Errorf("decode trailing project profile data: %w", err)
	}
	if err := validateProfile(profile); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

func validateProfile(profile Profile) error {
	if profile.Schema != SchemaV1 {
		return fmt.Errorf("unsupported profile schema %q", profile.Schema)
	}
	if !validToken(profile.Name) {
		return fmt.Errorf("invalid profile name %q", profile.Name)
	}
	if len(profile.Description) > maxDescriptionBytes || strings.ContainsAny(profile.Description, "\x00\r\n") {
		return errors.New("invalid profile description")
	}
	if len(profile.Workflows) == 0 || len(profile.Workflows) > maxWorkflows {
		return fmt.Errorf("workflows must contain 1..%d entries", maxWorkflows)
	}
	for name, workflow := range profile.Workflows {
		if !validToken(name) {
			return fmt.Errorf("invalid workflow name %q", name)
		}
		if err := validateWorkflow(name, workflow); err != nil {
			return err
		}
	}
	if len(profile.Pipelines) > 4 {
		return errors.New("too many pipelines")
	}
	for name, pipeline := range profile.Pipelines {
		if !validToken(name) || len(pipeline.Stages) != len(workflowSteps) {
			return errors.New("invalid pipeline")
		}
		for i, stage := range pipeline.Stages {
			if stage != workflowSteps[i] {
				return errors.New("pipeline must follow the ten workflow steps")
			}
		}
		for _, stage := range append(append([]string(nil), pipeline.Stages...), pipeline.Rollback, pipeline.Finalizer) {
			if _, ok := profile.Workflows[stage]; !ok {
				return fmt.Errorf("pipeline workflow %q missing", stage)
			}
		}
		if pipeline.Rollback == pipeline.Finalizer {
			return errors.New("rollback and finalizer must differ")
		}
		for _, stage := range pipeline.Stages {
			if stage == pipeline.Rollback || stage == pipeline.Finalizer {
				return errors.New("recovery workflows must be separate")
			}
		}
	}
	for _, marker := range profile.Match.Markers {
		if marker == "" || marker != filepath.Base(marker) || marker == "." || marker == ".." {
			return fmt.Errorf("invalid profile marker %q", marker)
		}
	}
	if strings.ContainsAny(profile.Match.Module, "\x00\r\n") {
		return errors.New("invalid module matcher")
	}
	return nil
}

// sealedScript accepts "./dir/script" for the test workflow only: the sealed
// test runs it from the read-only committed snapshot (DecideIsolatedProjectTest),
// so a project's own test gate needs no shell interpreter in its profile.
func sealedScript(name, command string) bool {
	rel, ok := strings.CutPrefix(command, "./")
	if name != "test" || !ok || rel == "" || filepath.Clean(rel) != rel || strings.HasPrefix(rel, "..") {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if !validCommand(part) {
			return false
		}
	}
	return true
}

func validateWorkflow(name string, workflow Workflow) error {
	bare := workflow.Command != "" && workflow.Command == filepath.Base(workflow.Command) && validCommand(workflow.Command)
	if !bare && !sealedScript(name, workflow.Command) {
		return fmt.Errorf("workflow %q has invalid command %q", name, workflow.Command)
	}
	if err := ValidateArtifacts(workflow.Artifacts); err != nil {
		return fmt.Errorf("workflow %q: %w", name, err)
	}
	if len(workflow.Args) > maxArgs {
		return fmt.Errorf("workflow %q has too many arguments", name)
	}
	for _, arg := range workflow.Args {
		if len(arg) > maxArgBytes || strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("workflow %q has invalid argument", name)
		}
	}
	if workflow.TimeoutSeconds <= 0 || workflow.TimeoutSeconds > maxTimeoutSeconds {
		return fmt.Errorf("workflow %q timeout_seconds must be 1..%d", name, maxTimeoutSeconds)
	}
	if workflow.OutputLimitBytes <= 0 || workflow.OutputLimitBytes > maxOutputBytes {
		return fmt.Errorf("workflow %q output_limit_bytes must be 1..%d", name, maxOutputBytes)
	}
	if len(workflow.RuntimePaths) > 8 || len(workflow.Env) > 16 {
		return fmt.Errorf("workflow %q has too many runtime_paths or env entries", name)
	}
	for _, p := range workflow.RuntimePaths {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" || strings.ContainsAny(p, "\x00\r\n:") {
			return fmt.Errorf("workflow %q runtime path %q must be a clean absolute path", name, p)
		}
	}
	for k, v := range workflow.Env {
		if !validEnvKey(k) || len(v) > 4096 || strings.ContainsAny(v, "\x00\r\n") {
			return fmt.Errorf("workflow %q has invalid env %q", name, k)
		}
	}
	return nil
}

func validateMatch(match Match, detected project.Result) error {
	if match.Module == "" && len(match.Markers) == 0 {
		return errors.New("profile match must declare module or markers")
	}
	if match.Module != "" && detected.Description != match.Module {
		return fmt.Errorf("module=%q want=%q", detected.Description, match.Module)
	}
	have := make(map[string]bool, len(detected.Markers))
	for _, marker := range detected.Markers {
		have[marker] = true
	}
	for _, marker := range match.Markers {
		if !have[marker] {
			if !filepath.IsAbs(detected.Root) {
				return fmt.Errorf("missing marker %q", marker)
			}
			info, err := os.Lstat(filepath.Join(detected.Root, marker))
			if err != nil || info.Mode()&os.ModeSymlink != 0 || (!info.Mode().IsRegular() && !info.IsDir()) {
				return fmt.Errorf("missing or unsafe marker %q", marker)
			}
		}
	}
	return nil
}

func validToken(value string) bool {
	if value == "" || len(value) > maxNameBytes {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func validCommand(value string) bool {
	if value == "" || len(value) > maxNameBytes {
		return false
	}
	for _, r := range value {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '+' {
			continue
		}
		return false
	}
	return true
}

func cloneProfile(in Profile) Profile {
	out := in
	out.Match.Markers = append([]string(nil), in.Match.Markers...)
	out.Workflows = make(map[string]Workflow, len(in.Workflows))
	for name, workflow := range in.Workflows {
		workflow.Artifacts = append([]string(nil), workflow.Artifacts...)
		workflow.Args = append([]string(nil), workflow.Args...)
		workflow.RuntimePaths = append([]string(nil), workflow.RuntimePaths...)
		if workflow.Env != nil {
			env := make(map[string]string, len(workflow.Env))
			for k, v := range workflow.Env {
				env[k] = v
			}
			workflow.Env = env
		}
		out.Workflows[name] = workflow
	}
	out.Pipelines = make(map[string]Pipeline, len(in.Pipelines))
	for name, pipeline := range in.Pipelines {
		pipeline.Stages = append([]string(nil), pipeline.Stages...)
		out.Pipelines[name] = pipeline
	}
	return out
}

func diagProfile() Profile {
	return Profile{
		Schema:      SchemaV1,
		Name:        "diag",
		Description: "DIAG Go/Make development workflows with bounded execution defaults.",
		Match: Match{
			Module:  "gitverse.ru/dmitriy_1ebedev/diag",
			Markers: []string{"go.mod", "Makefile"},
		},
		Workflows: map[string]Workflow{
			"test": {
				Command: "make", Args: []string{"test"},
				TimeoutSeconds: 1800, OutputLimitBytes: 32 * 1024 * 1024,
			},
			// make is admitted only inside the sealed test sandbox, so a
			// project_build of `make build` was refused as privileged and
			// blocked DIAG P11 acceptance; go build is the same target.
			"build": {
				Command: "go", Args: []string{"build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", "build/diag", "./cmd/diag"},
				Env:            map[string]string{"CGO_ENABLED": "0"},
				TimeoutSeconds: 1200, OutputLimitBytes: 16 * 1024 * 1024,
			},
			"check": {
				Command: "make", Args: []string{"vet"},
				TimeoutSeconds: 600, OutputLimitBytes: 8 * 1024 * 1024,
			},
		},
	}
}

func mcpshkaProfile() Profile {
	return Profile{Schema: SchemaV1, Name: "mcpshka", Description: "Bounded MCPshka development workflows.", Match: Match{Module: "mcpshka", Markers: []string{"go.mod"}}, Workflows: map[string]Workflow{
		"test":        {Command: "python3", Args: []string{"-I", "-B", "packaging/native/test-plan.py", "FAST", "--run", "--timeout", "300"}, TimeoutSeconds: 600, OutputLimitBytes: 4 * 1024 * 1024},
		"build":       {Command: "go", Args: []string{"build", "-p", "1", "-buildvcs=false", "./..."}, TimeoutSeconds: 300, OutputLimitBytes: 16384},
		"check":       {Command: "python3", Args: []string{"-I", "-B", "packaging/native/test-plan.py", "INTEGRATION", "--run", "--timeout", "300"}, TimeoutSeconds: 600, OutputLimitBytes: 4 * 1024 * 1024},
		"fast":        {Command: "python3", Args: []string{"-I", "-B", "packaging/native/test-plan.py", "FAST", "--run", "--timeout", "300"}, TimeoutSeconds: 600, OutputLimitBytes: 4 * 1024 * 1024},
		"integration": {Command: "python3", Args: []string{"-I", "-B", "packaging/native/test-plan.py", "INTEGRATION", "--run", "--timeout", "600"}, TimeoutSeconds: 1200, OutputLimitBytes: 8 * 1024 * 1024},
		"release":     {Command: "python3", Args: []string{"-I", "-B", "packaging/native/test-plan.py", "RELEASE", "--run", "--timeout", "1200"}, TimeoutSeconds: 3600, OutputLimitBytes: 8 * 1024 * 1024},
		"production":  {Command: "python3", Args: []string{"-I", "-B", "packaging/native/test-plan.py", "PRODUCTION", "--run"}, TimeoutSeconds: 120, OutputLimitBytes: 32768},
	}}
}

func validEnvKey(k string) bool {
	if k == "" || len(k) > 64 || k[0] < 'A' || k[0] > 'Z' {
		return false
	}
	for _, r := range k {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}
