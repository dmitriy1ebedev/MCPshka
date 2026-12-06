package releasequeue

import (
	"errors"
	"strconv"
	"strings"
)

func nextShipAttempt(old Item, commit string) (int, error) {
	if old.Commit != commit {
		return 1, nil
	}
	attempt := max(1, old.Attempt)
	// A failed preparation is terminal, so cancel leaves its receipt intact.
	if old.Stage == "FAILED" && (strings.HasPrefix(old.Detail, "TEST_FAILED:") || strings.HasPrefix(old.Detail, "TEST_LOST:")) {
		if attempt >= 9 {
			return 0, errors.New("test attempt limit reached for this commit; queue a new commit")
		}
		attempt++
	}
	return attempt, nil
}

func approvalStep(attempt int) string {
	if attempt <= 1 {
		return "approve"
	}
	return "approve:attempt-" + strconv.Itoa(attempt)
}
