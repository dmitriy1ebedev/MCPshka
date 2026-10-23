package projectlease

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestStaleReleaseOnlyForGoneHolders(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("stale release is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	if _, err := s.AcquireTracked(root, "dead-chat", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewStaleRelease(root, time.Now()); err == nil || !strings.Contains(err.Error(), "holder may be alive") {
		t.Fatal("fresh lease offered for release", err)
	}
	later := time.Now().Add(3 * time.Hour)
	p, err := s.PreviewStaleRelease(root, later)
	if err != nil || p.Owner != "dead-chat" || p.RecordSHA256 == "" {
		t.Fatal("stale lease not planned", p, err)
	}
	tampered := p
	tampered.RecordSHA256 = strings.Repeat("0", 64)
	if _, err := s.ReleaseStale(tampered, later); err == nil {
		t.Fatal("changed record released")
	}
	out, err := s.ReleaseStale(p, later)
	if err != nil || !out.Released {
		t.Fatal("stale lease not released", out, err)
	}
	if st, _ := s.Status(root); st.Held {
		t.Fatal("lease still held")
	}
	if _, err := s.ReleaseStale(p, later); err == nil {
		t.Fatal("release replayed on an absent lease")
	}
}

func TestStaleAfterRebootUsesGraceSinceBoot(t *testing.T) {
	boot := time.Date(2026, 10, 22, 17, 15, 0, 0, time.UTC)
	old := hostBootTime
	hostBootTime = func() time.Time { return boot }
	t.Cleanup(func() { hostBootTime = old })
	beforeBoot := boot.Add(-10 * time.Minute)
	if silent, limit := staleSince(beforeBoot, boot.Add(5*time.Minute)); limit != RebootGrace || silent >= limit {
		t.Fatal("pre-boot heartbeat stale before the grace passed", silent, limit)
	}
	if silent, limit := staleSince(beforeBoot, boot.Add(RebootGrace+time.Minute)); silent < limit {
		t.Fatal("pre-boot heartbeat still held after the grace", silent, limit)
	}
	afterBoot := boot.Add(time.Minute)
	if silent, limit := staleSince(afterBoot, afterBoot.Add(time.Hour)); limit != StaleLeaseAge || silent >= limit {
		t.Fatal("post-boot heartbeat lost the 2 h rule", silent, limit)
	}
	hostBootTime = func() time.Time { return time.Time{} }
	if _, limit := staleSince(beforeBoot, boot.Add(time.Hour)); limit != StaleLeaseAge {
		t.Fatal("unknown boot time must keep the 2 h rule")
	}
}

func TestStaleReleaseForEndedAgentTask(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("stale release is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	if _, err := s.AcquireTracked(root, "codex-diag", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	defer func(f func(string, time.Time, time.Time) bool) { endedAgentHolder = f }(endedAgentHolder)
	endedAgentHolder = func(string, time.Time, time.Time) bool { return false }
	if _, err := s.PreviewStaleRelease(root, time.Now()); err == nil {
		t.Fatal("fresh lease of a possibly live holder offered")
	}
	endedAgentHolder = func(r string, _, _ time.Time) bool { return r == root }
	if p, err := s.PreviewStaleRelease(root, time.Now()); err != nil || p.Owner != "codex-diag" {
		t.Fatal("ended agent task lease not planned", p, err)
	}
}
