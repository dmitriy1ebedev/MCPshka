package artifacts

import (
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
