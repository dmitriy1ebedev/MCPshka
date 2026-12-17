package stalepermit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
)

func TestLegacyPermitAge(t *testing.T) {
	boot := "433f15c2-05e7-40dd-855e-d82b4c8d7e7f"
	i := permitrecord.Identity{BootID: boot, InvocationID: strings.Repeat("e", 32), Cgroup: "/system.slice/mcpshka-executor-" + strings.Repeat("d", 32) + ".service", CgroupDevice: 1, CgroupInode: 2, PID: 3, StartTicks: 100}
	s := permitrecord.Snapshot{Launches: []permitrecord.Launch{{ID: strings.Repeat("d", 32), Identity: &i}}}
	for _, tc := range []struct {
		uptime        time.Duration
		ticks         uint64
		oldBoot, want bool
	}{
		{2 * time.Hour, 100, false, true}, {time.Hour + time.Second, 1, false, false}, {time.Hour + 3*time.Second, 1, false, true}, {time.Hour, 100, false, false}, {time.Hour, 100, true, false}, {2 * time.Hour, 100, true, true}, {2 * time.Hour, 720000, false, false}, {2 * time.Hour, ^uint64(0), false, false},
	} {
		i.StartTicks = tc.ticks
		i.BootID = boot
		if tc.oldBoot {
			i.BootID = "533f15c2-05e7-40dd-855e-d82b4c8d7e7f"
		}
		if got := legacyPermitAge(s, boot, tc.uptime); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	if legacyPermitAge(permitrecord.Snapshot{}, boot, 2*time.Hour) {
		t.Fatal("missing timestamp guessed")
	}
}
func TestStaleUnitRefusesLiveAndMalformedEvidence(t *testing.T) {
	raw := "LoadState=not-found\nActiveState=inactive\nMainPID=0\nInvocationID=\nControlGroup=\nRestart=no\nKillMode=control-group\n"
	if !staleUnitInactive(raw, strings.Repeat("d", 32)) {
		t.Fatal("absent unit refused")
	}
	for _, bad := range []string{strings.Replace(raw, "inactive", "activating", 1), strings.Replace(raw, "MainPID=0", "MainPID=42", 1), strings.Replace(raw, "Restart=no", "Restart=always", 1), raw + "MainPID=0\n", ""} {
		if staleUnitInactive(bad, strings.Repeat("d", 32)) {
			t.Fatal("unsafe unit accepted", bad)
		}
	}
}

func TestNoStalePermitProcesses(t *testing.T) {
	permit, launch := strings.Repeat("a", 32), strings.Repeat("d", 32)
	for _, kind := range []string{"absent", "argv-permit", "argv-launch", "cgroup-descendant", "large-plan", "oversized-cmdline", "unreadable"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			pid := filepath.Join(root, "123")
			if err := os.Mkdir(pid, 0700); err != nil {
				t.Fatal(err)
			}
			cmd := []byte("unrelated\x00argument\x00")
			cg := []byte("0::/unrelated.service\n")
			wantHold := false
			switch kind {
			case "argv-permit":
				cmd = append([]byte("worker\x00"), []byte(permit+"\x00")...)
				wantHold = true
			case "argv-launch":
				cmd = []byte("worker\x00" + launch + "\x00")
				wantHold = true
			case "cgroup-descendant":
				cg = []byte("0::/system.slice/mcpshka-executor-" + launch + ".service/child\n")
				wantHold = true
			case "large-plan":
				cmd = []byte("worker\x00" + strings.Repeat("x", 16384) + "\x00")
			case "oversized-cmdline":
				cmd = []byte(strings.Repeat("x", 65537))
				wantHold = true
			case "unreadable":
				wantHold = true
			}
			if err := os.WriteFile(filepath.Join(pid, "cmdline"), cmd, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pid, "cgroup"), cg, 0600); err != nil {
				t.Fatal(err)
			}
			if kind == "unreadable" {
				if os.Geteuid() == 0 {
					t.Skip("permission fixture requires service user")
				}
				if err := os.Chmod(filepath.Join(pid, "cgroup"), 0000); err != nil {
					t.Fatal(err)
				}
			}
			err := noStalePermitProcesses(context.Background(), root, permit, map[string]bool{launch: true})
			if errors.Is(err, failure.ErrHold) != wantHold || err != nil && !wantHold {
				t.Fatal(kind, err)
			}
		})
	}
}
