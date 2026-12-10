package distributedci

import (
	"context"
	"testing"
	"time"
)

type stuckSite struct {
	fakeSite
	reported []int
}

func (s *stuckSite) Stuck(_ context.Context, _ Plan, n int, _ string) {
	s.reported = append(s.reported, n)
}

// 30.11: a stuck shard is reported to its site (cancel + quarantine) and
// moves on; a red package never does, even when every package is red.
func TestStuckShardReportedAndMovedRedNeverMoves(t *testing.T) {
	p := fixture(t)
	d := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	order := Assignment(0, d)
	stuck := &stuckSite{fakeSite: fakeSite{name: order[0], state: "INFRA_FAIL"}}
	next := &fakeSite{name: order[1]}
	r := Drive(context.Background(), p, []Provider{stuck, next}, d, true)
	if r.State != "RUNNING" || next.starts == 0 || len(stuck.reported) == 0 {
		t.Fatalf("stuck shard not moved: %+v starts=%d reported=%v", r, next.starts, stuck.reported)
	}
	stuck.reported = nil
	Drive(context.Background(), p, []Provider{stuck, next}, d, false)
	if len(stuck.reported) != 0 {
		t.Fatal("status read cancelled a run")
	}
	red := &fakeSite{name: order[0], state: "CODE_FAIL"}
	if r = Drive(context.Background(), p, []Provider{red, &fakeSite{name: order[1]}}, d, true); r.State != "FAILED" {
		t.Fatalf("red shard moved: %+v", r)
	}
}
