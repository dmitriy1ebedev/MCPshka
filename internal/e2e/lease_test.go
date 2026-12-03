package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/calllog"
	"mcpshka/internal/jobs"
)

// E2E-05 (P0-1): владелец снимает свой lease, пока его job ещё в работе.
// Раньше — OWNER_BUSY и петля повторов (166 отказов, до 54 подряд); теперь
// deferred=true одним вызовом, lease держится до конца job и снимается сам.
// Обрыв клиента посреди ожидания ничего не меняет.
func TestE2E05DeferredLeaseRelease(t *testing.T) {
	s := newStand(t)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.email=e2e@x", "-c", "user.name=e2e", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", s.work}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	cs := s.connect()
	var acq struct {
		Token  string `json:"token"`
		Status struct {
			Held bool `json:"held"`
		} `json:"status"`
	}
	if _, e := call(t, cs, "project_lease_acquire", map[string]any{"path": s.work, "owner": "e2e-05", "idempotency_key": "e2e05-acq"}, &acq); e != "" || acq.Token == "" {
		t.Fatalf("acquire: %s %+v", e, acq.Status)
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.manager.StartWithOptions(sleep, []string{"3"}, s.work, jobs.StartOptions{HolderToken: acq.Token, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var rel struct {
		Released   bool   `json:"released"`
		Deferred   bool   `json:"deferred"`
		WaitingFor string `json:"waiting_for"`
	}
	if _, e := call(t, cs, "project_lease_release", map[string]any{"path": s.work, "token": acq.Token, "idempotency_key": "e2e05-rel"}, &rel); e != "" {
		t.Fatalf("release with own job refused (regression P0-1): %s", e)
	}
	if !rel.Deferred || rel.Released || rel.WaitingFor != job.ID {
		t.Fatalf("release: %+v", rel)
	}
	// Клиент отвалился; новая сессия только ждёт свой job.
	cs.Close()
	cs = s.connect()
	defer cs.Close()
	var w struct {
		Status map[string]any `json:"status"`
		Next   string         `json:"next"`
	}
	for i := 0; ; i++ {
		if _, e := call(t, cs, "job_wait", map[string]any{"job_id": job.ID, "timeout_seconds": 45}, &w); e != "" {
			t.Fatalf("job_wait: %s", e)
		}
		if st, _ := w.Status["state"].(string); st != "running" && st != "queued" {
			break
		}
		if w.Next == "" || !strings.Contains(w.Next, job.ID) {
			t.Fatalf("unfinished job without next: %+v", w)
		}
		if i > 5 {
			t.Fatal("job never finished")
		}
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		var st struct {
			Held bool `json:"held"`
		}
		if _, e := call(t, cs, "project_lease_status", map[string]any{"path": s.work}, &st); e != "" {
			t.Fatalf("status: %s", e)
		}
		if !st.Held {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deferred release did not happen after the job ended")
		}
		time.Sleep(time.Second)
	}
	// P0-5: every call is in the call journal with client, size and outcome.
	calls, err := calllog.Read(filepath.Dir(s.manager.StateDir()))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range calls {
		if c.Client == "e2e" && c.Bytes > 0 && !c.Error {
			seen[c.Tool] = true
		}
	}
	for _, tool := range []string{"project_lease_acquire", "project_lease_release", "job_wait", "project_lease_status"} {
		if !seen[tool] {
			t.Fatalf("call journal lacks %s: %+v", tool, calls)
		}
	}
}
