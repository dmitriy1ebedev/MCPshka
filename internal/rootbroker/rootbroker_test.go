package rootbroker

import (
	"os"
	"path/filepath"
	"testing"
)

func testConfig() Config {
	return Config{
		SystemdStatus:   []string{"mcpshka.service", "ssh.service", "cron.service"},
		SystemdRestart:  []string{"cron.service"},
		SystemdMutation: []string{"ssh.service"},
		DockerRestart:   []string{"mosquitto"},
		DockerMutation:  []string{"homeassistant"},
	}
}

func TestSystemctlValidation(t *testing.T) {
	cfg := testConfig()
	ok := [][]string{
		{"show", "--no-pager", "--property=Id,ActiveState,SubState", "mcpshka.service"},
		{"is-active", "mcpshka.service"},
		{"restart", "ssh.service"},
		{"restart", "cron.service"},
	}
	for _, args := range ok {
		if err := validateSystemctl(cfg, args); err != nil {
			t.Fatalf("accepted form rejected %v: %v", args, err)
		}
	}
	bad := [][]string{
		{"show", "--no-pager", "--property=Environment", "mcpshka.service"},
		{"show-environment"},
		{"restart", "mcpshka.service"},
		{"restart", "unlisted.service"},
		{"stop", "cron.service"},
		{"cat", "/etc/mcpshka/auth.json"},
	}
	for _, args := range bad {
		if err := validateSystemctl(cfg, args); err == nil {
			t.Fatalf("unsafe form accepted: %v", args)
		}
	}
}

func TestJournalValidation(t *testing.T) {
	cfg := testConfig()
	if err := validateJournalctl(cfg, []string{
		"--no-pager", "--output=short-iso-precise", "--unit=ssh.service", "--since=@123", "--lines=10",
	}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--unit=unlisted.service", "--lines=10"},
		{"--unit=ssh.service", "--lines=501"},
		{"--unit=ssh.service", "--output=json"},
		{"--unit=ssh.service", "--since=yesterday"},
	} {
		if err := validateJournalctl(cfg, args); err == nil {
			t.Fatalf("unsafe journal form accepted: %v", args)
		}
	}
}

func TestDockerValidation(t *testing.T) {
	cfg := testConfig()
	ok := [][]string{
		{"ps", "-a", "--no-trunc", "--format", "{{json .}}"},
		{"inspect", "--format", "{{json .State}}", "homeassistant"},
		{"stats", "--no-stream", "--format", "{{json .}}", "homeassistant"},
		{"logs", "--since", "60s", "--tail", "10", "homeassistant"},
		{"start", "homeassistant"},
		{"restart", "--time", "10", "homeassistant"},
		{"restart", "--time", "10", "mosquitto"},
	}
	for _, args := range ok {
		if err := validateDocker(cfg, args); err != nil {
			t.Fatalf("accepted docker form rejected %v: %v", args, err)
		}
	}
	bad := [][]string{
		{"run", "--privileged", "alpine"},
		{"exec", "homeassistant", "sh"},
		{"start", "mosquitto"},
		{"stop", "--time", "10", "mosquitto"},
		{"inspect", "--format", "{{json .Config.Env}}", "homeassistant"},
		{"restart", "--time", "0", "homeassistant"},
	}
	for _, args := range bad {
		if err := validateDocker(cfg, args); err == nil {
			t.Fatalf("unsafe docker form accepted: %v", args)
		}
	}
}

func TestLoadConfigRejectsBroadPermissionsAndSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broker.json")
	data := []byte(`{"systemd_status":["mcpshka.service"],"systemd_mutation":[],"docker_mutation":[]}`)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("broad config permissions accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(link); err == nil {
		t.Fatal("symlink config accepted")
	}
}
