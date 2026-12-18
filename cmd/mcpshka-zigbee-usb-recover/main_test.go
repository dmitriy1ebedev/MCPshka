//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sample = "/dev/serial/by-id/usb-SONOFF_fixture-if00-port0"

func fixture(t *testing.T) *snapshot {
	t.Helper()
	var x snapshot
	raw := `{"Id":"` + strings.Repeat("a", 64) + `","Name":"/zigbee2mqtt","State":{"Status":"exited","Running":false,"Restarting":false,"Paused":false,"Dead":false,"ExitCode":1,"FinishedAt":"2026-12-12T05:14:28.595Z","Error":"error gathering device information while adding custom device \"` + sample + `\": no such file or directory"},"HostConfig":{"Devices":[{"PathOnHost":"` + sample + `","PathInContainer":"/dev/ttyUSB0","CgroupPermissions":"rwm"}],"RestartPolicy":{"Name":"unless-stopped"}}}`
	if err := json.Unmarshal([]byte(raw), &x); err != nil {
		t.Fatal(err)
	}
	return &x
}
func testcase(t *testing.T, modify func(*snapshot), late string, result string, count int) {
	t.Helper()
	first, last := fixture(t), fixture(t)
	if modify != nil {
		modify(first)
	}
	reads, checks, pauses, calls, claims := 0, 0, 0, 0, 0
	got := recoverDevice(sample, ops{
		adapter: func() string {
			checks++
			switch {
			case late == "missing":
				return ""
			case late == "changed" && checks > 1:
				return "B"
			case late == "unplug" && checks > 2:
				return ""
			}
			return "A"
		},
		inspect: func() *snapshot {
			reads++
			if reads == 1 {
				return first
			}
			if late == "replace" {
				last.ID = strings.Repeat("b", 64)
			}
			if late == "gap" {
				return nil
			}
			return last
		},
		paused: func() bool { pauses++; return late == "pause" || late == "latepause" && pauses > 1 },
		claim: func(key string) (bool, error) {
			claims++
			if len(key) != 64 {
				t.Fatal("unhashed receipt")
			}
			if late == "ledger" {
				return false, errors.New("disk")
			}
			return late != "replay", nil
		},
		start: func(id string) error {
			calls++
			if id != first.ID {
				t.Fatal("unbound container")
			}
			if late == "lost" {
				return errors.New("unknown")
			}
			return nil
		},
		settle: func() {},
	})
	if got != result || calls != count {
		t.Errorf("got %s starts=%d; want %s starts=%d", got, calls, result, count)
	}
	if count == 1 && claims != 1 {
		t.Fatal("start must follow single reservation")
	}
}
func TestRecoveryDecisions(t *testing.T) {
	yes := true
	for _, c := range []struct {
		name, late, result string
		modify             func(*snapshot)
		count              int
	}{
		{"exact returned device", "", "START_SUBMITTED", nil, 1},
		{"healthy container", "", "NO_ACTION", func(s *snapshot) { s.State.Running = &yes }, 0},
		{"intentional ordinary stop", "", "NO_ACTION", func(s *snapshot) { s.State.Error = "" }, 0},
		{"different failure", "", "NO_ACTION", func(s *snapshot) { s.State.Error = "permission denied" }, 0},
		{"unproven status", "", "NO_ACTION", func(s *snapshot) { s.State.Dead = nil }, 0},
		{"other mapping", "", "NO_ACTION", func(s *snapshot) { s.Host.Devices[0].Source = "/dev/ttyUSB1" }, 0},
		{"policy disabled", "", "NO_ACTION", func(s *snapshot) { s.Host.Policy.Name = "no" }, 0},
		{"device absent", "missing", "WAIT_ADAPTER", nil, 0},
		{"changed device generation", "changed", "WAIT_ADAPTER", nil, 0},
		{"disconnect at last check", "unplug", "WAIT_ADAPTER", nil, 0},
		{"maintenance", "pause", "MAINTENANCE", nil, 0},
		{"late maintenance", "latepause", "MAINTENANCE", nil, 0},
		{"container replaced", "replace", "CHANGED", nil, 0},
		{"lost inspection", "gap", "CHANGED", nil, 0},
		{"lost start response", "lost", "START_UNKNOWN", nil, 1},
		{"already reserved", "replay", "ALREADY_CLAIMED", nil, 0},
		{"persistence failed", "ledger", "OBSERVATION_HOLD", nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) { testcase(t, c.modify, c.late, c.result, c.count) })
	}
}
func TestDurableReceiptAndCooldown(t *testing.T) {
	d := t.TempDir()
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if ok, e := claimEpisode(d, a); e != nil || !ok {
		t.Fatalf("first: %t %v", ok, e)
	}
	if ok, e := claimEpisode(d, b); e != nil || ok {
		t.Fatalf("cooldown: %t %v", ok, e)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(d, "attempt-"+a), old, old); err != nil {
		t.Fatal(err)
	}
	if ok, e := claimEpisode(d, a); e != nil || ok {
		t.Fatalf("replayed: %t %v", ok, e)
	}
	if ok, e := claimEpisode(d, b); e != nil || !ok {
		t.Fatalf("fresh episode: %t %v", ok, e)
	}
}
func TestDanglingMaintenanceMarker(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pause")
	if present, e := marker(p); e != nil || present {
		t.Fatalf("absent: %t %v", present, e)
	}
	if err := os.Symlink("absent", p); err != nil {
		t.Fatal(err)
	}
	if present, e := marker(p); e != nil || !present {
		t.Fatalf("dangling: %t %v", present, e)
	}
}
func TestWiring(t *testing.T) {
	dir := filepath.Join("..", "..", "packaging", "systemd", "zigbee-usb-event")
	unit, err := os.ReadFile(filepath.Join(dir, "mcpshka-zigbee-usb-event-recover.service"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"After=docker.service", "Requisite=docker.service", "WantedBy=docker.service", "Type=oneshot", "ConditionPathExists=!/etc/mcpshka/zigbee-usb-event/maintenance"} {
		if !strings.Contains(string(unit), part) {
			t.Errorf("missing %s", part)
		}
	}
	if strings.Contains(string(unit), "Restart=") || strings.Contains(string(unit), "Wants=docker.service") {
		t.Fatal("competing restart loop or starts Docker")
	}
	rule, err := os.ReadFile(filepath.Join(dir, "99-mcpshka-zigbee-usb-event.rules.in"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`ACTION=="add"`, `ENV{ID_SERIAL_SHORT}=="@SONOFF_SERIAL@"`, `ENV{SYSTEMD_WANTS}+="mcpshka-zigbee-usb-event-recover.service"`} {
		if !strings.Contains(string(rule), part) {
			t.Errorf("missing %s", part)
		}
	}
	if strings.Contains(string(rule), "RUN+=") {
		t.Fatal("udev must not run Docker directly")
	}
}
