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

func TestDistributedGitVerseCancelsOnlyThePinnedActiveRun(t *testing.T) {
	const branch = "ci/aaaaaaaaaaaa/shard-1"
	snapshot := strings.Repeat("b", 40)
	cancels := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/actions/workflows/distributed.yml/runs") && r.URL.Query().Get("branch") == "":
			_ = json.NewEncoder(w).Encode(map[string]any{"runs": []map[string]any{
				{"id": 10, "ref": "refs/heads/" + branch, "commit_sha": snapshot, "status": "running"},
				{"id": 11, "ref": "refs/heads/" + branch, "commit_sha": strings.Repeat("c", 40), "status": "running"},
				{"id": 12, "ref": "refs/heads/" + branch, "commit_sha": snapshot, "status": "completed"},
				{"id": 13, "ref": "refs/heads/main", "commit_sha": snapshot, "status": "running"},
			}})
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/actions/runs/10/cancel"):
			cancels++
			w.WriteHeader(http.StatusCreated)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer s.Close()
	adapter := CIProvider{public: true, Client: &Client{site: GitVerse, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}}
	if err := adapter.cancelRef(context.Background(), branch, snapshot); err != nil || cancels != 1 {
		t.Fatalf("cancels=%d err=%v", cancels, err)
	}
}

func TestDistributedPublicRunningShardExpiresAfterTwentyMinutes(t *testing.T) {
	p, err := distributedci.NewPlan(strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), []string{"m/a", "m/b", "m/c", "m/d"}, nil, nil, 4)
	if err != nil {
		t.Fatal(err)
	}
	p.Digest = strings.Repeat("d", 64)
	branch := distributedci.ShardRef(p, 0)
	for _, age := range []time.Duration{19 * time.Minute, 21 * time.Minute} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/actions/runs"):
				if r.URL.Query().Get("branch") != branch {
					_, _ = w.Write([]byte(`{"workflow_runs":[]}`))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []map[string]any{
					{"id": 3, "head_branch": branch, "head_sha": p.Snapshot, "path": ".github/workflows/distributed.yml", "created_at": time.Now().Add(-age)},
				}})
			case strings.HasSuffix(r.URL.Path, "/actions/runs/3/jobs"):
				_, _ = w.Write([]byte(`{"jobs":[{"id":4,"name":"distributed-shard","status":"in_progress"}]}`))
			default:
				t.Errorf("unexpected request %s", r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		adapter := CIProvider{public: true, Client: &Client{site: GitHub, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}}
		o, found, err := adapter.Observe(context.Background(), p, 0)
		s.Close()
		want := "RUNNING"
		if age > 20*time.Minute {
			want = "INFRA_FAIL"
		}
		if err != nil || !found || o.State != want || o.Seconds < age.Seconds() {
			t.Fatalf("age %s: %+v, %v", age, o, err)
		}
	}
}
