package deploy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/brokerclient"
	"mcpshka/internal/policy"
	"mcpshka/internal/statestore"
)

const (
	DefaultRepoRoot           = "/root/repos/mcpshka"
	DefaultTarget             = "/usr/local/bin/mcpshka"
	DefaultSystemdRun         = "/usr/bin/systemd-run"
	InstalledSelfDeploy       = "/usr/local/libexec/mcpshka-self-deploy"
	InstalledServiceMigration = "/usr/local/libexec/mcpshka-migrate-service-user"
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

type BrokerInstallResult struct {
	OperationID string `json:"operation_id"`
	State       string `json:"state"`
	Unit        string `json:"unit"`
	Root        string `json:"root"`
	Helper      string `json:"helper"`
	Binary      string `json:"binary"`
}

type ServiceUserMigrationResult struct {
	OperationID string `json:"operation_id"`
	State       string `json:"state"`
	Unit        string `json:"unit"`
	Root        string `json:"root"`
	Helper      string `json:"helper"`
	StatusPath  string `json:"status_path"`
}

type ServiceUserMigrationStatus struct {
	MigrationID string `json:"migration_id"`
	State       string `json:"state"`
	Detail      string `json:"detail,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

type CandidateCleanup struct {
	Root            string   `json:"root"`
	CurrentVersion  string   `json:"current_version"`
	RollbackVersion string   `json:"rollback_version,omitempty"`
	Keep            []string `json:"keep"`
	Remove          []string `json:"remove"`
	RemoveBytes     int64    `json:"remove_bytes"`
	Fingerprint     string   `json:"fingerprint"`
	Applied         bool     `json:"applied"`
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
	run := commandRunner(runCommand)
	if brokerclient.Enabled() {
		run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if filepath.Clean(name) != DefaultSystemdRun {
				return nil, fmt.Errorf("privileged broker supports only %s", DefaultSystemdRun)
			}
			return brokerclient.Run(ctx, "systemd-run", args...)
		}
	}
	return newService(p, stateDir, DefaultRepoRoot, DefaultTarget, DefaultSystemdRun, run)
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
	if brokerclient.Enabled() {
		helper = InstalledSelfDeploy
	}
	helperReal := helper
	if helper != InstalledSelfDeploy {
		helperReal, err = s.policy.ResolveExisting(helper)
		if err != nil {
			return Result{}, err
		}
		if helperReal != helper {
			return Result{}, fmt.Errorf("self-deploy helper must not be redirected")
		}
	}
	if helper == InstalledSelfDeploy {
		if err := validateRootOwnedHelper(helperReal); err != nil {
			return Result{}, fmt.Errorf("installed self-deploy helper: %w", err)
		}
	} else {
		helperInfo, err := os.Stat(helperReal)
		if err != nil {
			return Result{}, err
		}
		if !helperInfo.Mode().IsRegular() || helperInfo.Mode().Perm()&0111 == 0 {
			return Result{}, fmt.Errorf("self-deploy helper is not executable")
		}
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
		"--property=TimeoutStartSec=300s",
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

func (s *Service) InstallBroker(ctx context.Context, path string) (BrokerInstallResult, error) {
	if brokerclient.Enabled() || os.Geteuid() != 0 {
		return BrokerInstallResult{}, fmt.Errorf("broker installation is protected after service-user activation")
	}
	root, err := s.policy.ResolveExisting(path)
	if err != nil {
		return BrokerInstallResult{}, err
	}
	if filepath.Clean(root) != s.repoRoot {
		return BrokerInstallResult{}, fmt.Errorf("broker install currently supports only %s", s.repoRoot)
	}

	helper := filepath.Join(s.repoRoot, "packaging", "native", "install-broker.sh")
	helperReal, err := s.policy.ResolveExisting(helper)
	if err != nil {
		return BrokerInstallResult{}, err
	}
	if helperReal != helper {
		return BrokerInstallResult{}, fmt.Errorf("broker installer must not be redirected")
	}
	helperInfo, err := os.Stat(helperReal)
	if err != nil {
		return BrokerInstallResult{}, err
	}
	if !helperInfo.Mode().IsRegular() || helperInfo.Mode().Perm()&0111 == 0 {
		return BrokerInstallResult{}, fmt.Errorf("broker installer is not executable")
	}

	binary := filepath.Join(s.repoRoot, "bin", "mcpshka-broker")
	binaryReal, err := s.policy.ResolveExisting(binary)
	if err != nil {
		return BrokerInstallResult{}, err
	}
	if binaryReal != binary {
		return BrokerInstallResult{}, fmt.Errorf("broker binary must not be redirected")
	}
	binaryInfo, err := os.Stat(binaryReal)
	if err != nil {
		return BrokerInstallResult{}, err
	}
	if !binaryInfo.Mode().IsRegular() || binaryInfo.Mode().Perm()&0111 == 0 {
		return BrokerInstallResult{}, fmt.Errorf("broker binary is not executable")
	}

	unitSource := filepath.Join(s.repoRoot, "packaging", "systemd", "mcpshka-broker.service")
	unitReal, err := s.policy.ResolveExisting(unitSource)
	if err != nil {
		return BrokerInstallResult{}, err
	}
	if unitReal != unitSource {
		return BrokerInstallResult{}, fmt.Errorf("broker unit must not be redirected")
	}
	unitInfo, err := os.Stat(unitReal)
	if err != nil {
		return BrokerInstallResult{}, err
	}
	if !unitInfo.Mode().IsRegular() {
		return BrokerInstallResult{}, fmt.Errorf("broker unit is not a regular file")
	}

	id, err := deploymentID()
	if err != nil {
		return BrokerInstallResult{}, err
	}
	unit := "mcpshka-broker-install-" + id
	args := []string{
		"--unit=" + unit,
		"--collect",
		"--no-block",
		"--property=Type=oneshot",
		"--property=TimeoutStartSec=90s",
		"--property=UMask=0077",
		helperReal,
	}
	output, err := s.run(ctx, s.systemdRun, args...)
	if err != nil {
		return BrokerInstallResult{}, fmt.Errorf("start broker installer: %w: %s", err, boundedText(output, 2048))
	}

	return BrokerInstallResult{
		OperationID: id,
		State:       "accepted",
		Unit:        unit,
		Root:        root,
		Helper:      helperReal,
		Binary:      binaryReal,
	}, nil
}

func (s *Service) MigrateServiceUser(ctx context.Context, path string) (ServiceUserMigrationResult, error) {
	if brokerclient.Enabled() || os.Geteuid() != 0 {
		return ServiceUserMigrationResult{}, fmt.Errorf("service-user migration is a one-time root bootstrap operation")
	}
	root, err := s.policy.ResolveExisting(path)
	if err != nil {
		return ServiceUserMigrationResult{}, err
	}
	if filepath.Clean(root) != s.repoRoot {
		return ServiceUserMigrationResult{}, fmt.Errorf("service-user migration currently supports only %s", s.repoRoot)
	}
	helperReal := InstalledServiceMigration
	if err := validateRootOwnedHelper(helperReal); err != nil {
		return ServiceUserMigrationResult{}, fmt.Errorf("installed service-user migration helper: %w", err)
	}
	id, err := deploymentID()
	if err != nil {
		return ServiceUserMigrationResult{}, err
	}
	unit := "mcpshka-user-migrate-" + id
	statusPath := filepath.Join("/var/lib/mcpshka/migrations", id, "status.json")
	args := []string{
		"--unit=" + unit,
		"--collect",
		"--no-block",
		"--property=Type=oneshot",
		"--property=TimeoutStartSec=120s",
		"--property=UMask=0077",
		helperReal,
		"apply",
		id,
	}
	output, err := s.run(ctx, s.systemdRun, args...)
	if err != nil {
		return ServiceUserMigrationResult{}, fmt.Errorf("start service-user migration: %w: %s", err, boundedText(output, 2048))
	}
	return ServiceUserMigrationResult{
		OperationID: id,
		State:       "accepted",
		Unit:        unit,
		Root:        root,
		Helper:      helperReal,
		StatusPath:  statusPath,
	}, nil
}

func (s *Service) ServiceUserMigrationStatus(id string) (ServiceUserMigrationStatus, error) {
	if !validID(id) {
		return ServiceUserMigrationStatus{}, fmt.Errorf("invalid migration_id")
	}
	path := filepath.Join("/var/lib/mcpshka/migrations", id, "status.json")
	info, err := os.Lstat(path)
	if err != nil {
		return ServiceUserMigrationStatus{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 64*1024 {
		return ServiceUserMigrationStatus{}, fmt.Errorf("invalid migration status file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ServiceUserMigrationStatus{}, err
	}
	var status ServiceUserMigrationStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return ServiceUserMigrationStatus{}, err
	}
	if status.MigrationID != id || strings.TrimSpace(status.State) == "" {
		return ServiceUserMigrationStatus{}, fmt.Errorf("migration status mismatch")
	}
	return status, nil
}

func (s *Service) RollbackServiceUser(ctx context.Context, path, id string) (ServiceUserMigrationResult, error) {
	if brokerclient.Enabled() || os.Geteuid() != 0 {
		return ServiceUserMigrationResult{}, fmt.Errorf("service-user rollback requires an external root recovery path")
	}
	root, err := s.policy.ResolveExisting(path)
	if err != nil {
		return ServiceUserMigrationResult{}, err
	}
	if filepath.Clean(root) != s.repoRoot {
		return ServiceUserMigrationResult{}, fmt.Errorf("service-user rollback currently supports only %s", s.repoRoot)
	}
	status, err := s.ServiceUserMigrationStatus(id)
	if err != nil {
		return ServiceUserMigrationResult{}, err
	}
	if status.State != "succeeded" {
		return ServiceUserMigrationResult{}, fmt.Errorf("migration %s is not rollback-ready: state=%s", id, status.State)
	}
	helperReal := InstalledServiceMigration
	if err := validateRootOwnedHelper(helperReal); err != nil {
		return ServiceUserMigrationResult{}, fmt.Errorf("installed service-user migration helper: %w", err)
	}
	unit := "mcpshka-user-rollback-" + id
	args := []string{
		"--unit=" + unit,
		"--collect",
		"--no-block",
		"--property=Type=oneshot",
		"--property=TimeoutStartSec=120s",
		"--property=UMask=0077",
		helperReal,
		"rollback",
		id,
	}
	output, err := s.run(ctx, s.systemdRun, args...)
	if err != nil {
		return ServiceUserMigrationResult{}, fmt.Errorf("start service-user rollback: %w: %s", err, boundedText(output, 2048))
	}
	return ServiceUserMigrationResult{
		OperationID: id,
		State:       "accepted",
		Unit:        unit,
		Root:        root,
		Helper:      helperReal,
		StatusPath:  filepath.Join("/var/lib/mcpshka/migrations", id, "status.json"),
	}, nil
}

func candidateMatchesVersion(candidate, version string) bool {
	return version != "" && (candidate == version || strings.HasPrefix(candidate, version+"-"))
}

func (s *Service) CleanupCandidates(ctx context.Context, path, expectedFingerprint string) (CandidateCleanup, error) {
	root, err := s.policy.ResolveExisting(path)
	if err != nil {
		return CandidateCleanup{}, err
	}
	if filepath.Clean(root) != s.repoRoot {
		return CandidateCleanup{}, fmt.Errorf("candidate cleanup currently supports only %s", s.repoRoot)
	}
	currentVersion, err := binaryVersion(ctx, s.target)
	if err != nil {
		return CandidateCleanup{}, fmt.Errorf("current binary: %w", err)
	}
	rollbackVersion := ""
	if _, err := os.Stat(s.target + ".previous"); err == nil {
		rollbackVersion, err = binaryVersion(ctx, s.target+".previous")
		if err != nil {
			return CandidateCleanup{}, fmt.Errorf("rollback binary: %w", err)
		}
	}

	binRoot := filepath.Join(s.repoRoot, "bin")
	entries, err := os.ReadDir(binRoot)
	if err != nil {
		return CandidateCleanup{}, err
	}
	type observed struct {
		name   string
		size   int64
		mtime  int64
		remove bool
		isDir  bool
	}
	items := make([]observed, 0, len(entries))
	out := CandidateCleanup{
		Root: root, CurrentVersion: currentVersion, RollbackVersion: rollbackVersion,
		Keep: []string{}, Remove: []string{},
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if entry.IsDir() && strings.HasPrefix(name, "candidate-state-") {
			info, err := entry.Info()
			if err != nil {
				return CandidateCleanup{}, err
			}
			items = append(items, observed{name: name, mtime: info.ModTime().UnixNano(), remove: true, isDir: true})
			out.Remove = append(out.Remove, name)
			continue
		}
		if entry.IsDir() || !strings.HasPrefix(name, "mcpshka-") || !strings.HasSuffix(name, ".candidate") {
			continue
		}
		version := strings.TrimSuffix(strings.TrimPrefix(name, "mcpshka-"), ".candidate")
		if version == "" || strings.ContainsAny(version, "/\\\r\n\t ") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return CandidateCleanup{}, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		remove := !candidateMatchesVersion(version, currentVersion) && !candidateMatchesVersion(version, rollbackVersion)
		items = append(items, observed{name: name, size: info.Size(), mtime: info.ModTime().UnixNano(), remove: remove})
		if remove {
			out.Remove = append(out.Remove, name)
			out.RemoveBytes += info.Size()
		} else {
			out.Keep = append(out.Keep, name)
		}
	}
	if len(items) > 64 || len(out.Remove) > 64 {
		return CandidateCleanup{}, fmt.Errorf("candidate cleanup entry limit exceeded")
	}
	sort.Strings(out.Keep)
	sort.Strings(out.Remove)
	sort.Slice(items, func(i, j int) bool { return items[i].name < items[j].name })

	h := sha256.New()
	fmt.Fprintf(h, "current=%s\nrollback=%s\n", currentVersion, rollbackVersion)
	for _, item := range items {
		fmt.Fprintf(h, "%s\t%d\t%d\t%t\t%t\n", item.name, item.size, item.mtime, item.remove, item.isDir)
	}
	out.Fingerprint = hex.EncodeToString(h.Sum(nil))
	expectedFingerprint = strings.TrimSpace(expectedFingerprint)
	if expectedFingerprint == "" {
		return out, nil
	}
	if expectedFingerprint != out.Fingerprint {
		return CandidateCleanup{}, fmt.Errorf("candidate cleanup fingerprint changed")
	}

	for _, item := range items {
		if !item.remove {
			continue
		}
		target := filepath.Join(binRoot, item.name)
		info, err := os.Lstat(target)
		if err != nil {
			return CandidateCleanup{}, err
		}
		if info.Mode()&os.ModeSymlink != 0 || info.ModTime().UnixNano() != item.mtime {
			return CandidateCleanup{}, fmt.Errorf("candidate cleanup target changed: %s", item.name)
		}
		if item.isDir {
			if !info.IsDir() {
				return CandidateCleanup{}, fmt.Errorf("candidate cleanup target type changed: %s", item.name)
			}
			if err := os.RemoveAll(target); err != nil {
				return CandidateCleanup{}, err
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Size() != item.size {
			return CandidateCleanup{}, fmt.Errorf("candidate cleanup target changed: %s", item.name)
		}
		if err := os.Remove(target); err != nil {
			return CandidateCleanup{}, err
		}
	}
	out.Applied = true
	return out, nil
}

func (s *Service) Status(id string) (Status, error) {
	if !validID(id) {
		return Status{}, fmt.Errorf("invalid deployment_id")
	}
	path := filepath.Join(s.stateDir, id+".json")
	db, err := statestore.Active(filepath.Dir(s.stateDir))
	if err != nil {
		return Status{}, err
	}
	var data []byte
	if db != nil {
		data, err = db.Get("deploys/" + filepath.Base(path))
	} else {
		data, err = os.ReadFile(path)
	}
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

func validateRootOwnedHelper(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("helper must be an executable regular non-symlink file")
	}
	if info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("helper must not be group/world writable")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return fmt.Errorf("helper must be owned by root")
	}
	return nil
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
	db, err := statestore.Active(filepath.Dir(filepath.Dir(path)))
	if err != nil {
		return err
	}
	if db != nil {
		return db.Put("deploys/"+filepath.Base(path), data)
	}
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
