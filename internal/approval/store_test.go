package approval

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGrantConsumeIsBoundAndSingleUse(t *testing.T) {
	store := New(t.TempDir())
	req, err := store.Request("rm", []string{"-f", "target"}, "/root/repos/test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	token, granted, err := store.Grant(req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if granted.State != StateGranted || token == "" {
		t.Fatalf("grant=%+v token=%q", granted, token)
	}
	if _, err := store.Validate(token, "rm", []string{"-f", "other"}, "/root/repos/test"); err == nil {
		t.Fatal("mismatched args accepted")
	}
	consumed, err := store.Consume(token, "rm", []string{"-f", "target"}, "/root/repos/test")
	if err != nil {
		t.Fatal(err)
	}
	if consumed.State != StateConsumed {
		t.Fatalf("state=%s", consumed.State)
	}
	if _, err := store.Consume(token, "rm", []string{"-f", "target"}, "/root/repos/test"); err == nil {
		t.Fatal("token reused")
	}
}

func TestTokenIsNotPersisted(t *testing.T) {
	root := t.TempDir()
	store := New(root)
	req, err := store.Request("rm", []string{"x"}, "/tmp", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := store.Grant(req.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, req.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 || strings.Contains(string(data), parts[1]) {
		t.Fatal("plaintext approval secret persisted")
	}
}

func TestExpiredApprovalRejected(t *testing.T) {
	store := New(t.TempDir())
	req, err := store.Request("rm", []string{"x"}, "/tmp", time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	if _, _, err := store.Grant(req.ID); err == nil {
		t.Fatal("expired request granted")
	}
	status, err := store.Status(req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateExpired {
		t.Fatalf("state=%s", status.State)
	}
}

func TestConcurrentConsumeOnlyOnce(t *testing.T) {
	store := New(t.TempDir())
	req, err := store.Request("rm", []string{"x"}, "/tmp", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := store.Grant(req.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ok int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.Consume(token, "rm", []string{"x"}, "/tmp"); err == nil {
				atomic.AddInt32(&ok, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("successful consumes=%d want=1", ok)
	}
}
