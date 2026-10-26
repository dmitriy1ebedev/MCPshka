package roadmaprun

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPTestOwnsCleanHeadSealedJob(t *testing.T) {
	for _, tc := range []struct {
		name, state       string
		dirty, move       bool
		builtin, unsealed bool
		want              string
	}{
		{name: "success", state: "done"}, {name: "failure", state: "failed", want: "admission unverified"}, {name: "dirty", state: "done", dirty: true, want: "clean HEAD"}, {name: "moved", state: "done", move: true, want: "changed"}, {name: "unknown", state: "unknown", want: "UNKNOWN"},
		{name: "builtin", state: "done", builtin: true, want: "project_onboard"},
		{name: "unsealed", state: "done", unsealed: true, want: "not bound"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contexts, tests, started := 0, 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Method string `json:"method"`
					Params struct {
						Name      string         `json:"name"`
						Arguments map[string]any `json:"arguments"`
					} `json:"params"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				var out any = map[string]any{}
				switch req.Params.Name {
				case "project_context":
					contexts++
					head := "h1"
					if contexts > 1 && tc.move {
						head = "h2"
					}
					source := "registered"
					if tc.builtin {
						source = "builtin"
					}
					out = map[string]any{"profile": "example", "profile_source": source, "revision": head, "git": map[string]any{"dirty": tc.dirty}}
				case "project_test":
					tests++
					if _, ok := req.Params.Arguments["packages"]; ok {
						t.Error("unsealed test")
					}
					if req.Params.Arguments["idempotency_key"] != "key" || req.Params.Arguments["lease_token"] != "token" {
						t.Error("identity lost")
					}
					job := map[string]any{"id": "job1"}
					if !tc.unsealed {
						job["external"] = map[string]any{"runtime": "mcpshka-workbench/v1"}
					}
					out = map[string]any{"job": job}
				case "job_wait":
					out = map[string]any{"status": map[string]any{"state": tc.state, "exit_code": 0, "resources_released": true}, "stderr": "admission unverified"}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"structuredContent": out}})
			}))
			defer server.Close()
			job, head, next, err := HTTPTest(server.URL, "")(context.Background(), "/p", "token", "key", func(id string) error {
				started++
				if id != "job1" {
					t.Error(id)
				}
				return nil
			})
			if tc.want == "" {
				if err != nil || next != "" || job != "job1" || head != "h1" || tests != 1 || started != 1 {
					t.Fatalf("%q %q %q %v", job, head, next, err)
				}
			} else if !strings.Contains(next+" "+func() string {
				if err != nil {
					return err.Error()
				}
				return ""
			}(), tc.want) {
				t.Fatalf("next=%s err=%v", next, err)
			}
		})
	}
}
