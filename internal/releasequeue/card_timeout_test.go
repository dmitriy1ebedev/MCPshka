package releasequeue

import "testing"

func TestCardTestTimeoutScales(t *testing.T) {
	for n, want := range map[int]int{1: 420, 7: 420, 10: 600, 40: 1200} {
		if got := cardTestTimeout(n); got != want {
			t.Fatalf("%d packages: %d, want %d", n, got, want)
		}
	}
}
