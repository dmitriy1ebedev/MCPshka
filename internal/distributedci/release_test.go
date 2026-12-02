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
	states  map[int]string
	started []int
	stuck   []int
}

func (s *releaseSite) Observe(ctx context.Context, p Plan, n int) (Observation, bool, error) {
	s.state = s.states[n]
	return s.fakeSite.Observe(ctx, p, n)
}
func (s *releaseSite) Start(_ context.Context, _ Plan, n int) error {
	s.started = append(s.started, n)
	s.states[n] = "RUNNING"
	return nil
}
func (s *releaseSite) Stuck(_ context.Context, _ Plan, n int, _ string) {
	s.stuck = append(s.stuck, n)
	s.down = true
}

// S5.FAST.4: a release shard whose primary site is unavailable or stuck
// goes to the next live site in the candidate's rotation; H96 builds only
// when every site is out.
func TestReleaseShardsFailOverToLiveSitesBeforeH96(t *testing.T) {
	for _, tc := range []struct {
		name        string
		down, stuck []int
		want        map[int]string // shard -> site; "module" for H96
	}{
		{"one-site-down", []int{1}, nil, map[int]string{0: "github", 1: "moshub", 2: "moshub", 3: "sourcecraft"}},
		{"all-sites-down", []int{0, 1, 2, 3}, nil, map[int]string{0: "module", 1: "module", 2: "module", 3: "module"}},
		{"stuck", nil, []int{0}, map[int]string{0: "gitverse", 1: "gitverse", 2: "moshub", 3: "sourcecraft"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture(t)
			p.Digest = strings.Repeat("d", 64)
			p.Commit = strings.Repeat("0", 40)
			p.Packages = append(p.Packages, "mcpshka/extra")
			p.Shards = append(p.Shards, []string{"mcpshka/extra"})
			var providers []Provider
			byName := map[string]*releaseSite{}
			for n, name := range Sites {
				site := &releaseSite{fakeSite: fakeSite{name: name, down: slices.Contains(tc.down, n)}, states: map[int]string{}}
				if slices.Contains(tc.stuck, n) {
					site.states[n] = "INFRA_FAIL"
				}
				byName[name] = site
				providers = append(providers, site)
			}
			day := time.Now()
			r := Drive(context.Background(), p, providers, day, true)
			for n, row := range r.Shards {
				want := tc.want[n]
				if want == "module" {
					if row.Provider != "module" || row.State != "REQUIRED" {
						t.Fatalf("shard %d: %+v", n, row)
					}
					continue
				}
				if row.Provider != want || !slices.Contains(byName[want].started, n) {
					t.Fatalf("shard %d: %+v, want %s (starts %v)", n, row, want, byName[want].started)
				}
				byName[want].states[n] = "PASS"
			}
			for n := range tc.stuck {
				if site := byName[Sites[tc.stuck[n]]]; !slices.Equal(site.stuck, []int{tc.stuck[n]}) {
					t.Fatalf("stuck shard not reported for cancellation and quarantine: %v", site.stuck)
				}
			}
			r = Drive(context.Background(), p, providers, day.Add(24*time.Hour), false)
			for n, row := range r.Shards {
				if tc.want[n] == "module" {
					if row.Provider != "module" {
						t.Fatalf("shard %d: %+v", n, row)
					}
				} else if row.Provider != tc.want[n] || row.State != "PASS" {
					t.Fatalf("shard %d after rotation: %+v", n, row)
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
