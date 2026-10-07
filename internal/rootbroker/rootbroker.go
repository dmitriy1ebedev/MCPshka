package rootbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultConfigPath = "/etc/mcpshka/broker.json"
	maxOutputBytes    = 64 * 1024
	commandTimeout    = 30 * time.Second
)

type Config struct {
	SystemdStatus   []string `json:"systemd_status"`
	SystemdRestart  []string `json:"systemd_restart"`
	SystemdMutation []string `json:"systemd_mutation"`
	DockerRestart   []string `json:"docker_restart"`
	DockerMutation  []string `json:"docker_mutation"`
}

func LoadConfig(path string) (Config, error) {
	if path == "" {
		path = DefaultConfigPath
	}
	info, err := os.Lstat(path)
	if err != nil {
		return Config{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Config{}, errors.New("broker config must be a regular non-symlink file")
	}
	if info.Mode().Perm()&0077 != 0 {
		return Config{}, fmt.Errorf("broker config permissions too broad: %o", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	systemdNames := append(append(append([]string{}, cfg.SystemdStatus...), cfg.SystemdRestart...), cfg.SystemdMutation...)
	for _, name := range systemdNames {
		if !validUnit(name) {
			return Config{}, fmt.Errorf("invalid systemd unit %q", name)
		}
	}
	dockerNames := append(append([]string{}, cfg.DockerRestart...), cfg.DockerMutation...)
	for _, name := range dockerNames {
		if !validContainer(name) {
			return Config{}, fmt.Errorf("invalid docker container %q", name)
		}
	}
	return cfg, nil
}

func Run(ctx context.Context, cfg Config, family string, args []string) ([]byte, error) {
	var bin string
	switch family {
	case "systemctl":
		if err := validateSystemctl(cfg, args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/systemctl"
	case "journalctl":
		if err := validateJournalctl(cfg, args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/journalctl"
	case "docker":
		if err := validateDocker(cfg, args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/docker"
	case "systemd-run":
		if err := validateSystemdRun(args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/systemd-run"
	default:
		return nil, fmt.Errorf("unsupported broker family %q", family)
	}
	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(child, bin, args...)
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C.UTF-8", "LC_ALL=C.UTF-8",
	}
	var out limitedBuffer
	out.limit = maxOutputBytes
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if child.Err() != nil {
		return out.Bytes(), child.Err()
	}
	if out.truncated {
		return out.Bytes(), errors.New("broker output exceeded limit")
	}
	return out.Bytes(), err
}

func validateSystemctl(cfg Config, args []string) error {
	if len(args) == 0 {
		return errors.New("missing systemctl operation")
	}
	switch args[0] {
	case "start", "stop", "restart":
		if len(args) != 2 || !validUnit(args[1]) {
			return errors.New("systemd mutation not allowlisted")
		}
		allowed := contains(cfg.SystemdMutation, args[1]) || (args[0] == "restart" && contains(cfg.SystemdRestart, args[1]))
		if !allowed {
			return errors.New("systemd mutation not allowlisted")
		}
		if args[1] == "mcpshka.service" {
			return errors.New("mcpshka.service mutation reserved for guarded updater")
		}
		return nil
	case "is-active", "is-enabled":
		if len(args) != 2 || !validUnit(args[1]) || !contains(cfg.SystemdStatus, args[1]) {
			return errors.New("systemd status unit not allowlisted")
		}
		return nil
	case "show":
		if len(args) != 4 || args[1] != "--no-pager" || !strings.HasPrefix(args[2], "--property=") {
			return errors.New("unsupported systemctl show form")
		}
		if !safeSystemdProperties(strings.TrimPrefix(args[2], "--property=")) {
			return errors.New("unsafe systemctl property request")
		}
		if !validUnit(args[3]) || !contains(cfg.SystemdStatus, args[3]) {
			return errors.New("systemd status unit not allowlisted")
		}
		return nil
	default:
		return fmt.Errorf("unsupported systemctl operation %q", args[0])
	}
}

var allowedSystemdProperties = map[string]bool{
	"Id": true, "Requires": true, "Wants": true, "After": true, "Before": true,
	"LoadState": true, "ActiveState": true, "SubState": true, "UnitFileState": true,
	"MainPID": true, "NRestarts": true, "ExecMainStatus": true, "ExecMainCode": true,
	"Result": true, "StatusText": true,
}

func safeSystemdProperties(raw string) bool {
	parts := strings.Split(raw, ",")
	if len(parts) == 0 || len(parts) > 32 {
		return false
	}
	for _, p := range parts {
		if !allowedSystemdProperties[p] {
			return false
		}
	}
	return true
}

func validateJournalctl(cfg Config, args []string) error {
	unit := ""
	seenCursor := false
	seenSince := false
	for _, arg := range args {
		switch {
		case arg == "--no-pager", arg == "--show-cursor":
		case arg == "--output=short-iso-precise":
		case strings.HasPrefix(arg, "--unit="):
			if unit != "" {
				return errors.New("duplicate journal unit")
			}
			unit = strings.TrimPrefix(arg, "--unit=")
		case strings.HasPrefix(arg, "--since=@"):
			if seenSince || seenCursor {
				return errors.New("invalid journal time/cursor combination")
			}
			seenSince = true
			if _, err := strconv.ParseInt(strings.TrimPrefix(arg, "--since=@"), 10, 64); err != nil {
				return errors.New("invalid journal since")
			}
		case strings.HasPrefix(arg, "--lines="):
			n, err := strconv.Atoi(strings.TrimPrefix(arg, "--lines="))
			if err != nil || n < 1 || n > 500 {
				return errors.New("invalid journal lines")
			}
		case strings.HasPrefix(arg, "--after-cursor="):
			if seenSince || seenCursor {
				return errors.New("invalid journal time/cursor combination")
			}
			seenCursor = true
			v := strings.TrimPrefix(arg, "--after-cursor=")
			if v == "" || len(v) > 1024 || strings.ContainsAny(v, "\x00\r\n") {
				return errors.New("invalid journal cursor")
			}
		default:
			return fmt.Errorf("unsupported journal argument %q", arg)
		}
	}
	if !validUnit(unit) || !contains(cfg.SystemdStatus, unit) {
		return errors.New("journal unit not allowlisted")
	}
	return nil
}

func validateDocker(cfg Config, args []string) error {
	if len(args) == 0 {
		return errors.New("missing docker operation")
	}
	switch args[0] {
	case "ps":
		if len(args) == 5 && args[1] == "-a" && args[2] == "--no-trunc" && args[3] == "--format" && args[4] == "{{json .}}" {
			return nil
		}
	case "inspect":
		if len(args) == 4 && args[1] == "--format" && validContainer(args[3]) && safeDockerTemplate(args[2]) {
			return nil
		}
	case "stats":
		if len(args) == 5 && args[1] == "--no-stream" && args[2] == "--format" && args[3] == "{{json .}}" && validContainer(args[4]) {
			return nil
		}
	case "logs":
		if len(args) == 6 && args[1] == "--since" && validDurationSeconds(args[2]) &&
			args[3] == "--tail" && validTail(args[4]) && validContainer(args[5]) {
			return nil
		}
	case "start":
		if len(args) == 2 && validContainer(args[1]) && contains(cfg.DockerMutation, args[1]) {
			return nil
		}
	case "stop", "restart":
		if len(args) == 4 && args[1] == "--time" && args[2] == "10" && validContainer(args[3]) {
			allowed := contains(cfg.DockerMutation, args[3]) || (args[0] == "restart" && contains(cfg.DockerRestart, args[3]))
			if allowed {
				return nil
			}
		}
	}
	return fmt.Errorf("unsupported docker arguments: %q", args)
}

func validateSystemdRun(args []string) error {
	if len(args) < 7 {
		return errors.New("unsupported systemd-run form")
	}
	if !strings.HasPrefix(args[0], "--unit=") ||
		args[1] != "--collect" ||
		args[2] != "--no-block" ||
		args[3] != "--property=Type=oneshot" ||
		args[5] != "--property=UMask=0077" {
		return errors.New("unsupported systemd-run form")
	}

	unit := strings.TrimPrefix(args[0], "--unit=")
	helper := args[6]
	switch helper {
	case "/root/repos/mcpshka/packaging/native/install-broker.sh":
		if len(args) != 7 ||
			args[4] != "--property=TimeoutStartSec=90s" ||
			!validTransientUnit(unit, "mcpshka-broker-install-") {
			return errors.New("unsupported broker installer transient")
		}
		return nil
	case "/root/repos/mcpshka/packaging/native/self-deploy.sh":
		if len(args) != 13 ||
			args[4] != "--property=TimeoutStartSec=120s" ||
			args[7] != "deploy" {
			return errors.New("unsupported self-deploy transient")
		}
		id := args[8]
		if !validTransientID(id) || unit != "mcpshka-deploy-"+id {
			return errors.New("invalid self-deploy identity")
		}
		candidate := filepath.Clean(args[9])
		if filepath.Dir(candidate) != "/root/repos/mcpshka/bin" ||
			!strings.HasPrefix(filepath.Base(candidate), "mcpshka-") ||
			!strings.HasSuffix(filepath.Base(candidate), ".candidate") {
			return errors.New("invalid self-deploy candidate")
		}
		if !validBareVersion(args[10]) || !validBareVersion(args[11]) {
			return errors.New("invalid self-deploy version")
		}
		if filepath.Clean(args[12]) != "/var/lib/mcpshka/deploys/"+id+".json" {
			return errors.New("invalid self-deploy status path")
		}
		return nil
	case "/root/repos/mcpshka/packaging/native/migrate-service-user.sh":
		if len(args) != 9 || args[4] != "--property=TimeoutStartSec=120s" {
			return errors.New("unsupported service-user migration transient")
		}
		id := args[8]
		if !validTransientID(id) {
			return errors.New("invalid service-user migration identity")
		}
		switch args[7] {
		case "apply":
			if unit != "mcpshka-user-migrate-"+id {
				return errors.New("invalid service-user migration identity")
			}
		case "rollback":
			if unit != "mcpshka-user-rollback-"+id {
				return errors.New("invalid service-user rollback identity")
			}
		default:
			return errors.New("unsupported service-user migration mode")
		}
		return nil
	default:
		return errors.New("unsupported systemd-run helper")
	}
}

func validTransientUnit(unit, prefix string) bool {
	if !strings.HasPrefix(unit, prefix) {
		return false
	}
	return validTransientID(strings.TrimPrefix(unit, prefix))
}

func validTransientID(id string) bool {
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

func validBareVersion(v string) bool {
	if v == "" || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

func safeDockerTemplate(v string) bool {
	switch v {
	case "{{json .State}}":
		return true
	case "{{json .Id}}\n{{json .Config.Image}}\n{{json .HostConfig.RestartPolicy.Name}}\n{{json .Config.Labels}}\n{{json .NetworkSettings.Networks}}\n{{json .Mounts}}":
		return true
	default:
		return false
	}
}

func validDurationSeconds(v string) bool {
	if !strings.HasSuffix(v, "s") {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(v, "s"))
	return err == nil && n >= 1 && n <= 86400
}

func validTail(v string) bool {
	n, err := strconv.Atoi(v)
	return err == nil && n >= 1 && n <= 500
}

func validUnit(name string) bool {
	if len(name) < len("a.service") || len(name) > 128 ||
		!strings.HasSuffix(name, ".service") || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '@' || r == '_' ||
			r == '-' || r == '.' || r == ':' {
			continue
		}
		return false
	}
	return true
}

func validContainer(name string) bool {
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

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	if n > remaining {
		b.truncated = true
	}
	return n, nil
}

func (b *limitedBuffer) Bytes() []byte {
	return append([]byte(nil), b.buf.Bytes()...)
}

func ConfigPathFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("MCPSHKA_BROKER_CONFIG")); v != "" {
		return filepath.Clean(v)
	}
	return DefaultConfigPath
}
