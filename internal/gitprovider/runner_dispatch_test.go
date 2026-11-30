package gitprovider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDispatchRunnerOnePostPerSite(t *testing.T) {
	tok := "mrt_" + strings.Repeat("a", 64)
	for site, want := range map[Site]string{GitHub: "/repos/dmitriy1ebedev/mcpshka-ci/actions/workflows/runner.yml/dispatches", GitVerse: "/repos/dmitriy_1ebedev/mcpshka-ci/actions/workflows/runner.yml/dispatches", MosHub: "/projects/91385/pipeline"} {
		var got []string
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			var v any
			if r.Method != "POST" || json.Unmarshal(b, &v) != nil || !strings.Contains(string(b), tok) {
				t.Errorf("%s: bad request %s %s", site, r.Method, b)
			}
			got = append(got, r.URL.Path)
			w.WriteHeader(204)
		}))
		c := &Client{site: site, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}
		if err := c.DispatchRunner(context.Background(), "https://runner.example", tok); err != nil {
			t.Fatal(site, err)
		}
		s.Close()
		if len(got) != 1 || got[0] != want {
			t.Fatal(site, got)
		}
		if c.DispatchRunner(context.Background(), "http://runner.example", tok) == nil || c.DispatchRunner(context.Background(), "https://runner.example", "x") == nil {
			t.Fatal(site, "invalid credentials accepted")
		}
	}
}

func TestOpenCoreWakeOnlyDispatchesPublicWorkflow(t *testing.T) {
	for site, path := range map[Site]string{
		GitHub:      "/repos/dmitriy1ebedev/MCPshka/actions/workflows/open-core.yml/dispatches",
		GitVerse:    "/repos/dmitriy_1ebedev/MCPshka/actions/workflows/open-core.yml/dispatches",
		MosHub:      "/projects/lda6994%2Fmcpshka/pipeline",
		SourceCraft: "/repos/lda6994/mcpshka/cicd/runs",
	} {
		calls := 0
		c := testExtraForge(site, func(r *http.Request) string {
			calls++
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.EscapedPath() != path || strings.Contains(string(body), "token") || strings.Contains(string(body), "mcpshka-ci") {
				t.Errorf("unexpected open-core wake: %s %s %s", r.Method, r.URL, body)
			}
			return "{}"
		})
		p := RunnerCIProvider(c, false)
		if err := p.DispatchOpenCore(context.Background()); err != nil || calls != 1 {
			t.Fatal(site, err, calls)
		}
		p = RunnerCIProvider(c, true)
		if err := p.DispatchOpenCore(context.Background()); err == nil || calls != 1 {
			t.Fatal(site, err, calls)
		}
	}
}
