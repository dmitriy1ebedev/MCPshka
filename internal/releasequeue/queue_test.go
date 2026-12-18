package releasequeue

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/authn"
	"mcpshka/internal/cardlane"
	"mcpshka/internal/failure"
	"mcpshka/internal/integrationqueue"
	"mcpshka/internal/statestore"
)

// TestReleaseQueueDrivesWholeConveyor walks one release from the queue to a
// verified install through fake tools, one step per tick, as the queuing owner.
// A commit shipped by hand (GitHub CI while GitVerse had no runner, 18.11)
// is continued under its own item and evidence, not shipped again.
func TestQueueContinuesManualShip(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	owner := authn.Identity{ID: "chat-owner", Source: "oauth", Role: "operator", OAuthClientID: "test-client"}
	commit := strings.Repeat("a", 40)
	in := Input{Version: "0.16.5", Branch: "agent/x", Commit: commit, StoreID: strings.Repeat("b", 32), ShipItem: "ship-0196-aaaaaaaa", Evidence: "ci"}
	lookup := func(_ context.Context, _, id, candidate string) (integrationqueue.Request, string, error) {
		if id == in.ShipItem && candidate == in.Commit {
			return integrationqueue.Request{ID: id, Commit: commit, Branch: in.Branch}, "", nil
		}
		return integrationqueue.Request{}, in.ShipItem, nil
	}
	for _, bad := range []Input{{ShipItem: "ship-" + strings.Repeat("c", 12)}, {ShipItem: "ship-" + commit[:12] + "-../x"}, {Evidence: "magic"}} {
		b := in
		if bad.ShipItem != "" {
			b.ShipItem = bad.ShipItem
		}
		if bad.Evidence != "" {
			b.Evidence = bad.Evidence
		}
		if _, err := mutate(context.Background(), db, owner, b, time.Now(), lookup); err == nil {
			t.Fatalf("refused input accepted: %+v", bad)
		} else if bad.ShipItem != "" {
			var refused *failure.Error
			if !errors.As(err, &refused) || refused.NextSafeAction.Tool != "release_apply" || refused.NextSafeAction.Arguments["ship_item"] != in.ShipItem {
				t.Fatalf("missing correction: %v", err)
			}
		}
	}
	if _, err := mutate(context.Background(), db, owner, in, time.Now(), lookup); err != nil {
		t.Fatal(err)
	}
	var shipArgs map[string]any
	w := &Watcher{DB: db, Now: time.Now, Installed: func(context.Context) string { return "0.16.4" }}
	w.Call = func(_ context.Context, name string, args map[string]any) (map[string]any, error) {
		switch name {
		case "admin_session_status":
			return map[string]any{"state": "active", "id": "s"}, nil
		case "integration_ship":
			shipArgs = args
			return map[string]any{"stage": "PUBLISHED", "permit_id": "p"}, nil
		}
		return map[string]any{}, nil
	}
	items, _ := Load(context.Background(), db)
	it := items[0]
	w.step(context.Background(), &it)
	w.step(context.Background(), &it)
	if shipArgs["id"] != in.ShipItem || shipArgs["evidence"] != "ci" || it.Stage != "BUILD" || it.TestPermit != "p" {
		t.Fatalf("manual ship not continued: %v stage=%s permit=%s", shipArgs, it.Stage, it.TestPermit)
	}
}

func TestQueueStopsOnDiffReviewBeforeShip(t *testing.T) {
	item := Item{Stage: "QUEUED", Commit: strings.Repeat("a", 40)}
	w := &Watcher{Now: time.Now, Installed: func(context.Context) string { return "0.19.9" },
		Review: func(context.Context, string) ([]string, error) {
			return []string{"internal/x/x.go imports mcpshka/packaging/native: no Go package there"}, nil
		},
		Call: func(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
			if name != "admin_session_status" {
				t.Fatalf("unexpected release step %s", name)
			}
			return map[string]any{"state": "active", "id": "session"}, nil
		}}
	w.step(context.Background(), &item)
	if item.Stage != "FAILED" || !strings.Contains(item.Detail, "REV: internal/x/x.go") {
		t.Fatalf("review must stop the release before integration_ship: %+v", item)
	}
	item = Item{Stage: "QUEUED", Commit: strings.Repeat("a", 40)}
	w.Review = func(context.Context, string) ([]string, error) { return nil, context.DeadlineExceeded }
	w.step(context.Background(), &item)
	if item.Stage != "SHIP" {
		t.Fatalf("a failed review defers to the sealed test: %+v", item)
	}
}

