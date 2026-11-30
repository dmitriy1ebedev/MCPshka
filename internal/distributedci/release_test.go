package distributedci

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

type releaseSite struct {
	fakeSite
	assigned      int
	stateForShard string
	started       []int
	stuck         []int
}

func (s *releaseSite) Observe(ctx context.Context, p Plan, n int) (Observation, bool, error) {
	if n != s.assigned {
		return Observation{}, false, nil
	}
	s.state = s.stateForShard
	return s.fakeSite.Observe(ctx, p, n)
}
func (s *releaseSite) Start(_ context.Context, _ Plan, n int) error {
	s.started = append(s.started, n)
	s.stateForShard = "RUNNING"
	return nil
}
func (s *releaseSite) Stuck(_ context.Context, _ Plan, n int, _ string) {
	s.stuck = append(s.stuck, n)
	s.down = true
}

func TestReleaseShardsUseH96OnlyForUnavailableOrStuckSites(t *testing.T) {
	for _, tc := range []struct {
		name        string
		down, stuck []int
	}{
		{"one-site-down", []int{1}, nil},
		{"all-sites-down", []int{0, 1, 2, 3}, nil},
		{"stuck", nil, []int{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture(t)
			p.Digest = strings.Repeat("d", 64)
			p.Commit = strings.Repeat("0", 40)
			p.Packages = append(p.Packages, "mcpshka/extra")
			p.Shards = append(p.Shards, []string{"mcpshka/extra"})
			var providers []Provider
			var sites []*releaseSite
			for n, name := range Sites {
				site := &releaseSite{fakeSite: fakeSite{name: name, down: slices.Contains(tc.down, n)}, assigned: n}
				if slices.Contains(tc.stuck, n) {
					site.stateForShard = "INFRA_FAIL"
				}
				sites = append(sites, site)
				providers = append(providers, site)
			}
			day := time.Now()
			r := Drive(context.Background(), p, providers, day, true)
			for n, row := range r.Shards {
				if slices.Contains(tc.down, n) || slices.Contains(tc.stuck, n) {
					if row.Provider != "module" || row.State != "REQUIRED" || len(sites[n].started) != 0 {
						t.Fatalf("shard %d: %+v, starts %v", n, row, sites[n].started)
					}
					if slices.Contains(tc.stuck, n) && !slices.Equal(sites[n].stuck, []int{n}) {
						t.Fatalf("shard %d not reported for cancellation and quarantine", n)
					}
				} else {
					if row.Provider != sites[n].name || !slices.Equal(sites[n].started, []int{n}) {
						t.Fatalf("shard %d: %+v, starts %v", n, row, sites[n].started)
					}
					sites[n].stateForShard = "PASS"
				}
			}
			r = Drive(context.Background(), p, providers, day.Add(24*time.Hour), false)
			if r.State != "MODULE_REQUIRED" {
				t.Fatalf("expected only local shards outstanding: %+v", r)
			}
			for n, row := range r.Shards {
				missing := slices.Contains(tc.down, n) || slices.Contains(tc.stuck, n)
				if missing != (row.Provider == "module") || !missing && row.State != "PASS" {
					t.Fatalf("shard %d: %+v", n, row)
				}
			}
		})
	}
}

func TestSnapshotPlanKeepsCountsForOlderControllers(t *testing.T) {
	p := fixture(t)
	digest := strings.Repeat("d", 64)
	counts := map[string]int{"mcpshka/c": 100}
	legacy, err := NewPlan(p.Commit, p.Tree, p.Snapshot, p.Packages, nil, counts, len(Sites))
	if err != nil {
		t.Fatal(err)
	}
	legacy.Digest = digest
	got, err := snapshotPlan(p.Commit, p.Tree, p.Snapshot, digest, p.Packages, nil, counts)
	if err != nil || got.Hash() != legacy.Hash() {
		t.Fatalf("plan hash drifted from the 0.19.8 controller: %v %v %v", got.Shards, legacy.Shards, err)
	}
}
