package projectlease

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/authn"
	"mcpshka/internal/deploy"
	"mcpshka/internal/failure"
	"mcpshka/internal/jobs"
)

func TestResumeOriginalPrincipal(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	m, err := jobs.New(filepath.Join(root, "jobs"), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(0)
	d := deploy.New(s.policy, filepath.Join(root, "deploy"))
	guard := func(string, string) error { return nil }
	background := context.Background()
	as := func(id string) context.Context {
		return authn.WithIdentity(background, authn.Identity{ID: id, Source: "registry"})
	}
	original := as("client-a")
	active := true
	requireAdmin := func(ctx context.Context, id string) error {
		if active && (id == "" || id == "session-a") && authn.Principal(ctx) == "client-a" {
			return nil
		}
		return errors.New("inactive for caller")
	}

	old, err := s.acquire(root, "same-display", strings.Repeat("a", 32), "", "client-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	leaseKey := "leases/" + filepath.Base(s.leasePath(root))
	record, err := s.readRecord(s.leasePath(root))
	if err != nil {
		t.Fatal(err)
	}
	record.AcquiredAt = time.Now().UTC().Add(-time.Hour)
	record.HeartbeatAt = record.AcquiredAt
	put := func(key string, value any) []byte {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.database.Put(key, raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	remove := func(key string, raw []byte) {
		t.Helper()
		if ok, err := s.database.Delete(key, raw); err != nil || !ok {
			t.Fatalf("delete fixture %s: %v", key, err)
		}
	}
	stale := put(leaseKey, record)
	in := ResumeInput{Path: root, Owner: "same-display", AdminSessionID: "session-a", IdempotencyKey: "recover"}
	reject := func(ctx context.Context, req ResumeInput, code string) {
		t.Helper()
		out, err := s.Resume(ctx, req, m, d, guard, requireAdmin)
		details := failure.Details(err)
		if out.Token != "" || details == nil || details.Code != code || details.NextSafeAction.Tool == "" {
			t.Fatalf("want refusal %s with next action, got %v", code, err)
		}
	}

	reject(background, in, "LEASE_PRINCIPAL_UNVERIFIED")
	reject(as("client-b"), in, "LEASE_PRINCIPAL_UNVERIFIED")
	missing := in
	missing.AdminSessionID = ""
	active = false
	reject(original, missing, "LEASE_ADMIN_SESSION_REQUIRED")
	reject(original, in, "LEASE_ADMIN_SESSION_REQUIRED")
	active = true
	legacy := record
	legacy.Principal = ""
	put(leaseKey, legacy)
	reject(original, in, "LEASE_PRINCIPAL_UNVERIFIED")
	put(leaseKey, record)

	const jobKey = "jobs/fixture/metadata.json"
	for _, job := range []jobs.Snapshot{
		{ID: "fixture", Workdir: root, State: jobs.Running},
		{ID: "fixture", Workdir: root, State: jobs.Unknown, ResourcesReleased: true},
	} {
		raw := put(jobKey, job)
		reject(original, in, "project_jobs_unverified")
		remove(jobKey, raw)
	}
	const deployKey = "deploys/e2e02501.json"
	raw := put(deployKey, deploy.Status{DeploymentID: "e2e02501", State: "running", StartedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	reject(original, in, "deployment_state_unverified")
	remove(deployKey, raw)
	current, err := s.database.Get(leaseKey)
	if err != nil || string(current) != string(stale) {
		t.Fatalf("refusal changed the lease record: %v", err)
	}

	name := filepath.Join(root, "unfinished.txt")
	if err := os.WriteFile(name, []byte("unfinished work"), 0600); err != nil {
		t.Fatal(err)
	}
	in = missing
	next, err := s.Resume(original, in, m, d, guard, requireAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if next.Token == "" || next.Token == old.Token || next.Status.Generation != old.Status.Generation+1 || next.Status.LeaseID != old.Status.LeaseID {
		t.Fatal("principal recovery did not rotate the lease")
	}
	if _, err := s.ValidateHolder(root, old.Token); err == nil {
		t.Fatal("old token still authorized")
	}
	if _, err := s.ValidateHolder(root, next.Token); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(name); err != nil || string(got) != "unfinished work" {
		t.Fatalf("unfinished file changed: %q, %v", got, err)
	}
	replay, err := s.Resume(original, in, m, d, guard, requireAdmin)
	if err != nil || replay.Token != next.Token || replay.Status.Generation != next.Status.Generation {
		t.Fatalf("idempotent recovery failed: %v", err)
	}
	active = false
	reject(original, in, "LEASE_ADMIN_SESSION_REQUIRED")
}
