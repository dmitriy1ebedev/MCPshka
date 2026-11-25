package homeguard

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestReviveStartsOnlyCrashedContainers(t *testing.T) {
	now := time.Date(2026, 11, 25, 5, 0, 0, 0, time.UTC)
	state := map[string]string{
		"zigbee2mqtt": "exited 1 2026-11-25T04:46:00.5Z", // adapter disconnect
		"mosquitto":   "exited 143 2026-11-25T04:00:00Z",  // docker stop: the owner's
	}
	var started []string
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if args[0] == "start" {
			started = append(started, args[1])
			return nil, nil
		}
		return []byte(state[args[len(args)-1]] + "\n"), nil
	}
	var r Reviver
	lines := r.Revive(context.Background(), run, now)
	if len(started) != 1 || started[0] != "zigbee2mqtt" || len(lines) != 1 || !strings.Contains(lines[0], "exit 1") {
		t.Fatalf("started %v lines %v", started, lines)
	}
	for i := 1; i < 5; i++ {
		r.Revive(context.Background(), run, now.Add(time.Duration(i)*time.Minute))
	}
	if len(started) != reviveBudget {
		t.Fatalf("budget: %d starts in an hour", len(started))
	}
	r.Revive(context.Background(), run, now.Add(61*time.Minute))
	if len(started) != reviveBudget+1 {
		t.Fatalf("budget must free after an hour: %d", len(started))
	}
	state["zigbee2mqtt"] = "exited 1 2026-11-20T04:46:00Z"
	if r.Revive(context.Background(), run, now.Add(3*time.Hour)); len(started) != reviveBudget+1 {
		t.Fatal("an exit older than a day must be left alone")
	}
}