func TestQueueStopsOnArchitectureFailure(t *testing.T) {
	item := Item{Stage: "SHIP", Commit: strings.Repeat("a", 40)}
	w := &Watcher{Now: time.Now, Call: func(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
		switch name {
		case "admin_session_status":
			return map[string]any{"state": "active", "id": "session"}, nil
		case "integration_ship":
			return map[string]any{"stage": "ARCHLINT_FAILED", "detail": "executor exceeds its cap"}, nil
		default:
			t.Fatalf("unexpected release step %s", name)
			return nil, nil
		}
	}}
	w.step(context.Background(), &item)
	if item.Stage != "FAILED" || !strings.Contains(item.Detail, "executor exceeds its cap") || item.TestPermit != "" {
		t.Fatalf("release should stop before evidence and build: %+v", item)
	}
}

func TestVerifyJournalsInstalledTrain(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	item := &Item{Version: "0.20.0", PreviousVersion: "0.19.1", Commit: strings.Repeat("a", 40), Stage: "VERIFY"}
	w := &Watcher{DB: db, Call: func(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
		switch name {
		case "release_apply_status":
			return map[string]any{"state": "INSTALLED"}, nil
		case "project_verify":
			return map[string]any{"ok": true, "rollback_version": item.PreviousVersion}, nil
		case "phase_gate":
			return map[string]any{"head": item.Commit, "verdict": "PASS"}, nil
		default:
			t.Fatalf("unexpected tool %s", name)
			return nil, nil
		}
	}}
	now := time.Now().UTC()
	w.verify(context.Background(), item, now)
	raw, err := db.Get("versions/0.20.0")
	var got cardlane.VersionRecord
	if err != nil || json.Unmarshal(raw, &got) != nil || item.Stage != "DONE" || got.Kind != "train" || got.BaseTrain != item.Version || got.Commit != item.Commit || !got.InstalledAt.Equal(now) {
		t.Fatalf("stage=%s detail=%s journal=%s err=%v", item.Stage, item.Detail, raw, err)
	}
}

