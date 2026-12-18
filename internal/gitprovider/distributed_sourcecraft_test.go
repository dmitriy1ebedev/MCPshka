package gitprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/distributedci"
)

func TestSourceCraftReportSourceBinding(t *testing.T) {
	p, e := distributedci.NewPlan(strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), []string{"mcpshka/a", "mcpshka/b", "mcpshka/c", "mcpshka/d"}, nil, nil, 4)
	if e != nil {
		t.Fatal(e)
	}
	for _, bad := range []bool{false, true} {
		o := distributedci.Observation{Provider: "sourcecraft", Shard: 3, Commit: p.Commit, Tree: p.Tree, Snapshot: p.Snapshot, PlanHash: p.Hash(), Packages: p.Shards[3], State: "PASS", RunID: 1}
		if bad {
			o.Tree = p.Commit
		}
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fixture" {
				t.Error("missing fixed origin auth")
			}
			if r.URL.Path == "/report" {
				json.NewEncoder(w).Encode(o)
				return
			}
			w.Write([]byte(`{"runs":[{"status":"success","workflows":[{"tasks":[{"cubes":[{"artifacts":[{"local_path":"report.json","status":"success","download_url":"/report"}]}]}]}]}]}`))
		}))
		c := &Client{site: SourceCraft, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}
		adapter := CIProvider{Client: c}
		got, found, e := adapter.Observe(context.Background(), p, 3)
		if bad && e == nil || !bad && (e != nil || !found || got.State != "PASS") {
			t.Fatal(got, found, e)
		}
		if _, e = adapter.sourceCraftArtifact(context.Background(), "https://evil.invalid/report"); e == nil {
			t.Fatal("untrusted artifact URL")
		}
		s.Close()
	}
}

func TestBuildArtifactDownloadRejectsForeignRedirect(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://evil.invalid/steal")
		w.WriteHeader(302)
	}))
	defer s.Close()
	c := &Client{site: GitHub, base: s.URL, http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, token: func(Site) (string, error) { return "fixture", nil }}
	if _, e := c.downloadCI(context.Background(), "/artifact"); e == nil {
		t.Fatal("credential destination not checked")
	}
}

// 30.11: runs older than the commit's first dispatch are not read whole.
func TestSourceCraftRunsSkipsRunsBeforeDispatch(t *testing.T) {
	details := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/cicd/runs/") {
			details++
			w.Write([]byte(`{"slug":"x","workflows":[]}`))
			return
		}
		w.Write([]byte(`{"runs":[{"slug":"2","dates":{"created_at":"2026-11-30T08:00:00Z"}},{"slug":"1","dates":{"created_at":"2026-11-29T08:00:00Z"}}]}`))
	}))
	defer s.Close()
	c := &Client{site: SourceCraft, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}
	adapter := CIProvider{Client: c, public: true}
	runs, err := adapter.sourceCraftRuns(context.Background(), time.Date(2026, 11, 30, 7, 58, 0, 0, time.UTC))
	if err != nil || len(runs) != 1 || details != 1 {
		t.Fatal(runs, details, err)
	}
}

func TestSourceCraftFailureLogMatchesCube(t *testing.T) {
	const path = "/repos/lda6994/mcpshka/cicd/logs/run-9/distributed/distributed-shard/shard"
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != path || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected CI log request: %s", r.URL)
		}
		switch r.URL.Query().Get("page") {
		case "1":
			w.Write([]byte(`{"logs":"MCPSHKA_SHARD_FAILURE begin\nexample_test.go:42:", "page_complete":true,"done":true}`))
		case "2":
			w.Write([]byte(`{"logs":" mismatch\nMCPSHKA_SHARD_FAILURE end\n", "done":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	p := CIProvider{public: true, Client: &Client{site: SourceCraft, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}}
	got := p.sourceCraftFailure(context.Background(), "run-9", "distributed", "distributed-shard", "shard")
	if got != "example_test.go:42: mismatch" || calls != 2 {
		t.Fatal(got, calls)
	}
}
