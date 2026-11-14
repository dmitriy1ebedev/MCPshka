package homeguard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverHomeUnits(t *testing.T) {
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		return []byte("docker.service loaded active running\ncontainerd.service loaded active running\nlane-api.service loaded inactive dead\nlaned.service loaded active running\nlane-exit-awg@vps.service loaded active running\nlane-deleted.service not-found inactive dead\ndnsmasq.service loaded active running\ntailscaled.service loaded active running\nevil/../../x.service loaded active running\nother.service loaded active running\n"), nil
	}
	got, err := HomeUnits(context.Background(), run)
	if err != nil || strings.Join(got, ",") != "containerd.service,dnsmasq.service,docker.service,lane-api.service,lane-exit-awg@vps.service,laned.service,tailscaled.service" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err = HomeUnits(context.Background(), func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("offline") }); err == nil {
		t.Fatal("discovery failure ignored")
	}
}
func TestInstallAndRollback(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(t.TempDir(), "backup.json")
	path := filepath.Join(root, "lane-api.service.d", "50-gateway-priority.conf")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	old := []byte("[Service]\nCPUWeight=800\n")
	if err := os.WriteFile(path, old, 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	units := "lane-api.service loaded active running\n"
	reloads := 0
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "show" {
			return []byte("CPUWeight=800\nIOWeight=700\nCPUQuotaPerSecUSec=2s\n"), nil
		}
		if args[0] == "daemon-reload" {
			reloads++
			return nil, nil
		}
		return []byte(units), nil
	}
	for range 2 {
		if err := Install(context.Background(), run, root, state, false); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "[Service]\nCPUWeight=1000\nIOWeight=1000\n" {
		t.Fatalf("%q", raw)
	}
	slice, _ := os.ReadFile(filepath.Join(root, "mcpshka-heavy.slice"))
	for _, s := range []string{"[Slice]", "CPUWeight=20", "IOWeight=10", "CPUQuota=300%"} {
		if !strings.Contains(string(slice), s) {
			t.Fatalf("slice: %q", slice)
		}
	}
	// A disappeared unit is restored without querying or mutating that unit.
	units = ""
	if err := Install(context.Background(), run, root, state, false); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != string(old) {
		t.Fatalf("removed unit not restored: %q", raw)
	}
	for range 2 {
		if err := Install(context.Background(), run, root, state, true); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ = os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(raw) != string(old) || info.Mode().Perm() != 0640 {
		t.Fatal("backup not restored")
	}
	if _, err := os.Stat(filepath.Join(root, "mcpshka-heavy.slice")); !os.IsNotExist(err) {
		t.Fatal("slice not removed")
	}
	if reloads == 0 {
		t.Fatal("missing reload")
	}
}
func TestRollbackPreservesForeignChange(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(t.TempDir(), "backup.json")
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "show" {
			return []byte("CPUWeight=800\nIOWeight=700\nCPUQuotaPerSecUSec=2s\n"), nil
		}
		return nil, nil
	}
	if err := Install(context.Background(), run, root, state, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "mcpshka-heavy.slice")
	if err := os.WriteFile(path, []byte("owner change"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Install(context.Background(), run, root, state, true); err == nil {
		t.Fatal("overwrote owner change")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "owner change" {
		t.Fatal("changed owner bytes")
	}
}
