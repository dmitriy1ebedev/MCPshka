package haprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCallServiceResponseOnlyAllowsSanitizedDiagnostics(t *testing.T) {
	type responder interface {
		CallServiceResponse(context.Context, string, string, map[string]any) (CallResult, error)
	}
	for _, tc := range []struct {
		name, domain, service string
		data                  map[string]any
		code                  int
		reply                 string
		wantCall, wantOK      bool
	}{
		{"optional", "venta_homekit_native", "log_diagnostics", nil, 200, `{"changed_states":[],"service_response":{"schema":1,"humidifier":"on","integration_version":"1.3.11","private":"SHOULD_NOT_ESCAPE","localtuya":"SHOULD_NOT_ESCAPE"}}`, true, true},
		{"only", "venta_homekit_native", "log_diagnostics", nil, 200, `{"changed_states":[],"service_response":{"schema":1,"humidifier":"on","integration_version":"1.3.11"}}`, true, true},
		{"denied service", "light", "turn_on", nil, 200, "", false, false},
		{"denied service data", "venta_homekit_native", "log_diagnostics", map[string]any{"debug": true}, 200, "", false, false},
		{"upstream refusal", "venta_homekit_native", "log_diagnostics", nil, 400, "SHOULD_NOT_ESCAPE", true, false},
		{"5xx", "venta_homekit_native", "log_diagnostics", nil, 500, "SHOULD_NOT_ESCAPE", true, false},
		{"oversized", "venta_homekit_native", "log_diagnostics", nil, 200, `{"service_response":{"raw":"` + strings.Repeat("x", 20<<10) + `"}}`, true, false},
		{"wrong envelope", "venta_homekit_native", "log_diagnostics", nil, 200, `[{"entity_id":"SHOULD_NOT_ESCAPE"}]`, true, false},
		{"unexpected state mutation", "venta_homekit_native", "log_diagnostics", nil, 200, `{"changed_states":[{"entity_id":"SHOULD_NOT_ESCAPE"}],"service_response":{"schema":1}}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/api/services/venta_homekit_native/log_diagnostics" || r.URL.RawQuery != "return_response" || r.Header.Get("Authorization") != "Bearer synthetic" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				w.WriteHeader(tc.code)
				w.Write([]byte(tc.reply))
			}))
			defer srv.Close()
			token := filepath.Join(t.TempDir(), "ha.token")
			if err := os.WriteFile(token, []byte("synthetic"), 0o600); err != nil {
				t.Fatal(err)
			}
			var rawClient any = &Client{URL: srv.URL, TokenPath: token, HTTP: srv.Client()}
			client, ok := rawClient.(responder)
			if !ok {
				t.Fatal("CallServiceResponse is unavailable")
			}
			out, err := client.CallServiceResponse(context.Background(), tc.domain, tc.service, tc.data)
			var wantCalls int32
			if tc.wantCall {
				wantCalls = 1
			}
			if calls.Load() != wantCalls || (err == nil) != tc.wantOK {
				t.Fatalf("calls=%d result=%+v err=%v", calls.Load(), out, err)
			}
			wire, _ := json.Marshal(out)
			if strings.Contains(string(wire), "SHOULD_NOT_ESCAPE") || (err != nil && strings.Contains(err.Error(), "SHOULD_NOT_ESCAPE")) {
				t.Fatal("response contains non-public data")
			}
			if tc.wantOK && (!strings.Contains(string(wire), `"service_response":{`) || !strings.Contains(string(wire), `"humidifier":"on"`) || !strings.Contains(string(wire), `"integration_version":"1.3.11"`)) {
				t.Fatalf("missing diagnostic fields: %s", wire)
			}
		})
	}
}

func TestClientFiltersStatesAndGuardsServices(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(401)
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/states":
			json.NewEncoder(w).Encode([]State{
				{EntityID: "light.kitchen", State: "on", Attributes: map[string]any{"friendly_name": "Кухня"}},
				{EntityID: "light.bed", State: "off"},
				{EntityID: "switch.pump", State: "on"},
			})
		case "/api/services/light/turn_off":
			json.NewEncoder(w).Encode([]State{{EntityID: "light.kitchen", State: "off"}})
		case "/api/config/core/check_config":
			w.Write([]byte(`{"result":"valid","errors":null}`))
		}
	}))
	defer srv.Close()
	token := filepath.Join(t.TempDir(), "ha.token")
	if err := os.WriteFile(token, []byte("secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Client{URL: srv.URL, TokenPath: token, HTTP: srv.Client()}
	ctx := context.Background()

	got, err := c.States(ctx, "light", "кух", 10)
	if err != nil || got.Total != 1 || got.States[0].FriendlyName != "Кухня" || got.States[0].Attributes != nil {
		t.Fatalf("filtered states: %+v %v", got, err)
	}
	if r, err := c.CallService(ctx, "light", "turn_off", map[string]any{"entity_id": "light.kitchen"}); err != nil || r.Changed[0].State != "off" {
		t.Fatal(r, err)
	}
	if r, err := c.CheckConfig(ctx); err != nil || r.Result != "valid" {
		t.Fatal(r, err)
	}
	for _, bad := range [][2]string{{"homeassistant", "restart"}, {"light/../x", "on"}, {"light", "turn on"}} {
		if _, err := c.CallService(ctx, bad[0], bad[1], nil); err == nil {
			t.Fatal("unsafe service accepted", bad)
		}
	}
	if _, err := c.State(ctx, "../api"); err == nil {
		t.Fatal("path entity accepted")
	}
	if err := os.Chmod(token, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.States(ctx, "", "", 1); err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatal("world-readable token accepted", err)
	}
}
