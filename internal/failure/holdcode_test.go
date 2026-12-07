package failure

import "testing"

func TestHoldCodeNamesTheCheck(t *testing.T) {
	cases := map[string]string{
		"sealed api image differs from its receipt: HOLD":  "HOLD_SEALED_API_IMAGE_DIFFERS",
		"HOLD: public shard workflow unavailable: x":       "HOLD_PUBLIC_SHARD_WORKFLOW_UNAVAILABLE",
		"process fencing unverified: exit 1":               "HOLD_PROCESS_FENCING_UNVERIFIED",
		"index.lock is 3 min old (< 5): retry later: HOLD": "HOLD_INDEX_LOCK_IS_MIN",
		"": "HOLD_REASON_UNCLASSIFIED",
	}
	for in, want := range cases {
		if got := HoldCode(in); got != want {
			t.Errorf("HoldCode(%q) = %q, want %q", in, got, want)
		}
	}
}
