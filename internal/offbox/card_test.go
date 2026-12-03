package offbox

import (
	"context"
	"testing"
	"time"

	"mcpshka/internal/runnerhub"
)

func TestCardTestRoutingIsBoundToCheckout(t *testing.T) {
	ctx := context.Background()
	const checkout = CardTestPrefix + "123"
	if IsCardTest(ctx, checkout) || IsCardTest(WithCardTest(ctx, checkout), "/root/repos/mcpshka") {
		t.Fatal("ordinary or unrelated request received card test routing")
	}
	if !IsCardTest(WithCardTest(ctx, checkout), checkout) {
		t.Fatal("card checkout lost targeted routing")
	}
}

func TestCardTestSiteWaitLeavesTimeForH96(t *testing.T) {
	now := time.Now()
	job := runnerhub.Job{Project: "/root/repos/mcpshka", Workdir: CardTestPrefix + "123", Created: now}
	if cardSiteExpired(job, now.Add(89*time.Second)) || !cardSiteExpired(job, now.Add(90*time.Second)) {
		t.Fatal("card fallback deadline differs from the runner wait")
	}
	job.Workdir = "/root/repos/mcpshka"
	if cardSiteExpired(job, now.Add(90*time.Second)) {
		t.Fatal("ordinary jobs must keep the normal site wait")
	}
}
