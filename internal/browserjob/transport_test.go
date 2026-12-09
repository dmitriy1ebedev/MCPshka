package browserjob

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const transportID = "0123456789abcdef"

func TestTransportRejectsArbitraryCommands(t *testing.T) {
	tr := Transport{StateDir: t.TempDir(), Exec: func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("invalid request reached systemd")
		return nil, nil
	}}
	for _, args := range [][]string{
		{"start", transportID, strings.Repeat("a", 64), "40", "/bin/sh"},
		{"start", transportID, strings.Repeat("a", 64), "+40"},
		{"cancel", "../sshd"},
		{"status", "--all"},
		{"stop", transportID},
	} {
		if _, err := tr.Dispatch(context.Background(), args); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestTransportDoesNotReplayUncertainStart(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	run := func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin != "/usr/bin/systemd-run" || !strings.Contains(strings.Join(args, " "), "--unit="+unitFor(transportID)) {
			t.Fatalf("unexpected command: %s %v", bin, args)
		}
		calls++
		return nil, errors.New("reply lost")
	}
	args := []string{"start", transportID, strings.Repeat("a", 64), "40"}
	if got, err := (Transport{StateDir: dir, Exec: run}).Dispatch(context.Background(), args); err != nil || got.State != "start_unverified" {
		t.Fatalf("unexpected first start: %+v %v", got, err)
	}
	if got, err := (Transport{StateDir: dir, Exec: run}).Dispatch(context.Background(), args); err != nil || got.State != "start_unverified" || calls != 1 {
		t.Fatalf("uncertain start replayed: %+v %v, calls=%d", got, err, calls)
	}
	args[2] = strings.Repeat("b", 64)
	if _, err := (Transport{StateDir: dir, Exec: run}).Dispatch(context.Background(), args); err == nil {
		t.Fatal("same job id accepted with different input")
	}
}

func TestTransportDoesNotTouchUnrecordedUnit(t *testing.T) {
	tr := Transport{StateDir: t.TempDir(), Exec: func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("unknown id reached systemd")
		return nil, nil
	}}
	for _, verb := range []string{"status", "cancel"} {
		if got, err := tr.Dispatch(context.Background(), []string{verb, transportID}); err != nil || got.State != "unknown" || got.ResourcesReleased {
			t.Fatalf("%s: %+v %v", verb, got, err)
		}
	}
}

func TestTransportCancelsOnlyRecordedSibling(t *testing.T) {
	dir := t.TempDir()
	group := "/system.slice/mcpshka.service"
	stops := 0
	tr := Transport{StateDir: dir, Exec: func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin == "/usr/bin/systemd-run" {
			return nil, nil
		}
		if args[0] == "show" {
			return []byte("LoadState=loaded\nActiveState=active\nSubState=running\nControlGroup=" + group + "\n"), nil
		}
		if strings.Join(args, " ") != "stop --no-block "+unitFor(transportID) {
			t.Fatalf("unexpected stop: %v", args)
		}
		stops++
		return nil, nil
	}}
	if _, err := tr.Dispatch(context.Background(), []string{"start", transportID, strings.Repeat("a", 64), "40"}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"unknown", "cancelling"} {
		if i == 1 {
			group = cgroupFor(transportID)
		}
		got, err := tr.Dispatch(context.Background(), []string{"cancel", transportID})
		if err != nil || got.State != want || got.ResourcesReleased {
			t.Fatalf("cancel: %+v %v", got, err)
		}
	}
	if stops != 1 {
		t.Fatalf("unexpected stops: %d", stops)
	}
}

func TestTransportRefusesIncompleteFence(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, transportID), nil, 0600); err != nil {
		t.Fatal(err)
	}
	tr := Transport{StateDir: dir, Exec: func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("incomplete fence reached systemd")
		return nil, nil
	}}
	for _, verb := range []string{"status", "cancel"} {
		if _, err := tr.Dispatch(context.Background(), []string{verb, transportID}); err == nil {
			t.Fatalf("%s accepted an incomplete fence", verb)
		}
	}
}
