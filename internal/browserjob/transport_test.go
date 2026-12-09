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
			return []byte(observedProperties(group, transportInvocation, "active", "running", "success", "0")), nil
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

const transportInvocation = "abcdef0123456789abcdef0123456789"

func observedProperties(group, invocation, active, sub, result, code string) string {
	return "Id=" + unitFor(transportID) + "\nTransient=yes\nInvocationID=" + invocation +
		"\nLoadState=loaded\nControlGroup=" + group +
		"\nActiveState=" + active + "\nSubState=" + sub + "\nResult=" + result + "\nExecMainCode=1\nExecMainStatus=" + code + "\n"
}

func TestTransportPersistsOnlyVerifiedTerminalReceipt(t *testing.T) {
	dir := t.TempDir()
	group := ""
	invocation := transportInvocation
	active, sub, result, code := "failed", "failed", "exit-code", "13"
	populated := false
	calls := 0
	tr := Transport{
		StateDir: dir,
		Exec: func(_ context.Context, bin string, args ...string) ([]byte, error) {
			calls++
			if bin == "/usr/bin/systemd-run" {
				return nil, nil
			}
			if args[0] != "show" {
				t.Fatalf("unexpected systemctl action: %s", args[0])
			}
			return []byte(observedProperties(group, invocation, active, sub, result, code)), nil
		},
		populated: func(string) (bool, bool) { return populated, true },
	}
	ctx := context.Background()
	if _, err := tr.Dispatch(ctx, []string{"start", transportID, strings.Repeat("a", 64), "40"}); err != nil {
		t.Fatal(err)
	}
	check := func(want string, released bool) Status {
		t.Helper()
		got, err := tr.Dispatch(ctx, []string{"status", transportID})
		if err != nil || got.State != want || got.ResourcesReleased != released {
			t.Fatalf("expected %s, got %+v %v", want, got, err)
		}
		return got
	}
	check("unknown", false) // Missing cgroup before any trusted witness.
	group, active, sub = cgroupFor(transportID), "active", "running"
	check("running", false)
	group, active, sub = "", "failed", "failed"
	invocation = strings.Repeat("b", 32)
	check("unknown", false) // Same unit name, different invocation.
	invocation = transportInvocation
	populated = true
	check("running", false) // Terminal properties do not prove child cleanup.
	populated = false
	got := check("failed", true)
	if got.ExitCode == nil || *got.ExitCode != 13 {
		t.Fatalf("lost exit status: %+v", got)
	}
	before := calls
	tr.Exec = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("terminal receipt replay unexpectedly called systemd")
		return nil, nil
	}
	check("failed", true)
	if got, err := tr.Dispatch(ctx, []string{"cancel", transportID}); err != nil || got.State != "failed" || calls != before {
		t.Fatalf("cancel changed verified terminal result: %+v %v", got, err)
	}
}

func TestTransportRejectsSymlinkReceipt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "other"), []byte(`{"state":"done","exit_code":0,"resources_released":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "other"), filepath.Join(dir, transportID+".terminal")); err != nil {
		t.Fatal(err)
	}
	tr := Transport{StateDir: dir, Exec: func(_ context.Context, bin string, _ ...string) ([]byte, error) {
		if bin != "/usr/bin/systemd-run" {
			t.Fatal("invalid receipt reached systemctl")
		}
		return nil, nil
	}}
	if _, err := tr.Dispatch(context.Background(), []string{"start", transportID, strings.Repeat("a", 64), "40"}); err != nil {
		t.Fatal(err)
	}
	if got, err := tr.Dispatch(context.Background(), []string{"status", transportID}); err == nil || got.ResourcesReleased {
		t.Fatalf("symlink was accepted as receipt: %+v %v", got, err)
	}
}
