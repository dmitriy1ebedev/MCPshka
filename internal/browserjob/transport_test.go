package browserjob

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/heavyqueue"
)

const transportID = "0123456789abcdef"

// TempDir permissions vary with the runner's umask. The real broker
// requires an exact 0700 directory; construct the same shape explicitly.
func privateBrowserFixture(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTransportRejectsNonPrivateStateDir(t *testing.T) {
	dir := privateBrowserFixture(t)
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	tr := Transport{StateDir: dir, Exec: func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("exposed state reached systemd")
		return nil, nil
	}}
	_, err := tr.Dispatch(context.Background(), []string{"start", transportID, strings.Repeat("a", 64), "40"})
	if err == nil || !strings.Contains(err.Error(), "unsafe browser transport state directory") {
		t.Fatalf("expected private-directory rejection, got %v", err)
	}
}

func TestTransportRejectsArbitraryCommands(t *testing.T) {
	tr := Transport{StateDir: privateBrowserFixture(t), Exec: func(context.Context, string, ...string) ([]byte, error) {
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
	dir := privateBrowserFixture(t)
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
	tr := Transport{StateDir: privateBrowserFixture(t), Exec: func(context.Context, string, ...string) ([]byte, error) {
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
	dir := privateBrowserFixture(t)
	group := "/system.slice/mcpshka.service"
	stops := 0
	tr := Transport{StateDir: dir, Exec: func(_ context.Context, bin string, args ...string) ([]byte, error) {
		if bin == "/usr/bin/systemd-run" {
			return nil, nil
		}
		if args[0] == "show" {
			return []byte(observedProperties(group, transportInvocation, "active", "running", "success", "0")), nil
		}
		if strings.Join(args, " ") != "stop "+unitFor(transportID) {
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
	dir := privateBrowserFixture(t)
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
	dir := privateBrowserFixture(t)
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
	dir := privateBrowserFixture(t)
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

func TestTransportOnlyOneActiveThroughLostStartAndCancel(t *testing.T) {
	dir := privateBrowserFixture(t)
	populated := true
	stopLost := true
	visible := true
	starts := 0
	tr := Transport{
		StateDir: dir,
		Exec: func(_ context.Context, bin string, args ...string) ([]byte, error) {
			if bin == "/usr/bin/systemd-run" {
				starts++
				return nil, errors.New("lost start response")
			}
			if args[0] == "show" {
				if !visible {
					return nil, errors.New("unit not found")
				}
				return []byte(observedProperties(cgroupFor(transportID), transportInvocation, "active", "running", "success", "0")), nil
			}
			if args[0] != "stop" || len(args) != 2 || args[1] != unitFor(transportID) {
				t.Fatalf("incorrect cancel: %v", args)
			}
			if _, err := os.Stat(filepath.Join(dir, transportID+".stop-intent")); err != nil {
				t.Fatal("sent stop before persisting intent")
			}
			if stopLost {
				return nil, errors.New("lost stop response")
			}
			return nil, nil
		},
		populated: func(string) (bool, bool) { return populated, true },
	}
	ctx := context.Background()
	check := func(want string, released bool, args ...string) {
		t.Helper()
		got, err := tr.Dispatch(ctx, args)
		if err != nil || got.State != want || got.ResourcesReleased != released {
			t.Fatalf("expected %s, got %+v %v", want, got, err)
		}
	}
	pin := strings.Repeat("a", 64)
	check("start_unverified", false, "start", transportID, pin, "40")
	other := "1123456789abcdef"
	check("busy", false, "start", other, pin, "40")
	check("busy", true, "status", other)
	check("cancel_unverified", false, "cancel", transportID)
	visible, populated = false, false
	check("unknown", false, "status", transportID)
	check("busy", false, "start", "2123456789abcdef", pin, "40")
	visible, populated, stopLost = true, true, false
	check("cancelling", false, "cancel", transportID)
	visible = false
	check("cancelling", false, "status", transportID)
	populated = false
	check("cancelled", true, "status", transportID)
	check("busy", false, "start", other, pin, "40") // Old rejected ID cannot run.
	check("start_unverified", false, "start", "3123456789abcdef", pin, "40")
	if starts != 2 {
		t.Fatalf("expected original and one fresh start, got %d", starts)
	}
}

func TestTransportFastExitRequiresPinnedSystemdIdentity(t *testing.T) {
	dir := privateBrowserFixture(t)
	pin := strings.Repeat("a", 64)
	description := pinnedDescription(transportID, strings.Repeat("b", 64))
	tr := Transport{
		StateDir: dir,
		Exec: func(_ context.Context, bin string, args ...string) ([]byte, error) {
			if bin == "/usr/bin/systemd-run" {
				return nil, nil
			}
			return []byte(observedProperties("", transportInvocation, "active", "exited", "success", "0") +
				"Description=" + description + "\nSlice=" + heavyqueue.HeavySlice + "\n"), nil
		},
		populated: func(string) (bool, bool) { return false, true },
	}
	ctx := context.Background()
	if _, err := tr.Dispatch(ctx, []string{"start", transportID, pin, "40"}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"unknown", "done"} {
		if i == 1 {
			description = pinnedDescription(transportID, pin)
		}
		got, err := tr.Dispatch(ctx, []string{"status", transportID})
		if err != nil || got.State != want || got.ResourcesReleased != (want == "done") {
			t.Fatalf("expected %s, got %+v %v", want, got, err)
		}
	}
}
