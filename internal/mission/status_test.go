package mission

import (
	"testing"
	"time"
)

func TestStalledHeartbeatNeverAuthorizesWriter(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		unit string
		age  time.Duration
		want string
	}{
		{"active", time.Hour, "degraded"}, {"inactive", time.Second, "degraded"}, {"active", time.Second, "ok"}, {"unknown", time.Second, "unknown"},
	} {
		r := Evaluate(now, []Observation{{Kind: "agent_task", ID: "task", Path: "/repo", Running: true, UnitState: tc.unit, EvidenceAt: now.Add(-tc.age)}}, nil, true)
		if r.State != tc.want || r.Items[0].NextSafeAction.Tool != "agent_task_status" || r.Items[0].NextSafeAction.Approval != "none" {
			t.Fatalf("%+v: %+v", tc, r)
		}
		if r.IndependentWorkAvailable == nil || *r.IndependentWorkAvailable {
			t.Fatal("busy project offered as free")
		}
	}
}

func TestMissingEvidenceAndIndependentWork(t *testing.T) {
	now := time.Now().UTC()
	for _, at := range []time.Time{{}, now.Add(time.Hour)} {
		r := Evaluate(now, []Observation{{EvidenceAt: at}}, nil, false)
		if r.State != "unknown" || r.Items[0].EvidenceAge != nil || r.IndependentWorkAvailable != nil {
			t.Fatal(r)
		}
	}
	reset := now.Add(time.Hour)
	r := Evaluate(now, []Observation{{Kind: "agent_task", EvidenceAt: now, BlockedBy: []string{"quota"}, ResetAt: reset}}, []string{"/free-worktree"}, true)
	if r.State != "degraded" || !*r.IndependentWorkAvailable || !r.Items[0].NextCheck.Equal(reset) {
		t.Fatal(r)
	}
}
