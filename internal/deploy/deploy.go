package deploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/policy"
)

const (
	DefaultRepoRoot   = "/root/repos/mcpshka"
	DefaultTarget     = "/usr/local/bin/mcpshka"
	DefaultSystemdRun = "/usr/bin/systemd-run"
)

type Status struct {
	DeploymentID     string `json:"deployment_id"`
	State            string `json:"state"`
	TargetVersion    string `json:"target_version,omitempty"`
	CurrentVersion   string `json:"current_version,omitempty"`
	InstalledVersion string `json:"installed_version,omitempty"`
	RollbackVersion  string `json:"rollback_version,omitempty"`
	StartedAt        string `json:"started_at,omitempty"`
	FinishedAt       string `json:"finished_at,omitempty"`
}

type Result struct {
	DeploymentID   string `json:"deployment_id"`
	State          string `json:"state"`
	Unit           string `json:"unit"`
	Root           string `json:"root"`
	Candidate      string `json:"candidate"`
	CurrentVersion string `json:"current_version"`
	TargetVersion  string `json:"target_version"`
	StatusPath     string `json:"status_path"`
}

type commandRunner func(context.Context, string, ...string) ([]byte, error)

type Service struct {
	policy     *policy.Policy
	stateDir   string
	repoRoot   string
	target     string
	systemdRun string
	run        commandRunner
}

func New(p *policy.Policy, stateDir string) *Service {
	if p == nil {
		p = policy.Default()
	}
	return newService(p, stateDir, DefaultRepoRoot, DefaultTarget, DefaultSystemdRun, runCommand)
}

func newService(p *policy.Policy, stateDir, repoRoot, target, systemdRun string, run commandRunner) *Service {
	return &Service{
		policy:     p,
		stateDir:   stateDir,
		repoRoot:   filepath.Clean(repoRoot),
		target:     target,
		systemdRun: systemdRun,
		run:        run,
	}
}

