package notify

import (
	"strings"
	"testing"
	"time"
)

func TestChallengeMessageSaysTapAndUntil(t *testing.T) {
	if m := challengeMessage(time.Time{}); !strings.Contains(m, "нажмите") {
		t.Fatal(m)
	}
	until := time.Date(2026, 12, 1, 16, 48, 0, 0, time.UTC)
	if m := challengeMessage(until); !strings.Contains(m, "до "+until.Local().Format("15:04")) {
		t.Fatal(m)
	}
}
