package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mcpshka/internal/authn"
	"mcpshka/internal/jobs"
	"mcpshka/internal/mcpserver"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/tools/adminops"
)

func TestLeaseResumeWithOriginalBearer(t *testing.T) {
	const bearerA, bearerB = "e2e-client-a", "e2e-client-b"
	const ownerA, ownerB = "client-a", "client-b"
	const sessionA, sessionB = "admin-a", "admin-b"
	credentials := authn.Registry{Version: 1, Credentials: []authn.Credential{
		{ID: ownerA, TokenSHA256: authn.HashToken(bearerA), Role: "operator", Scopes: []string{"*"}},
		{ID: ownerB, TokenSHA256: authn.HashToken(bearerB), Role: "operator", Scopes: []string{"*"}},
	}}
	raw, err := json.Marshal(credentials)
	if err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(registry, raw, 0600); err != nil {
		t.Fatal(err)
	}
	authenticator, err := authn.New(registry, "")
	if err != nil {
		t.Fatal(err)
	}
	var activeA atomic.Bool
	activeA.Store(true)
	readSession := func(_ context.Context, session, owner string) (rootbroker.AdminSessionView, error) {
		var view rootbroker.AdminSessionView
		switch {
		case (session == "" || session == sessionA) && owner == ownerA:
			view.ID, view.Owner, view.State = sessionA, ownerA, "expired"
			if activeA.Load() {
				view.State = "active"
			}
		case session == sessionB && owner == ownerB:
			view.ID, view.Owner, view.State = sessionB, ownerB, "active"
		default:
			view.State = "not_found"
		}
		return view, nil
	}
	s := newStandWithHandler(t, func(m *jobs.Manager) http.Handler {
		next := mcpserver.HTTPHandler(m, authenticator)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(adminops.WithSessionStatusReader(r.Context(), readSession)))
		})
	})
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.email=e2e@x", "-c", "user.name=e2e", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", s.work}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}

	first := s.connectWithBearer(bearerA)
	var old projectlease.AcquireResult
	_, acquireErr := call(t, first, "project_lease_acquire", map[string]any{
		"path": s.work, "owner": "shared-display-name", "idempotency_key": "original-acquire",
	}, &old)
	first.Close()
	if acquireErr != "" || old.Token == "" {
		t.Fatalf("acquire: %s", acquireErr)
	}
	work := filepath.Join(s.work, "unfinished.txt")
	if err := os.WriteFile(work, []byte("unfinished work"), 0600); err != nil {
		t.Fatal(err)
	}

	a := s.connectWithBearer(bearerA)
	defer a.Close()
	b := s.connectWithBearer(bearerB)
	defer b.Close()
	args := map[string]any{"path": s.work, "owner": "shared-display-name", "idempotency_key": "resume-without-token"}
	args["admin_session_id"] = sessionB
	if _, e := call(t, b, "project_lease_resume", args, nil); !strings.Contains(e, "LEASE_PRINCIPAL_UNVERIFIED") {
		t.Fatalf("different bearer with its own admin session: %s", e)
	}
	if _, e := call(t, a, "project_lease_resume", args, nil); !strings.Contains(e, "LEASE_ADMIN_SESSION_REQUIRED") {
		t.Fatalf("original bearer with the other client's session: %s", e)
	}
	delete(args, "admin_session_id")
	var next projectlease.AcquireResult
	if _, e := call(t, a, "project_lease_resume", args, &next); e != "" {
		t.Fatalf("resume in new MCP session: %s", e)
	}
	if next.Token == "" || next.Token == old.Token || next.Status.Generation != old.Status.Generation+1 || next.Status.LeaseID != old.Status.LeaseID {
		t.Fatal("resume did not fence the old token")
	}
	if got, err := os.ReadFile(work); err != nil || string(got) != "unfinished work" {
		t.Fatalf("resume changed the worktree file: %q, %v", got, err)
	}
	if _, e := call(t, b, "project_lease_resume", args, nil); !strings.Contains(e, "LEASE_PRINCIPAL_UNVERIFIED") {
		t.Fatalf("different bearer replaying the successful request: %s", e)
	}
	var replay projectlease.AcquireResult
	if _, e := call(t, a, "project_lease_resume", args, &replay); e != "" || replay.Token != next.Token || replay.Status.Generation != next.Status.Generation {
		t.Fatalf("idempotent resume: %s", e)
	}
	activeA.Store(false)
	if _, e := call(t, a, "project_lease_resume", args, nil); !strings.Contains(e, "LEASE_ADMIN_SESSION_REQUIRED") {
		t.Fatalf("cached resume with an inactive admin session: %s", e)
	}

	target := filepath.Join(s.work, "after-resume.txt")
	write := map[string]any{"path": target, "content_base64": "d3JpdHRlbg==", "idempotency_key": "write-old", "lease_token": old.Token}
	if _, e := call(t, a, "fs_write", write, nil); e == "" {
		t.Fatal("old token still authorized fs_write")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("write with old token changed the target: %v", err)
	}
	write["idempotency_key"], write["lease_token"] = "write-new", next.Token
	if _, e := call(t, a, "fs_write", write, nil); e != "" {
		t.Fatalf("new token refused by fs_write: %s", e)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "written" {
		t.Fatalf("new holder's write: %q, %v", got, err)
	}
}
