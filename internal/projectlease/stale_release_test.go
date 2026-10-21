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
