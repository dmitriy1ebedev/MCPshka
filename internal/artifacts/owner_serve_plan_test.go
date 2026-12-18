package artifacts

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestOwnerServeRouteDelta(t *testing.T) {
	const host = "appliance.example.ts.net:8448"
	const before = `{"Web":{"appliance.example.ts.net:8448":{"Handlers":{"/existing-downloads":{"Path":"/srv/existing-downloads"}}}},"AllowFunnel":{"unrelated.example.ts.net:443":true}}`
	var after map[string]any
	if err := json.Unmarshal([]byte(before), &after); err != nil {
		t.Fatal(err)
	}
	h := after["Web"].(map[string]any)[host].(map[string]any)["Handlers"].(map[string]any)
	h["/owner-artifacts"] = map[string]any{"Proxy": ownerServeBackend}
	serialized, _ := json.Marshal(after)
	if err := VerifyOwnerServeRouteDelta([]byte(before), serialized, host); err != nil {
		t.Fatal(err)
	}
	delete(h, "/existing-downloads")
	serialized, _ = json.Marshal(after)
	if VerifyOwnerServeRouteDelta([]byte(before), serialized, host) == nil {
		t.Fatal("accepted removal of an existing mount")
	}
}

func TestOwnerServeBaselineClosed(t *testing.T) {
	const host = "node.example.ts.net:8448"
	for _, raw := range []string{
		`{}`,
		`{"AllowFunnel":{"node.example.ts.net:8448":true},"Web":{"node.example.ts.net:8448":{"Handlers":{}}}}`,
		`{"Web":{"node.example.ts.net:8448":{"Handlers":{"/owner-artifacts/existing":{"Path":"/srv"}}}}}`,
		`{"Web":{"node.example.ts.net:8448":{"Handlers":{}}},"Foreground":{"abc":{}}}`,
	} {
		if ValidateOwnerServeBaseline([]byte(raw), host) == nil {
			t.Errorf("accepted incompatible baseline %s", raw)
		}
	}
}


func TestOwnerServePlanAndRollback(t *testing.T) {
	const host = "appliance.example.ts.net:8448"
	const before = `{"TCP":{"8448":{"HTTPS":true}},"Web":{"appliance.example.ts.net:8448":{"Handlers":{"/existing-downloads":{"Path":"/srv/existing-downloads"}}}}}`
	after, err := PlanOwnerServeRoute([]byte(before), host)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyOwnerServeRouteDelta([]byte(before), after, host); err != nil {
		t.Fatal(err)
	}
	old, err := PlanOwnerServeRollback([]byte(before), after, host)
	if err != nil || string(old) != before {
		t.Fatalf("rollback does not restore exact baseline: %v", err)
	}
	drift := bytes.Replace(after, []byte("/srv/existing-downloads"), []byte("/srv/externally-changed"), 1)
	if bytes.Equal(drift, after) {
		t.Fatal("test did not simulate drift")
	}
	if _, err := PlanOwnerServeRollback([]byte(before), drift, host); err == nil {
		t.Fatal("rollback over a concurrent route edit was allowed")
	}
}
