package offbox

import (
	"context"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/runnerhub"
	"mcpshka/internal/webpush"
)

func captureGigaPush(d *Driver) *[]webpush.Message {
	var messages []webpush.Message
	d.Push = func(_ context.Context, m webpush.Message) (int, error) {
		messages = append(messages, m)
		return 1, nil
	}
	return &messages
}

func enqueueGigaTest(t *testing.T, d *Driver, j runnerhub.Job) runnerhub.Job {
	t.Helper()
	next, err := runnerhub.Plan(j.Project, strings.Repeat("b", 40), "go-test", nil, j.Timeout)
	if err != nil {
		t.Fatal(err)
	}
	next.ID = runnerhub.NewJobID()
	next, err = d.Hub.Enqueue(next)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestGigaIDEOpenPush(t *testing.T) {
	workspace := "https://ide.example/workspace"
	t.Setenv("MCPSHKA_GIGAIDE_WORKSPACE_URL", workspace)
	t.Setenv("MCPSHKA_GIGAIDE_VCPU_HOURS_REMAINING", "1")
	d, c, j := testDriver(t)
	messages := captureGigaPush(d)
	if d.requestGigaIDE(t.Context(), j) || len(*messages) != 0 {
		t.Fatal("requested GigaIDE with insufficient budget")
	}
	t.Setenv("MCPSHKA_GIGAIDE_VCPU_HOURS_REMAINING", "2")
	other := enqueueGigaTest(t, d, j)
	if d.step(t.Context(), j.ID, nil) || d.step(t.Context(), other.ID, nil) {
		t.Fatal("must keep the jobs queued for GigaIDE")
	}
	if len(*messages) != 1 || (*messages)[0].Body != "Раннер GigaIDE не на связи, ждут задач: 2. Пространство открыто — значит раннер не зарегистрирован: токен на странице «Раннеры»" || (*messages)[0].URL != "/connections" {
		t.Fatalf("unexpected pushes: %+v", *messages)
	}
	d.Hub = runnerhub.New(d.Hub.Dir)
	d.Hub.Now = c.now
	c.t = c.t.Add(29 * time.Minute)
	next := enqueueGigaTest(t, d, j)
	d.step(t.Context(), next.ID, nil)
	if len(*messages) != 1 {
		t.Fatal("cooldown was lost across restart")
	}
	c.t = c.t.Add(time.Minute)
	d.step(t.Context(), next.ID, nil)
	if len(*messages) != 2 {
		t.Fatal("missing push at the end of the cooldown")
	}
	c.t = c.t.Add(30 * time.Minute)
	tok, _, err := d.Hub.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Hub.Register(tok, "gigaide-live"); err != nil {
		t.Fatal(err)
	}
	d.step(t.Context(), enqueueGigaTest(t, d, j).ID, nil)
	if len(*messages) != 2 {
		t.Fatal("asked to open an already live workspace")
	}
}

func TestGigaIDEOpenPushUsesStartPage(t *testing.T) {
	start := "https://gitverse.example/owner/repo/gigaide"
	t.Setenv("MCPSHKA_GIGAIDE_WORKSPACE_URL", "https://ide.example/workspace")
	t.Setenv("MCPSHKA_GIGAIDE_START_URL", start)
	t.Setenv("MCPSHKA_GIGAIDE_VCPU_HOURS_REMAINING", "2")
	d, _, j := testDriver(t)
	messages := captureGigaPush(d)
	d.step(t.Context(), j.ID, nil)
	if len(*messages) != 1 || (*messages)[0].URL != start {
		t.Fatalf("push must open the start page, a sleeping workspace answers 404: %+v", *messages)
	}
}

func TestGigaIDEIdlePush(t *testing.T) {
	d, c, j := testDriver(t)
	messages := captureGigaPush(d)
	token, _, err := d.Hub.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := d.Hub.Register(token, "gigaide-workspace")
	if err != nil {
		t.Fatal(err)
	}
	poll := func() *runnerhub.Job {
		t.Helper()
		got, err := d.Hub.Poll(id, map[string]string{"go": "1", "sqlite3": "3.46.1+fts5"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	finish := func(j runnerhub.Job) {
		t.Helper()
		if got := poll(); got == nil || got.ID != j.ID {
			t.Fatalf("unexpected job: %+v", got)
		}
		if err := d.Hub.Result(id, j.ID, 0, "ok", ""); err != nil {
			t.Fatal(err)
		}
	}
	finish(j)
	c.t = c.t.Add(10*time.Minute - time.Second)
	poll()
	d.checkGigaIDEIdle(t.Context())
	if len(*messages) != 0 {
		t.Fatal("idle push fired early")
	}
	c.t = c.t.Add(time.Second)
	queued := enqueueGigaTest(t, d, j)
	d.checkGigaIDEIdle(t.Context())
	if len(*messages) != 0 {
		t.Fatal("idle push fired with work queued")
	}
	if _, err := d.Hub.Cancel(queued.ID); err != nil {
		t.Fatal(err)
	}
	d.checkGigaIDEIdle(t.Context())
	d.Hub = runnerhub.New(d.Hub.Dir)
	d.Hub.Now = c.now
	d.checkGigaIDEIdle(t.Context())
	if len(*messages) != 1 || (*messages)[0].Body != "GigaIDE можно остановить" {
		t.Fatalf("unexpected pushes: %+v", *messages)
	}
	finish(enqueueGigaTest(t, d, j))
	c.t = c.t.Add(10 * time.Minute)
	d.checkGigaIDEIdle(t.Context())
	if len(*messages) != 1 {
		t.Fatal("idle push fired for a stale runner")
	}
	poll()
	d.checkGigaIDEIdle(t.Context())
	if len(*messages) != 2 {
		t.Fatal("missing push after the next idle period")
	}
}
