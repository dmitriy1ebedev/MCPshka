package hostboot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOneshotRestartLoopRecovery(t *testing.T) {
	ctx := context.Background()
	p := recipes[LaneRecipe]
	r := recovery{runtime: t.TempDir(), persistent: t.TempDir()}
	journal, jobs := "", ""
	state, sub, result, job, exit, status := "inactive", "dead", "success", 0, 0, 0
	loaded := ""
	reloaded := false
	var calls []string
	appendEvent := func(id, message string) {
		journal += fmt.Sprintf("{\"UNIT\":%q,\"MESSAGE_ID\":%q,\"MESSAGE\":%q}\n", p.unit, id, message)
	}
	start := func() {
		appendEvent(startingID, "Starting route setup")
		exit++
		// The modelled unit succeeds only with the recovery drop-in loaded; no
		// host binary is run (CI runners lack /usr/bin/true, 02.12 SourceCraft).
		ok := false
		if loaded != "" {
			raw, err := os.ReadFile(loaded)
			if err != nil {
				t.Fatal(err)
			}
			ok = strings.Contains(string(raw), "Environment=LANE_GO_DISABLE=1")
		}
		if !ok {
			state, sub, result, job, status = "activating", "auto-restart", "exit-code", 7, 1
			jobs = fmt.Sprintf("8 multi-user.target start waiting\n└─ Waiting for job 7 (%s/start)\n7 %s start running\n", p.unit, p.unit)
			appendEvent(failureResultID, "Failed with result 'exit-code'")
			appendEvent(failedID, "Failed to start route setup")
			return
		}
		state, sub, result, job, status = "active", "exited", "success", 0, 0
		jobs = ""
		appendEvent(startedID, "Finished route setup")
	}
	r.command = func(_ context.Context, bin string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if bin == "/usr/bin/journalctl" {
			return []byte(journal), nil
		}
		switch args[0] {
		case "list-jobs":
			return []byte(jobs), nil
		case "show":
			environment := ""
			if loaded != "" {
				environment = laneRecoveryEnv
			}
			return []byte(fmt.Sprintf("LoadState=loaded\nType=oneshot\nActiveState=%s\nSubState=%s\nResult=%s\nJob=%d\nDropInPaths=%s\nEnvironment=%s\nExecMainCode=1\nExecMainStatus=%d\nExecMainExitTimestampMonotonic=%d\n", state, sub, result, job, loaded, environment, status, exit)), nil
		case "daemon-reload":
			reloaded, loaded = true, ""
			for _, root := range []string{r.runtime, r.persistent} {
				if exists, err := filePresent(root, p); err != nil {
					return nil, err
				} else if exists {
					loaded = filepath.Join(root, p.unit+".d", dropIn)
				}
			}
			return nil, nil
		case "reset-failed":
			if !reloaded {
				t.Fatal("reset-failed before daemon-reload")
			}
			return nil, nil
		case "start":
			if !slices.Equal(args, []string{"start", "--no-block", "--", p.unit}) {
				t.Fatalf("unexpected start: %v", args)
			}
			start()
			return nil, nil
		default:
			return nil, fmt.Errorf("unexpected command: %s %v", bin, args)
		}
	}
	for range 3 {
		start()
	}
	before := Observe(ctx, r.command)
	if len(before.Loops) != 1 || before.Loops[0].Unit != p.unit || before.Loops[0].Failures != 3 ||
		before.Loops[0].LastError != "Failed with result 'exit-code'" || !before.TargetWaiting || !slices.Equal(before.Blockers, []string{p.unit}) {
		t.Fatalf("triage before recovery: %+v", before)
	}
	if _, err := r.change(ctx, "persist", LaneRecipe); err == nil {
		t.Fatal("persisted without verified recovery")
	}
	got, err := r.change(ctx, "apply", LaneRecipe)
	if err != nil || got.State != "verified" || !got.Runtime || got.Persistent || !got.Loaded || got.Job != "" {
		t.Fatalf("apply: %+v, %v", got, err)
	}
	if after := Observe(ctx, r.command); len(after.Loops) != 0 || after.TargetWaiting || len(after.Blockers) != 0 {
		t.Fatalf("triage after recovery: %+v", after)
	}
	oldExit := exit
	if got, err := r.change(ctx, "apply", LaneRecipe); err != nil || got.State != "verified" || oldExit != exit {
		t.Fatalf("idempotent apply: %+v, %v (exit count %d)", got, err, exit)
	}
	got, err = r.change(ctx, "persist", LaneRecipe)
	if err != nil || got.State != "verified" || got.Runtime || !got.Persistent || !got.Loaded {
		t.Fatalf("persist: %+v, %v", got, err)
	}
	got, err = r.change(ctx, "rollback", LaneRecipe)
	if err != nil || got.State != "absent" || got.Runtime || got.Persistent || got.Loaded || oldExit != exit {
		t.Fatalf("rollback: %+v, %v (exit count %d, calls: %v)", got, err, exit, calls)
	}
}

func TestRecoveryChecksRecipeBeforeAuthorization(t *testing.T) {
	authorize := func([]string, time.Time) (*os.File, struct{}, error) {
		t.Fatal("invalid recipe reached authorization")
		return nil, struct{}{}, nil
	}
	for _, request := range [][]string{
		{"systemd-recovery", "session", "owner", "apply", "arbitrary.service"},
		{"systemd-recovery", "session", "owner", "status", LaneRecipe},
		{"systemd-recovery", "session", "owner", "apply", LaneRecipe, "ExecStart=/bin/sh"},
	} {
		if _, err := Admin(context.Background(), request, authorize); err == nil {
			t.Fatalf("accepted %v", request)
		}
	}
}

func TestRecoveryPreservesConflictingDropIn(t *testing.T) {
	root := t.TempDir()
	p := recipes[LaneRecipe]
	dir := filepath.Join(root, p.unit+".d")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, dropIn)
	if err := os.Symlink("/dev/null", path); err != nil {
		t.Fatal(err)
	}
	for _, create := range []bool{true, false} {
		if err := changeFile(root, p, create); err == nil {
			t.Fatal("accepted conflicting drop-in")
		}
	}
	if got, err := os.Readlink(path); err != nil || got != "/dev/null" {
		t.Fatalf("drop-in was modified: %s, %v", got, err)
	}
}
