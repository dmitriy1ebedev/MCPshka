package brokerintegration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/failure"
	"mcpshka/internal/statestore"
)

func TestSealedModulePrepareReportsPendingFence(t *testing.T) {
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := statestore.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := executor.New(db)
	p := executor.Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	id := strings.Repeat("d", 32)
	identity := executor.Identity{BootID: "433f15c2-05e7-40dd-855e-d82b4c8d7e7f", InvocationID: strings.Repeat("f", 32), Cgroup: "/system.slice/mcpshka-executor-" + id + ".service", CgroupDevice: 1, CgroupInode: 2, PID: 3, StartTicks: 4}
	for _, err := range []error{c.Create(p), c.Reserve(ctx, p, id), c.Register(ctx, p, id, identity)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	m := executor.Manifest{Pin: p, Purpose: executor.ModuleTestPurpose, Runs: map[string]executor.RunSpec{id: {}}}
	check := func(want string) {
		t.Helper()
		raw, err := sealedModulePrepareState(ctx, c, m, id)
		if err != nil {
			t.Fatal(err)
		}
		var state PrepareState
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		if state.State != "SEALED" || state.PermitID != p.PermitID || state.LaunchID != id || state.NextAction != want || state.Executor == nil || state.Executor.NextAction != want {
			t.Fatalf("prepare status: %s", raw)
		}
	}
	check("")
	result, _ := json.Marshal(executor.ExecutionResult{Pin: p, LaunchID: id, Identity: identity, ObservedAt: time.Now().UTC(), State: "EXITED_UNFENCED", Trust: "UNTRUSTED"})
	if ok, err := db.PutIfAbsent("executor/results/"+p.PermitID+".json", result); err != nil || !ok {
		t.Fatalf("record: %v", err)
	}
	check("canary-fence " + p.PermitID + " " + id)
	if err := c.Fence(ctx, p, prepareStatusFence{}); err != nil {
		t.Fatal(err)
	}
	check("")
}

type prepareStatusFence struct{}

func (prepareStatusFence) StopAndVerify(context.Context, string, executor.Identity) error { return nil }

func TestPrepareUnitStatus(t *testing.T) {
	for _, tc := range []struct{ name, props, want string }{
		{"running", "LoadState=loaded\nActiveState=active\nSubState=running\nResult=success\nExecMainStatus=0", "PREPARING"},
		{"queued", "LoadState=loaded\nActiveState=activating\nSubState=start\nResult=success\nExecMainStatus=0", "PREPARING"},
		{"failed", "LoadState=loaded\nActiveState=failed\nSubState=failed\nResult=exit-code\nExecMainStatus=1", "FAILED"},
		{"timeout", "LoadState=loaded\nActiveState=failed\nSubState=failed\nResult=timeout\nExecMainStatus=0", "FAILED"},
		{"exited", "LoadState=loaded\nActiveState=inactive\nSubState=dead\nResult=success\nExecMainStatus=0", "FAILED"},
		{"retained", "LoadState=loaded\nActiveState=active\nSubState=exited\nResult=success\nExecMainStatus=0", "FAILED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, found, err := ReadPrepareUnit(PrepareState{State: "PREPARING"}, "2", []byte(tc.props))
			if err != nil || !found || out.State != tc.want {
				t.Fatalf("state %+v found %v err %v", out, found, err)
			}
			if tc.want == "FAILED" && (out.Reason == "" || !strings.Contains(out.NextAction, "attempt 3")) {
				t.Fatalf("missing recovery: %+v", out)
			}
		})
	}
	out, found, err := ReadPrepareUnit(PrepareState{State: "PREPARING"}, "1", []byte("LoadState=not-found\nActiveState=inactive"))
	if err != nil || found || out.State != "PREPARING" {
		t.Fatalf("absent: %+v %v %v", out, found, err)
	}
	if _, _, err := ReadPrepareUnit(PrepareState{}, "1", []byte("garbage")); err == nil {
		t.Fatal("malformed status accepted")
	}
	out, _, err = ReadPrepareUnit(PrepareState{}, "9", []byte("LoadState=loaded\nActiveState=failed\nSubState=failed\nResult=/secret/token\nExecMainStatus=1"))
	if err != nil || strings.Contains(out.Reason, "secret") || strings.Contains(out.NextAction, "attempt 10") {
		t.Fatalf("unsafe result: %+v %v", out, err)
	}
}

func TestEarlierAttemptUnitsMatchLaunchedUnits(t *testing.T) {
	base := []string{"integration-gitverse-prepare", strings.Repeat("a", 32), "owner", "/root/repos/mcpshka", strings.Repeat("b", 40)}
	broker := Broker{
		ValidHex:        func(string, int) bool { return true },
		SafeOwner:       func(string) bool { return true },
		ValidRepository: func(string) bool { return true },
	}
	first, _, err := broker.AdminServiceArgs(base)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := broker.AdminServiceArgs(append(append([]string(nil), base...), "2"))
	if err != nil {
		t.Fatal(err)
	}
	got := earlierAttemptUnits(append(append([]string(nil), base...), "3"))
	if len(got) != 2 || got[0] != first+".service" || got[1] != second+".service" {
		t.Fatalf("%v vs %s %s", got, first, second)
	}
	if earlierAttemptUnits(base) != nil {
		t.Fatal("attempt 1 has no earlier units")
	}
}

func TestFailedPreparationIncludesOwnBoundedReason(t *testing.T) {
	own := "mcpshka-integration-admin-" + strings.Repeat("a", 32)
	state := failedPreparation(PrepareState{Unit: own}, "1")
	called := 0
	read := func(_ context.Context, unit string) (string, error) {
		called++
		if unit != own {
			t.Fatal("foreign unit", unit)
		}
		return "executor HOLD: admission or fencing unverified\nlease_token=private", nil
	}
	got := preparationLog(context.Background(), state, read)
	if got.State != "FAILED" || !strings.Contains(got.LogExcerpt, "admission or fencing unverified") || strings.Contains(got.LogExcerpt, "private") || !strings.Contains(got.NextAction, "project_context") || !strings.Contains(got.NextAction, "attempt 2") {
		t.Fatalf("%+v", got)
	}
	_ = preparationLog(context.Background(), PrepareState{State: "PREPARING"}, read)
	if called != 1 {
		t.Fatal("read a running/foreign unit")
	}
	got = preparationLog(context.Background(), state, func(context.Context, string) (string, error) { return "", errors.New("unavailable") })
	if !strings.Contains(got.LogError, "UNVERIFIED") {
		t.Fatal(got)
	}
}

func TestModulePrepareContextBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		timeout  time.Duration
		cancel   bool
		class    failure.Class
		sentinel error
	}{
		{"deadline", -time.Second, false, failure.Deadline, context.DeadlineExceeded},
		{"canceled", time.Minute, true, failure.Transient, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			defer cancel()
			if tc.cancel {
				cancel()
			}
			// No arguments or unit: cancellation must return before reading or dispatching.
			_, err := (Broker{}).startModulePrepare(ctx, nil, "", nil)
			e := failure.Details(err)
			if e == nil || e.Class != tc.class || e.BudgetMillis == nil || e.Deadline == "" || !errors.Is(err, tc.sentinel) || !errors.Is(err, executor.ErrHold) {
				t.Fatalf("context lost: %v", err)
			}
			if tc.cancel && *e.BudgetMillis < 59000 {
				t.Fatalf("budget lost: %v", err)
			}
		})
	}
}