func (s *Service) Start(ctx context.Context, path, candidate, expectedVersion string) (Result, error) {
	expectedVersion = strings.TrimSpace(expectedVersion)
	if expectedVersion == "" || strings.ContainsAny(expectedVersion, " \t\r\n/") {
		return Result{}, fmt.Errorf("expected_version must be a bare MCPshka version")
	}

	root, err := s.policy.ResolveExisting(path)
	if err != nil {
		return Result{}, err
	}
	if filepath.Clean(root) != s.repoRoot {
		return Result{}, fmt.Errorf("project_deploy currently supports only %s", s.repoRoot)
	}

	candidateReal, err := s.policy.ResolveExisting(candidate)
	if err != nil {
		return Result{}, err
	}
	binRoot := filepath.Join(s.repoRoot, "bin")
	rel, err := filepath.Rel(binRoot, candidateReal)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.Contains(rel, string(filepath.Separator)) {
		return Result{}, fmt.Errorf("candidate must be a direct file under %s", binRoot)
	}
	base := filepath.Base(candidateReal)
	if !strings.HasPrefix(base, "mcpshka-") || !strings.HasSuffix(base, ".candidate") {
		return Result{}, fmt.Errorf("candidate name must match mcpshka-*.candidate")
	}
	info, err := os.Stat(candidateReal)
	if err != nil {
		return Result{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return Result{}, fmt.Errorf("candidate is not an executable regular file")
	}

	helper := filepath.Join(s.repoRoot, "packaging", "native", "self-deploy.sh")
	helperReal, err := s.policy.ResolveExisting(helper)
	if err != nil {
		return Result{}, err
	}
	if helperReal != helper {
		return Result{}, fmt.Errorf("self-deploy helper must not be redirected")
	}
	helperInfo, err := os.Stat(helperReal)
	if err != nil {
		return Result{}, err
	}
	if !helperInfo.Mode().IsRegular() || helperInfo.Mode().Perm()&0111 == 0 {
		return Result{}, fmt.Errorf("self-deploy helper is not executable")
	}

	currentVersion, err := binaryVersion(ctx, s.target)
	if err != nil {
		return Result{}, fmt.Errorf("current binary: %w", err)
	}
	targetVersion, err := binaryVersion(ctx, candidateReal)
	if err != nil {
		return Result{}, fmt.Errorf("candidate binary: %w", err)
	}
	if targetVersion != expectedVersion {
		return Result{}, fmt.Errorf("candidate version %q does not match expected_version %q", targetVersion, expectedVersion)
	}
	if targetVersion == currentVersion {
		return Result{}, fmt.Errorf("candidate version %q is already installed", targetVersion)
	}

	id, err := deploymentID()
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(s.stateDir, 0700); err != nil {
		return Result{}, err
	}
	if err := os.Chmod(s.stateDir, 0700); err != nil {
		return Result{}, err
	}
	statusPath := filepath.Join(s.stateDir, id+".json")
	startedAt := time.Now().UTC().Format(time.RFC3339Nano)
	initial := Status{
		DeploymentID:   id,
		State:          "accepted",
		TargetVersion:  targetVersion,
		CurrentVersion: currentVersion,
		StartedAt:      startedAt,
	}
	if err := writeStatus(statusPath, initial); err != nil {
		return Result{}, err
	}

	unit := "mcpshka-deploy-" + id
	args := []string{
		"--unit=" + unit,
		"--collect",
		"--no-block",
		"--property=Type=oneshot",
		"--property=TimeoutStartSec=120s",
		"--property=UMask=0077",
		helperReal,
		"deploy",
		id,
		candidateReal,
		targetVersion,
		currentVersion,
		statusPath,
	}
	output, err := s.run(ctx, s.systemdRun, args...)
	if err != nil {
		failed := initial
		failed.State = "failed"
		failed.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		_ = writeStatus(statusPath, failed)
		return Result{}, fmt.Errorf("start transient deploy helper: %w: %s", err, boundedText(output, 2048))
	}

	return Result{
		DeploymentID:   id,
		State:          "accepted",
		Unit:           unit,
		Root:           root,
		Candidate:      candidateReal,
		CurrentVersion: currentVersion,
		TargetVersion:  targetVersion,
		StatusPath:     statusPath,
	}, nil
}

func (s *Service) Status(id string) (Status, error) {
	if !validID(id) {
		return Status{}, fmt.Errorf("invalid deployment_id")
	}
	path := filepath.Join(s.stateDir, id+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return Status{}, err
	}
	if len(data) > 64*1024 {
		return Status{}, fmt.Errorf("deployment status exceeds limit")
	}
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, err
	}
	if status.DeploymentID != id {
		return Status{}, fmt.Errorf("deployment status id mismatch")
	}
	return status, nil
}

func binaryVersion(parent context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Env = policy.MinimalEnv("/var/lib/mcpshka/home")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(out))
	const prefix = "mcpshka "
	if !strings.HasPrefix(line, prefix) || strings.Contains(line[len(prefix):], " ") {
		return "", fmt.Errorf("unexpected version output %q", line)
	}
	version := strings.TrimPrefix(line, prefix)
	if version == "" || strings.ContainsAny(version, "\t\r\n/") {
		return "", fmt.Errorf("invalid version %q", version)
	}
	return version, nil
}

func deploymentID() (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d-%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(buf[:])), nil
}

func validID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || r == '-' {
			continue
		}
		return false
	}
	return true
}

func writeStatus(path string, status Status) error {
	data, err := json.Marshal(status)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".deploy-status-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return nil
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = policy.MinimalEnv("/var/lib/mcpshka/home")
	return cmd.CombinedOutput()
}

func boundedText(data []byte, limit int) string {
	if len(data) <= limit {
		return strings.TrimSpace(string(data))
	}
	return strings.TrimSpace(string(data[:limit])) + "..."
}
