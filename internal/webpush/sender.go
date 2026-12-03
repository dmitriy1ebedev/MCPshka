package webpush

import (
	"context"
	"strings"
	"time"

	"mcpshka/internal/notify"
)

// Sender delivers owner events of the notify feed as pushes.
type Sender struct {
	Store   *Store
	Subject string // https origin of the portal (VAPID "sub")
	MaxAge  time.Duration
}

var severityTitle = map[string]string{"BLOCKED": "MCPshka ждёт вас", "FAILED": "MCPshka: сбой", "WARNING": "MCPshka: внимание"}

// Link is where tapping the push leads: a Face ID challenge opens its short
// approval link, everything else the owner portal.
func Link(e notify.Event) string {
	if e.Ref != nil && e.Ref.Kind == "face-id-renewal" {
		return "/connections#face-id"
	}
	if e.Ref != nil && e.Ref.Kind == "challenge" {
		id := strings.TrimPrefix(e.Ref.ID, "approval/")
		if len(id) >= 8 && strings.Trim(id[:8], "0123456789abcdef") == "" {
			return "/approval/" + id[:8]
		}
	}
	return "/connections"
}

func (s Sender) Send(ctx context.Context, e notify.Event, key string) (string, error) {
	if s.Store == nil {
		return "not_delivered", nil
	}
	maxAge := s.MaxAge
	if maxAge == 0 {
		maxAge = 2 * time.Hour
	}
	// An event that was already old when pushes were switched on is not news.
	if time.Since(e.ObservedAt) > maxAge {
		return "not_delivered", nil
	}
	title := severityTitle[e.Severity]
	if title == "" {
		title = "MCPshka"
	}
	n, err := s.Store.Send(ctx, s.Subject, Message{Title: title, Body: e.Message, URL: Link(e), Tag: key})
	if err != nil {
		// A push service refusal or network error is a non-delivery: the feed
		// retries with backoff; Topic keeps a late duplicate from stacking.
		return "not_delivered", nil
	}
	if n == 0 {
		return "not_delivered", nil
	}
	return "delivered", nil
}
