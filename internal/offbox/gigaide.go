package offbox

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
	"time"

	"mcpshka/internal/runnerhub"
	"mcpshka/internal/webpush"
)

func (d *Driver) requestGigaIDE(ctx context.Context, j runnerhub.Job) bool {
	if !gigaBudget(j.Timeout) {
		return false
	}
	workspace := os.Getenv("MCPSHKA_GIGAIDE_WORKSPACE_URL")
	u, err := url.Parse(workspace)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if d.Push == nil {
		return true // The daemon checks jobs queued by short-lived CI drivers.
	}
	// A sleeping workspace answers 404 on its own address; the push must open
	// the page that starts it (GitVerse → GigaIDE), when the owner set one.
	// Without a start page the push leads to MCPshka's connections page, not
	// to the 404 of the sleeping workspace (06.12 owner screenshot).
	open := "/connections"
	if start, err := url.Parse(os.Getenv("MCPSHKA_GIGAIDE_START_URL")); err == nil && start.Scheme == "https" && start.Hostname() != "" && start.User == nil {
		open = start.String()
	}
	queued, err := d.Hub.ReserveGigaIDEOpen(j.ID)
	if err != nil {
		return false
	}
	if queued > 0 {
		d.sendGigaIDE(ctx, webpush.Message{Title: "MCPshka", Body: fmt.Sprintf("Раннер GigaIDE не на связи, ждут задач: %d. Пространство открыто — значит раннер не зарегистрирован: токен на странице «Раннеры»", queued), URL: open, Tag: "gigaide-open"})
	}
	return true
}

func (d *Driver) sendGigaIDE(ctx context.Context, message webpush.Message) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _ = d.Push(ctx, message)
}

func (d *Driver) checkGigaIDEIdle(ctx context.Context) {
	if d.Push == nil {
		return
	}
	if ok, err := d.Hub.ReserveGigaIDEIdle(); err == nil && ok {
		d.sendGigaIDE(ctx, webpush.Message{Title: "MCPshka", Body: "GigaIDE можно остановить", URL: "/connections", Tag: "gigaide-idle"})
	}
}

// ConfigureGigaIDE installs the owner push sender and starts the idle check.
func (d *Driver) ConfigureGigaIDE(ctx context.Context, push func(context.Context, webpush.Message) (int, error)) {
	d.gigaOnce.Do(func() {
		d.Push = push
		go d.watchGigaIDE(ctx)
	})
}

func (d *Driver) watchGigaIDE(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.checkGigaIDEQueue(ctx)
			d.checkGigaIDEIdle(ctx)
		}
	}
}

func (d *Driver) checkGigaIDEQueue(ctx context.Context) {
	if os.Getenv("MCPSHKA_GIGAIDE_WORKSPACE_URL") == "" {
		return
	}
	runners, jobs, err := d.Hub.Snapshot()
	if err != nil {
		return
	}
	for _, job := range jobs {
		if job.State != runnerhub.Queued || !gigaBudget(job.Timeout) {
			continue
		}
		if slices.ContainsFunc(runners, func(r runnerhub.Runner) bool {
			return r.Live(d.Now()) && runnerhub.NeedsMet(job.Needs, r.Caps)
		}) {
			continue
		}
		if d.requestGigaIDE(ctx, job) {
			return
		}
	}
}
