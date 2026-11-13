package dockerapi

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
)

// The Engine API listing becomes the CLI's JSON rows: names without the
// leading slash, Docker's own Status.
func TestStatusRowsMatchCLIShape(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("no unix sockets here")
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/json" && r.URL.Query().Get("all") == "1":
			w.Write([]byte(`[{"Id":"x","Names":["/homeassistant"],"Image":"ghcr.io/home-assistant/home-assistant:stable","State":"running","Status":"Up 3 days (healthy)"},{"Names":["/torrserver"],"Image":"torrserver","State":"exited","Status":"Exited (0) 2 hours ago"}]`))
		default:
			http.NotFound(w, r)
		}
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	old := Socket
	Socket = sock
	t.Cleanup(func() { Socket = old })

	raw, ok := PS(context.Background(), psArgs)
	if !ok {
		t.Fatal("engine listing refused")
	}
	want := `{"Image":"ghcr.io/home-assistant/home-assistant:stable","Names":"homeassistant","State":"running","Status":"Up 3 days (healthy)"}` + "\n" +
		`{"Image":"torrserver","Names":"torrserver","State":"exited","Status":"Exited (0) 2 hours ago"}` + "\n"
	if string(raw) != want {
		t.Fatalf("rows:\n%s", raw)
	}
	if _, err := Get(context.Background(), "/containers/absent/json"); err != ErrNotFound {
		t.Fatalf("missing container: %v", err)
	}
	if _, ok := PS(context.Background(), []string{"ps", "-a"}); ok {
		t.Fatal("other ps form answered")
	}
	client.CloseIdleConnections()
	Socket = filepath.Join(t.TempDir(), "none.sock")
	if _, ok := PS(context.Background(), psArgs); ok {
		t.Fatal("dead socket answered")
	}
}
