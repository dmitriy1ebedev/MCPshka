package mcptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8765", "[::1]:8765", "localhost:8765"} {
		if err := RequireLoopbackAddr(addr); err != nil {
			t.Fatalf("loopback %q rejected: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8765", ":8765", "192.168.77.10:8765"} {
		if err := RequireLoopbackAddr(addr); err == nil {
			t.Fatalf("non-loopback %q accepted", addr)
		}
	}
}

func TestHealthReportsRunningVersionAndTrainSummary(t *testing.T) {
	const summary = "0.20.1 · поезд 0.20.0 + 1 карточка (MCP-293)"
	const train = "поезд: 1 карточек с 0.20.0, следующий ~02.12 03:00"
	handler := Mux("0.20.1", nil, nil, http.NotFoundHandler(), func(context.Context) string { return summary }, func(context.Context) string { return train })
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	var out map[string]string
	if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &out) != nil || out["version"] != "0.20.1" || out["version_summary"] != summary || out["train_summary"] != train {
		t.Fatal(rr.Code, rr.Body.String())
	}
}