func TestReleaseQueueDrivesWholeConveyor(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	owner := authn.Identity{ID: "chat-owner", Source: "oauth", Role: "operator", OAuthClientID: "test-client"}
	commit := strings.Repeat("a", 40)
	if _, err := Mutate(db, owner, Input{Version: "0.11.2", Branch: "feat/0.11.2", Commit: commit, StoreID: strings.Repeat("b", 32)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := Mutate(db, owner, Input{Version: "0.11.2", Branch: "feat/0.11.2", Commit: strings.Repeat("c", 40), StoreID: strings.Repeat("b", 32)}, time.Now()); err == nil {
		t.Fatal("a second commit for the same version must be refused")
	}
	const shardTable = "shard\tprovider\tstate\trun/job id\tseconds\n0\tH96\tPASS\tlocal-job\t1.250\n"
	shipCalls, polls, applied, installed, faceID := 0, 0, 0, false, false
	var calls []string
	w := &Watcher{DB: db, Now: time.Now, Installed: func(context.Context) string { return "0.11.1" }}
	w.Tidy = func(_ context.Context, branch string) []string { return []string{"worktree of " + branch + " removed"} }
	w.Call = func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
		if id, _ := authn.IdentityFromContext(ctx); id.ID != owner.ID {
			t.Fatalf("%s called as %q", name, id.ID)
		}
		calls = append(calls, name)
		switch name {
		case "admin_session_status":
			if !faceID {
				return map[string]any{"state": "expired"}, nil
			}
			return map[string]any{"id": strings.Repeat("d", 32), "state": "active"}, nil
		case "integration_ship":
			if args["evidence"] != "auto" {
				t.Fatal(args)
			}
			shipCalls++
			switch {
			case args["approval_id"] == nil && shipCalls < 3:
				return map[string]any{"stage": "CI_RUNNING"}, nil
			case args["approval_id"] == nil:
				return map[string]any{"stage": "READY_FOR_APPROVAL", "permit_id": "test-permit", "shard_table": shardTable}, nil
			}
			return map[string]any{"stage": "PUBLISHED", "done": true}, nil
		case "integration_approve":
			if args["permit_id"] != "test-permit" {
				t.Fatalf("approve %v", args)
			}
			return map[string]any{"id": strings.Repeat("e", 64)}, nil
		case "release_build_prepare":
			return map[string]any{"state": "SEALED", "permit_id": "build-permit", "launch_id": "launch", "manifest": map[string]any{"source": map[string]any{"release_digest": "digest"}}}, nil
		case "release_local":
			if args["test_permit"] != "test-permit" || args["build_permit"] != "build-permit" {
				t.Fatalf("local %v", args)
			}
			polls++
			if polls == 1 {
				return map[string]any{"stage": "COLLECTING"}, nil
			}
			return map[string]any{"stage": "STAGED"}, nil
		case "phase_gate":
			return map[string]any{"head": commit, "verdict": "PASS", "checks": []any{
				map[string]any{"name": "host_pressure", "status": "PASS"},
			}}, nil
		case "release_apply_status":
			if installed {
				return map[string]any{"state": "INSTALLED"}, nil
			}
			if applied > 0 {
				installed = true
				return map[string]any{"state": "APPLYING"}, nil
			}
			return map[string]any{"state": "NOT_STARTED", "installed_version": "0.11.1"}, nil
		case "release_apply":
			applied++
			return map[string]any{"state": "APPLYING"}, nil
		case "project_verify":
			return map[string]any{"ok": true, "rollback_version": "0.11.1"}, nil
		case "opencore_publish":
			return map[string]any{"id": "job-opencore"}, nil
		}
		t.Fatalf("unexpected tool %s", name)
		return nil, nil
	}
	stage := func() Item {
		items, err := Load(context.Background(), db)
		if err != nil || len(items) != 1 {
			t.Fatalf("%v %v", items, err)
		}
		return items[0]
	}
	w.Tick(context.Background())
	if it := stage(); it.Stage != "QUEUED" || !strings.Contains(it.Detail, "Face ID") {
		t.Fatalf("without Face ID the release must wait: %+v", it)
	}
	faceID = true
	w.Tick(context.Background())
	if it := stage(); it.Stage != "SHIP" || shipCalls != 1 || !strings.HasPrefix(it.Detail, "CI_RUNNING:") {
		t.Fatalf("first tick after Face ID must start CI and wait: %+v calls=%d", it, shipCalls)
	}
	view, err := Mutate(db, owner, Input{Action: "cancel", Version: "0.11.2"}, time.Now())
	detail := failure.Details(err)
	if view.Stage != "SHIP" || detail == nil || detail.Code != "SHIP_CANCEL_TOO_LATE" || detail.NextSafeAction.Tool != "ship" {
		t.Fatalf("cancel after integration started: %+v, %v", view, err)
	}
	for i := 0; i < 20 && stage().Stage != "DONE"; i++ {
		w.Tick(context.Background())
	}
	it := stage()
	if it.Stage != "DONE" || polls != 2 || applied != 1 || it.ApprovalID == "" {
		t.Fatalf("release did not finish once: %+v applied=%d calls=%v", it, applied, calls)
	}
	if last := it.History[len(it.History)-1]; !strings.Contains(last, "CLEANUP worktree of feat/0.11.2 removed") {
		t.Fatalf("no cleanup after DONE: %v", it.History)
	}
	raw, _ := json.Marshal(it.view())
	if it.view().ShardTable != shardTable {
		t.Fatal("shard evidence table was lost")
	}
	if strings.Contains(string(raw), "oauth") {
		t.Fatalf("view leaks identity details: %s", raw)
	}
	// A finished release is never driven again.
	n := len(calls)
	w.Tick(context.Background())
	if len(calls) != n {
		t.Fatal("terminal release was stepped again")
	}
}

func TestReleaseQueueHoldsWithoutExactGateAndOnlyObservesInFlight(t *testing.T) {
	commit := strings.Repeat("a", 40)
	for _, tt := range []struct {
		name, state, verdict, head, pressure, installed string
		want                                            string
	}{
		{"blocked", "NOT_STARTED", "BLOCKED", commit, "PASS", "0.17.1", "phase_gate"},
		{"other commit", "NOT_STARTED", "PASS", strings.Repeat("b", 40), "PASS", "0.17.1", "phase_gate"},
		{"pressure", "NOT_STARTED", "PASS", commit, "WARN", "0.17.1", "host_pressure"},
		{"drift", "NOT_STARTED", "PASS", commit, "PASS", "0.17.0", "rollback checkpoint"},
		{"unknown", "HOLD", "PASS", commit, "PASS", "0.17.1", "HOLD"},
		{"running", "APPLYING", "PASS", commit, "PASS", "0.17.1", "installing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			item := Item{Stage: "APPLY", Version: "0.17.2", PreviousVersion: "0.17.1", Commit: commit}
			w := &Watcher{Now: time.Now, Call: func(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
				switch name {
				case "release_apply_status":
					return map[string]any{"state": tt.state, "installed_version": tt.installed}, nil
				case "phase_gate":
					return map[string]any{"verdict": tt.verdict, "head": tt.head, "checks": []any{
						map[string]any{"name": "host_pressure", "status": tt.pressure},
					}}, nil
				default:
					t.Fatalf("unexpected tool %s", name)
					return nil, nil
				}
			}}
			w.step(context.Background(), &item)
			if item.Stage != "APPLY" || !strings.Contains(item.Detail, tt.want) {
				t.Fatalf("unexpected release state: %s %s", item.Stage, item.Detail)
			}
		})
	}
}

