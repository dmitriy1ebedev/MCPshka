package lanetools

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestMCP360SnapshotRequiresBoundReceipt(t *testing.T) {
	hash := strings.Repeat("a", 64)
	snapshot := Input{Action: "router snapshot", SnapshotID: "before-wifi"}
	raw := []byte(`{"ok":true,"result":{"file":"/var/lib/lane/router/mcp-before-wifi.json","backup_file":"private-path","backup_sha256":"` + hash + `","unknown":["io"]}}`)
	out, err := snapshotReceipt(snapshot, raw)
	if err != nil || !strings.Contains(string(out), hash) || strings.Contains(string(out), "private-path") {
		t.Fatalf("%s, %v", out, err)
	}
	if _, err := snapshotReceipt(Input{Action: "router snapshot", SnapshotID: "different"}, raw); err == nil {
		t.Fatal("snapshot identity was not checked")
	}
	restore := Input{Action: "router rollback", SnapshotID: "before-wifi"}
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{"ok":true,"snapshot":"/var/lib/lane/router/mcp-before-wifi.json","journal":{"state":"VERIFIED","verified":true}}`, true},
		{`{"ok":true,"snapshot":"/var/lib/lane/router/mcp-before-wifi.json","journal":{"state":"VERIFIED","verified":false}}`, false},
		{`{"ok":true,"snapshot":"/var/lib/lane/router/mcp-other.json","journal":{"state":"VERIFIED","verified":true}}`, false},
		{`{"ok":false,"outcome":"UNKNOWN"}`, false},
	} {
		if _, err := snapshotReceipt(restore, []byte(tc.raw)); (err == nil) != tc.want {
			t.Fatal(tc.raw, err)
		}
	}
}

func TestMCP360ComplaintReturnsOnlyBoundRouterEvidence(t *testing.T) {
	const clients = `{"ok":true,"result":[{"name":"Venta","ip":"192.168.3.8","mac":"02:00:00:00:00:08"},{"name":"Venta 2","ip":"192.168.3.9","mac":"02:00:00:00:00:09"}]}`
	const history = `{"ok":true,"router_log_state":"OK","router_log":["2026-12-11 10:56:11 DHCPC INFO ack 02:00:00:00:00:08 alpha","2026-12-11 10:56:12 WIFI info disconnect 02-00-00-00-00-08 password=secret","2026-12-11 10:56:13 WIFI info disconnect 02-00-00-00-00-09 nearby","2026-12-11 10:56:14 WIFI info failed to disconnect 02-00-00-00-00-08","2026-12-11 10:56:15 WIFI info disconnect 02-00-00-00-00-08 timeout"],"result":[{"at":"2026-12-11T06:53:00Z","form":"5g","state":"VERIFIED","keys":["ssid"]},{"at":"2026-12-11T06:54:00Z","form":"2g","state":"VERIFIED","keys":["channel","key"]},{"at":"2026-12-11T06:58:00Z","form":"2g","state":"REVERTED","keys":["channel"]}]}`
	var calls []string
	out, err := readComplaint(context.Background(), "Venta", func(ctx context.Context, in Input) (json.RawMessage, error) {
		calls = append(calls, in.Action)
		if in.Action == "router clients" {
			return json.RawMessage(clients), nil
		}
		return json.RawMessage(history), nil
	})
	value := string(out)
	if err != nil || !reflect.DeepEqual(calls, []string{"router clients", "router history"}) {
		t.Fatal(calls, err)
	}
	for _, want := range []string{"OBSERVED", "DEVICE_EVENT_OBSERVED", "10:56:12", "DISCONNECTED", "06:54:00", "VERIFIED_CHANGES_OBSERVED"} {
		if !strings.Contains(value, want) {
			t.Fatalf("missing %q in %s", want, value)
		}
	}
	for _, unwanted := range []string{"secret", "alpha", "nearby", "06:53:00", "10:56:13", "10:56:14", "10:56:15", "06:58:00"} {
		if strings.Contains(value, unwanted) {
			t.Fatalf("unbound or raw evidence %q appeared in %s", unwanted, value)
		}
	}
	out, err = complaintEvidence("Ven", json.RawMessage(clients), json.RawMessage(history))
	if err != nil || !strings.Contains(string(out), "NOT_OBSERVED") || !strings.Contains(string(out), "DEVICE_MAC_UNCONFIRMED") {
		t.Fatalf("%s, %v", out, err)
	}
	out, err = complaintEvidence("Venta", nil, nil)
	if err != nil || !strings.Contains(string(out), "UNKNOWN") || !strings.Contains(string(out), "UNAVAILABLE") {
		t.Fatalf("%s, %v", out, err)
	}
}
