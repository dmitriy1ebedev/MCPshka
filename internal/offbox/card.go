package offbox

import (
	"context"
	"strings"
	"time"

	"mcpshka/internal/runnerhub"
)

const CardTestPrefix = "/root/repos/wt/card-ship-"
const cardSiteWait = 90 * time.Second
const RestartedFallback = "no H96 route after a restart: run project_test again"

type cardTestKey struct{}

func cardTestJob(j runnerhub.Job) bool {
	return j.Project == "/root/repos/mcpshka" && strings.HasPrefix(j.Workdir, CardTestPrefix)
}

func cardSiteExpired(j runnerhub.Job, now time.Time) bool {
	return cardTestJob(j) && now.Sub(j.Created) >= cardSiteWait
}

// WithCardTest enables targeted site routing for an internal card checkout.
func WithCardTest(ctx context.Context, root string) context.Context {
	return context.WithValue(ctx, cardTestKey{}, root)
}

func IsCardTest(ctx context.Context, root string) bool {
	marked, ok := ctx.Value(cardTestKey{}).(string)
	return ok && marked != "" && marked == root
}