func TestReleaseQueueStopsOnFailedTestAndCancel(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	owner := authn.Identity{ID: "chat-owner"}
	in := Input{Version: "0.11.3", Branch: "feat/x", Commit: strings.Repeat("a", 40), StoreID: strings.Repeat("b", 32)}
	if _, err := Mutate(db, owner, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	var attempts []any
	w := &Watcher{DB: db, Now: time.Now, Installed: func(context.Context) string { return "" }, Call: func(_ context.Context, name string, args map[string]any) (map[string]any, error) {
		if name == "admin_session_status" {
			return map[string]any{"id": strings.Repeat("d", 32), "state": "active"}, nil
		}
		attempts = append(attempts, args["attempt"])
		return map[string]any{"stage": "TEST_FAILED", "detail": "sealed test preparation failed"}, nil
	}}
	w.Tick(context.Background())
	w.Tick(context.Background())
	items, _ := Load(context.Background(), db)
	if items[0].Stage != "FAILED" {
		t.Fatalf("failed test must stop the release: %+v", items[0])
	}
	for _, action := range []string{"cancel", "queue", "queue"} {
		input := in
		input.Action = action
		if _, err := Mutate(db, owner, input, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	w.Tick(context.Background())
	w.Tick(context.Background())
	if !slices.Equal(attempts, []any{1, 2}) {
		t.Fatal(attempts)
	}

	in.Version, in.Commit = "0.11.4", strings.Repeat("f", 40)
	if _, err := Mutate(db, owner, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	if v, err := Mutate(db, owner, Input{Action: "cancel", Version: "0.11.4"}, time.Now()); err != nil || v.Stage != "CANCELLED" {
		t.Fatalf("cancel: %+v %v", v, err)
	}
}

func TestQueuePersistsVerifiedOAuthClientBinding(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner := authn.Identity{ID: "account", Source: "oauth", Role: "operator", OAuthClientID: "verified-test-client"}
	expected := authn.Principal(authn.WithIdentity(ctx, owner))
	in := Input{Version: "0.24.4", Branch: "fix/oauth-binding", Commit: strings.Repeat("a", 40), StoreID: strings.Repeat("b", 32)}
	if _, err := Mutate(db, owner, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	raw, err := db.Get(Prefix + in.Version + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var reloaded Item
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal(reloaded.view())
	if err != nil || strings.Contains(string(public), owner.OAuthClientID) {
		t.Fatal("public release status exposed internal OAuth client binding")
	}
	calls := 0
	w := Watcher{Call: func(actor context.Context, _ string, _ map[string]any) (map[string]any, error) {
		calls++
		if got := authn.Principal(actor); got == "" || got != expected {
			t.Fatal("queued worker did not restore the verified OAuth client")
		}
		return nil, nil
	}}
	if _, err := w.invoke(ctx, &reloaded, "admin_session_status", nil); err != nil || calls != 1 {
		t.Fatalf("durable grant probe failed: calls=%d err=%v", calls, err)
	}
	reloaded.OAuthClientID = ""
	if _, err := w.invoke(ctx, &reloaded, "admin_session_status", nil); err == nil || calls != 1 {
		t.Fatalf("old OAuth queue row fell back to an unbound identity: calls=%d err=%v", calls, err)
	}
}

// A refusal before admission can retire the pinned attempt, but only with
// its exact identity and no evidence that the release advanced.
func TestExportPreflightRefusalRetiresOnlyPinnedUnstartedAttempt(t *testing.T) {
	for _, tc := range []struct{ name, reported, permit, want string }{
		{"exact", strings.Repeat("a", 40), "", "FAILED"},
		{"other commit", strings.Repeat("b", 40), "", "SHIP"},
		{"existing permit", strings.Repeat("a", 40), "p", "SHIP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it := Item{Stage: "SHIP", Version: "0.27.13", Commit: strings.Repeat("a", 40), ShipItem: "ship-example", TestPermit: tc.permit}
			w := &Watcher{Now: time.Now, Call: func(_ context.Context, tool string, _ map[string]any) (map[string]any, error) {
				if tool == "admin_session_status" {
					return map[string]any{"state": "active", "id": "s"}, nil
				}
				if tool != "integration_ship" {
					t.Fatalf("unexpected tool %s", tool)
				}
				return map[string]any{"stage": "CI_EXPORT_REJECTED", "commit": tc.reported, "item_id": it.ShipItem, "detail": "audit refused before admission"}, nil
			}}
			w.step(context.Background(), &it)
			if it.Stage != tc.want {
				t.Fatalf("stage %q, want %q; detail %s", it.Stage, tc.want, it.Detail)
			}
		})
	}
}

// Retrying with a corrected SHA cannot discard the old attempt's record.
func TestExportPreflightRefusalKeepsOriginalReceipt(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	old := Item{Version: "0.27.13", Commit: strings.Repeat("a", 40), Branch: "broken", Attempt: 1, Stage: "FAILED", Code: "CI_EXPORT_REJECTED", Detail: "policy refusal"}
	raw, _ := json.Marshal(old)
	key := Prefix + old.Version + ".json"
	if ok, err := db.PutIfAbsent(key, raw); !ok || err != nil {
		t.Fatalf("seed old record: %t %v", ok, err)
	}
	in := Input{Version: old.Version, Branch: "corrected", Commit: strings.Repeat("b", 40), StoreID: strings.Repeat("c", 32)}
	got, err := mutate(context.Background(), db, authn.Identity{ID: "owner"}, in, time.Now(), nil)
	if err != nil || got.Stage != "QUEUED" || got.Commit != in.Commit {
		t.Fatalf("new record: %+v %v", got, err)
	}
	receipt, err := db.Get("release-queue-history/v1/" + old.Version + "/" + old.Commit + "/1")
	if err != nil || string(receipt) != string(raw) {
		t.Fatalf("old receipt not preserved: %s %v", receipt, err)
	}
}
