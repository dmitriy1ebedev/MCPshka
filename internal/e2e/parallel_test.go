package e2e

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// E2E-06: два агента — два проекта — параллельные записи под своими lease без
// ложных блокировок; чужим токеном запись отклоняется без эффекта; чтение
// чужого проекта lease не требует.
func TestE2E06ParallelWriters(t *testing.T) {
	s := newStand(t)
	repos := []string{filepath.Join(s.work, "a"), filepath.Join(s.work, "b")}
	for _, r := range repos {
		for _, args := range [][]string{{"init", "-q", "-b", "main", r}, {"-C", r, "-c", "user.email=e2e@x", "-c", "user.name=e2e", "commit", "-q", "--allow-empty", "-m", "init"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
	}
	tokens := make([]string, 2)
	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for i, r := range repos {
		wg.Add(1)
		go func(i int, r string) {
			defer wg.Done()
			cs := s.connect()
			defer cs.Close()
			var acq struct {
				Token string `json:"token"`
			}
			if _, e := call(t, cs, "project_lease_acquire", map[string]any{"path": r, "owner": "agent-" + r, "idempotency_key": "acq-" + r}, &acq); e != "" || acq.Token == "" {
				errs <- "acquire " + r + ": " + e
				return
			}
			tokens[i] = acq.Token
			for n := 0; n < 5; n++ {
				p := filepath.Join(r, "f", string(rune('0'+n))+".txt")
				args := map[string]any{"path": p, "content_base64": base64.StdEncoding.EncodeToString([]byte(r)), "lease_token": acq.Token, "idempotency_key": "w-" + p}
				if _, e := call(t, cs, "fs_write", args, nil); e != "" {
					errs <- "write " + p + ": " + e
				}
			}
		}(i, r)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error("false block in parallel work: " + e)
	}
	if t.Failed() {
		return
	}
	cs := s.connect()
	defer cs.Close()
	// Чужой токен: отказ, файл не создан.
	stray := filepath.Join(repos[1], "stray.txt")
	if _, e := call(t, cs, "fs_write", map[string]any{"path": stray, "content_base64": "eA==", "lease_token": tokens[0], "idempotency_key": "stray"}, nil); e == "" {
		t.Fatal("write with another project's token accepted")
	}
	if _, err := os.Stat(stray); err == nil {
		t.Fatal("refused write left a file")
	}
	// Чтение чужого проекта под чужим lease — без lease.
	var rd map[string]any
	if _, e := call(t, cs, "fs_read", map[string]any{"path": filepath.Join(repos[0], "f", "0.txt")}, &rd); e != "" {
		t.Fatalf("read blocked by a writer lease: %s", e)
	}
	for _, r := range repos {
		for n := 0; n < 5; n++ {
			if b, err := os.ReadFile(filepath.Join(r, "f", string(rune('0'+n))+".txt")); err != nil || string(b) != r {
				t.Fatalf("lost write %s/%d: %q %v", r, n, b, err)
			}
		}
	}
}
