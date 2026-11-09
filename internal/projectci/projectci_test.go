package projectci

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fakeGitVerse(t *testing.T, public bool) (*Client, *[]string, *[]string) {
	var api, git []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api = append(api, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("no token on %s", r.URL.Path)
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/repos/dmitriy_1ebedev/diag":
			if public {
				_ = json.NewEncoder(w).Encode(Repo{Name: "diag", Private: false})
				return
			}
			w.WriteHeader(404)
		case r.Method == "POST" && r.URL.Path == "/user/repos":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			_ = json.NewEncoder(w).Encode(Repo{Name: "diag", Private: in["private"] == true, DefaultBranch: "master"})
		case strings.HasSuffix(r.URL.Path, "/actions/runs"):
			_, _ = w.Write([]byte(`{"workflow_runs":[{"id":7,"commit_sha":"` + strings.Repeat("a", 40) + `","status":"in_progress"},{"id":3,"commit_sha":"` + strings.Repeat("b", 40) + `","status":"success"}]}`))
		case strings.HasSuffix(r.URL.Path, "/runs/7/jobs"):
			_, _ = w.Write([]byte(`{"jobs":[{"name":"test","status":"failure"}]}`))
		default:
			w.WriteHeader(200)
		}
	}))
	t.Cleanup(srv.Close)
	old := API
	API = srv.URL
	t.Cleanup(func() { API = old })
	c := &Client{HTTP: srv.Client(), Token: func() (string, error) { return "tok", nil },
		Git: func(_ context.Context, dir string, env []string, args ...string) ([]byte, error) {
			git = append(git, strings.Join(env, ",")+"|"+strings.Join(args, " "))
			return []byte("pushed with tok\n"), nil
		}}
	return c, &api, &git
}

// A new project gets a PRIVATE repo; main is mirrored exactly (forced) and
// the token never shows up in arguments or output.
func TestPublishCreatesPrivateMirror(t *testing.T) {
	c, api, git := fakeGitVerse(t, false)
	sha := strings.Repeat("a", 40)
	res, err := c.Publish(context.Background(), "/root/repos/diag", sha)
	if err != nil || !res.Created || !res.Private {
		t.Fatalf("publish: %+v %v", res, err)
	}
	if !strings.Contains(strings.Join(*api, ";"), "POST /user/repos") {
		t.Fatalf("repo not created: %v", *api)
	}
	push := (*git)[len(*git)-1]
	if !strings.Contains(push, "+"+sha+":refs/heads/main") || strings.Contains(strings.SplitN(push, "|", 2)[1], "tok") {
		t.Fatalf("push: %s", push)
	}
	if strings.Contains(res.Output, "tok") {
		t.Fatal("token leaked into output")
	}
	if _, err := c.Publish(context.Background(), "/root/repos/mcpshka", sha); err == nil {
		t.Fatal("protected MCPshka routed through the mirror")
	}
	if _, err := c.Publish(context.Background(), "/etc", sha); err == nil {
		t.Fatal("path outside /root/repos accepted")
	}
}

func TestPublicRepoRefused(t *testing.T) {
	c, _, git := fakeGitVerse(t, true)
	if _, err := c.Publish(context.Background(), "/root/repos/diag", strings.Repeat("a", 40)); err == nil || !strings.Contains(err.Error(), "PUBLIC") {
		t.Fatalf("public repo: %v", err)
	}
	for _, g := range *git {
		if strings.Contains(g, "push") {
			t.Fatal("pushed to a public repository")
		}
	}
}

func TestStatusVerdict(t *testing.T) {
	c, _, _ := fakeGitVerse(t, false)
	st, err := c.ReadStatus(context.Background(), "/root/repos/diag", strings.Repeat("a", 40))
	if err != nil || st.RunID != 7 || st.State != "FAIL" {
		t.Fatalf("status: %+v %v", st, err)
	}
	st, _ = c.ReadStatus(context.Background(), "/root/repos/diag", strings.Repeat("c", 40))
	if st.State != "NO_RUN" {
		t.Fatalf("no run: %+v", st)
	}
}

func TestFailureExcerptStopsAtFirstError(t *testing.T) {
	log := "a\nsh tests/run_unit.sh\nmissing test python\n##[error]Process completed with exit code 1.\nPost Checkout\n"
	got := FailureExcerpt(log)
	if !strings.Contains(got, "missing test python") || strings.Contains(got, "Post Checkout") {
		t.Fatal(got)
	}
}
