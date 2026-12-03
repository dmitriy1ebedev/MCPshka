package projectlease

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/deploy"
	"mcpshka/internal/failure"
	"mcpshka/internal/jobs"
)

func TestReleaseIdlePreservesLiveNativeWriter(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	m, err := jobs.New(filepath.Join(root, "jobs"), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(time.Second) })
	m.SetHolderGuard(s.GuardHolder)
	held, err := s.AcquireTracked(root, "owner", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	job, err := m.StartWithOptions(sleep, []string{"1"}, root, jobs.StartOptions{HolderToken: held.Token, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	d := deploy.New(s.policy, filepath.Join(root, "deploys"))
	// A stranger's token cannot defer anything: plain no-effect refusal.
	if _, err := s.ReleaseIdle(root, strings.Repeat("b", len(held.Token)), m, d); !failure.IsNoEffect(err) {
		t.Fatal("non-holder release accepted", err)
	}
	// P0-1: the holder's own running job defers the release instead of a
	// refusal the holder has to poll; the lease stays held meanwhile.
	tick := deferredReleaseTick
	deferredReleaseTick = 20 * time.Millisecond
	t.Cleanup(func() { deferredReleaseTick = tick })
	out, err := s.ReleaseIdle(root, held.Token, m, d)
	if err != nil || !out.Deferred || out.Released || out.WaitingFor != job.ID {
		t.Fatalf("release with own job: %+v %v", out, err)
	}
	if _, err := s.ValidateHolder(root, held.Token); err != nil {
		t.Fatal("deferred release dropped the lease while its job ran", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for s.verifyHolderToken(root, held.Token) == nil {
		if time.Now().After(deadline) {
			t.Fatal("deferred release never completed after the job ended")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if j, err := m.Get(job.ID); err != nil || !(j.State == jobs.Done || j.State == jobs.Failed) {
		t.Fatalf("lease released before its job ended: %+v %v", j, err)
	}
}

func TestReleaseIdleRequiresDeploymentAuthorityForSQLite(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	m, err := jobs.New(filepath.Join(root, "jobs"), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(time.Second) })
	held, err := s.AcquireTracked(root, "owner", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	unknown := deploy.New(s.policy, filepath.Join(t.TempDir(), "deploys"))
	if _, err := s.ReleaseIdle(root, held.Token, m, unknown); !failure.IsNoEffect(err) {
		t.Fatal("unverified deployment permitted release", err)
	}
	if _, err := s.ValidateHolder(root, held.Token); err != nil {
		t.Fatal("unverified deployment lost current holder", err)
	}
	verified := deploy.New(s.policy, filepath.Join(root, "deploys"))
	if _, err := s.ReleaseIdle(root, "incorrect", m, verified); err == nil {
		t.Fatal("incorrect token released holder")
	}
	if _, err := s.ReleaseIdle(root, held.Token, m, verified); err != nil {
		t.Fatal(err)
	}
}
