package effectreconcile

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"mcpshka/internal/idempotency"
	"mcpshka/internal/statestore"
)

func TestMaintenanceSettlesDurableLostBackupWithoutRetry(t *testing.T) {
	dir := t.TempDir()
	db, err := statestore.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := idempotency.NewWithDatabase(dir, db)
	const operation, key, fp = "ha_service_call", "retry", "pinned"
	if _, err := store.Begin(key, operation, fp); err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(Intent{Owner: "owner", Target: Target{Kind: "ha-backup", Name: "exact backup"}, Attempt: 1})
	if err := store.UpdateObservation(key, operation, fp, nil, record); err != nil {
		t.Fatal(err)
	}
	calls := 0
	tick := Maintenance(idempotency.NewWithDatabase(dir, db), func(_ context.Context, in Intent) (Observation, error) {
		calls++
		if in.Target.Name != "exact backup" {
			t.Fatal(in.Target)
		}
		return Observation{Output: map[string]string{"backup_id": "archive123"}}, nil
	})
	if err := tick(); err != nil {
		t.Fatal(err)
	}
	if err := tick(); err != nil {
		t.Fatal(err)
	}
	var result map[string]string
	st, err := store.ReadResult(key, operation, fp, &result)
	if err != nil || st != idempotency.Completed || result["backup_id"] != "archive123" || calls != 1 {
		t.Fatalf("maintenance receipt=%s %v calls=%d err=%v", st, result, calls, err)
	}
}
