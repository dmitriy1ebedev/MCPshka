package gitprovider

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mcpshka/internal/distributedci"
)

func TestPublicGitVerseReadsOneRunPageForFourShards(t *testing.T) {
	for _, tampered := range []bool{false, true} {
		t.Run(fmt.Sprint("wrong_sha_", tampered), func(t *testing.T) {
			p, err := distributedci.NewPlan(strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40),
				[]string{"mcpshka/a", "mcpshka/b", "mcpshka/c", "mcpshka/d"}, nil, nil, 4)
			if err != nil {
				t.Fatal(err)
			}
			p.Digest = strings.Repeat("d", 64)
			var pages atomic.Int32
			runs := []ciRun{{ID: 99, CommitSHA: strings.Repeat("e", 40), Ref: "refs/heads/unrelated"}}
			for n := range p.Shards {
				sha := p.Snapshot
				if tampered && n == 3 {
					sha = strings.Repeat("f", 40)
				}
				runs = append(runs, ciRun{ID: int64(n + 11), CommitSHA: sha, Ref: "refs/heads/" + distributedci.ShardRef(p, n)})
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/distributed.yml/runs"):
					pages.Add(1)
					if r.URL.Query().Get("branch") != "" {
						t.Error("GitVerse must not receive unsupported branch filter")
					}
					json.NewEncoder(w).Encode(map[string]any{"runs": runs})
				case strings.HasSuffix(r.URL.Path, "/jobs") && !strings.Contains(r.URL.Path, "/runs/99/"):
					json.NewEncoder(w).Encode(map[string]any{"jobs": []ciJob{{ID: 12, Name: "distributed-shard", Status: "queued"}}})
				default:
					t.Errorf("unexpected route %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer s.Close()
			c := &Client{site: GitVerse, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}
			adapter := CIProvider{Client: c, public: true, Repo: t.TempDir()}
			for n := range p.Shards {
				got, ok, err := adapter.Observe(t.Context(), p, n)
				if tampered {
					if !errors.Is(err, distributedci.ErrEvidence) || ok {
						t.Fatalf("mismatched exact ref accepted: %+v %v", got, err)
					}
					break
				}
				if err != nil || !ok || got.RunID != int64(n+11) || got.State != "QUEUED" {
					t.Fatalf("shard %d evidence lost: %+v %v", n, got, err)
				}
			}
			if got := pages.Load(); got != 1 {
				t.Errorf("expected 1 GitVerse listing request, got %d", got)
			}
		})
	}
}
