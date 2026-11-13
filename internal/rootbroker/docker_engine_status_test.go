package rootbroker

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Engine API listing becomes the CLI's JSON rows (names without the
// leading slash, Docker's own Status), filtered like the CLI output was.
func TestEngineStatusRowsMatchCLIShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" || r.URL.Query().Get("all") != "1" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		w.Write([]byte(`[{"Id":"x","Names":["/homeassistant"],"Image":"ghcr.io/home-assistant/home-assistant:stable","State":"running","Status":"Up 3 days (healthy)"},{"Names":["/torrserver"],"Image":"torrserver","State":"exited","Status":"Exited (0) 2 hours ago"}]`))
	}))
	defer srv.Close()
	old := statusEngine
	statusEngine = func() *dockerEngine {
		addr := strings.TrimPrefix(srv.URL, "http://")
		return &dockerEngine{client: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}}}}
	}
	t.Cleanup(func() { statusEngine = old })
	raw, ok := engineStatusRows(context.Background())
	if !ok {
		t.Fatal("engine listing refused")
	}
	want := `{"Image":"ghcr.io/home-assistant/home-assistant:stable","Names":"homeassistant","State":"running","Status":"Up 3 days (healthy)"}` + "\n" +
		`{"Image":"torrserver","Names":"torrserver","State":"exited","Status":"Exited (0) 2 hours ago"}` + "\n"
	if string(raw) != want {
		t.Fatalf("rows:\n%s", raw)
	}
	out, err := filterDockerStatus([]string{"homeassistant"}, raw)
	if err != nil || strings.Count(string(out), "\n") != 1 || !strings.Contains(string(out), "healthy") {
		t.Fatalf("filtered %q %v", out, err)
	}
	if !isDockerPS([]string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}) || isDockerPS([]string{"ps", "-a"}) {
		t.Fatal("ps form")
	}
}
