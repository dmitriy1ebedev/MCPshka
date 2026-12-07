package artifacts

import (
	"strings"
	"testing"
	"time"
)

// MCP-280: uploads that expired while receiving stop holding the owner's
// quota; another owner's expired uploads are not touched.
func TestBeginReclaimsOwnExpiredUploads(t *testing.T) {
	i, _ := uploadFixture(t)
	start := time.Now()
	i.now = func() time.Time { return start }
	for n := range 4 {
		if _, e := i.Begin("chat", string(rune('a'+n)), "file.bin", MaxUploadSize, strings.Repeat("a", 64)); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := i.Begin("other", "x", "file.bin", 1, strings.Repeat("a", 64)); e == nil {
		t.Fatal("quota not reached")
	}
	i.now = func() time.Time { return start.Add(25 * time.Hour) }
	if _, e := i.Begin("other", "x", "file.bin", 1, strings.Repeat("a", 64)); e == nil {
		t.Fatal("another owner's expired uploads were reclaimed")
	}
	u, e := i.Begin("chat", "fresh", "file.bin", 1, strings.Repeat("a", 64))
	if e != nil || u.State != "receiving" {
		t.Fatal("own expired uploads still hold the quota", u, e)
	}
}

// 07.12: old completed artifacts of any owner held the whole quota.
func TestBeginReclaimsStaleReadyArtifacts(t *testing.T) {
	i, _ := uploadFixture(t)
	start := time.Now()
	i.now = func() time.Time { return start }
	data := []byte("x")
	for n := range MaxInboxFiles {
		u, e := i.Begin("other", string(rune('a'+n)), "f.bin", 1, digest(data))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = i.Chunk("other", u.ID, 0, data); e != nil {
			t.Fatal(e)
		}
		if u, e = i.Finish("other", u.ID); e != nil || u.State != "ready" {
			t.Fatal(u, e)
		}
	}
	i.now = func() time.Time { return start.Add(3 * 24 * time.Hour) }
	if _, e := i.Begin("chat", "x", "f.bin", 1, digest(data)); e == nil {
		t.Fatal("fresh ready artifacts were reclaimed")
	}
	i.now = func() time.Time { return start.Add(7*24*time.Hour + time.Minute) }
	if u, e := i.Begin("chat", "x", "f.bin", 1, digest(data)); e != nil || u.State != "receiving" {
		t.Fatal("stale ready artifacts still hold the quota", u, e)
	}
}
