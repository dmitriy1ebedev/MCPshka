package systemdsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	systemctlPath  = "/usr/bin/systemctl"
	commandTimeout = 15 * time.Second
	maxErrorBytes  = 2048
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

type runner func(context.Context, ...string) ([]byte, error)

type Service struct {
	statusAllowed  map[string]struct{}
	restartAllowed map[string]struct{}
	run            runner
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

func newService(statusAllowed, restartAllowed map[string]struct{}, run runner) *Service {
	if statusAllowed == nil {
		statusAllowed = map[string]struct{}{}
	}
	if restartAllowed == nil {
		restartAllowed = map[string]struct{}{}
	}
	return &Service{
		statusAllowed:  cloneSet(statusAllowed),
		restartAllowed: cloneSet(restartAllowed),
		run:            run,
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

func bounded(data []byte) string {
	if len(data) > maxErrorBytes {
		data = data[:maxErrorBytes]
	}
	return strings.TrimSpace(string(data))
}
