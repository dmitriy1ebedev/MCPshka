package distributedci

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Provider interface {
	Name() string
	Probe(context.Context) error
	Observe(context.Context, Plan, int) (Observation, bool, error)
	Start(context.Context, Plan, int) error
}

// DispatchJournal distinguishes an unavailable observer for an unattempted
// shard from one that may already have a run for this candidate.
type DispatchJournal interface {
	HasDispatchReservation(Plan, int) bool
}

// StuckReporter is told once a shard of a site is stuck or broken by its
// environment: it cancels that run there and quarantines the site.
type StuckReporter interface {
	Stuck(ctx context.Context, p Plan, shard int, reason string)
}

// Drive observes every site before selecting winners: a red package cannot
// be hidden by a later green retry. Only infrastructure failures fail over.
func Drive(ctx context.Context, p Plan, providers []Provider, day time.Time, start bool) Report {
	r := Report{Schema: Schema, Plan: p, State: "PASS", Trust: "UNTRUSTED", Attempts: []Observation{}}
	release := p.Digest != ""
	available := map[string]Provider{}
	observed := map[string]map[int]Observation{}
	observeHolds := map[int]string{}
	for _, site := range providers {
		if err := site.Probe(ctx); err == nil {
			available[site.Name()] = site
		} else {
			code := "CI_UNAVAILABLE"
			if errors.Is(err, ErrProviderNotConfigured) {
				code = "CI_NOT_CONFIGURED"
			}
			r.Unavailable = append(r.Unavailable, Availability{Provider: site.Name(), Code: code, Detail: probeDetail(err)})
		}
		observed[site.Name()] = map[int]Observation{}
		for n := range p.Shards {
			o, found, e := site.Observe(ctx, p, n)
			if e != nil {
				if errors.Is(e, ErrEvidence) {
					r.State = "HOLD"
					return r
				}
				code := "CI_OBSERVE_FAILED"
				switch {
				case errors.Is(e, ErrObserverPagination):
					code = "CI_OBSERVE_PAGINATION"
				case errors.Is(e, ErrObserverTimeout), errors.Is(e, context.DeadlineExceeded):
					code = "CI_OBSERVE_TIMEOUT"
				}
				if release {
					journal, ok := site.(DispatchJournal)
					if !ok || journal.HasDispatchReservation(p, n) {
						observeHolds[n] = code
					}
				}
				if available[site.Name()] != nil {
					r.Unavailable = append(r.Unavailable, Availability{Provider: site.Name(), Code: code, Detail: probeDetail(e)})
					delete(available, site.Name())
				}
				if !release {
					break
				}
				continue
			}
			if !found {
				continue
			}
			if e = p.Check(o); e != nil || o.Shard != n || o.Provider != site.Name() {
				r.State = "HOLD"
				return r
			}
			if o.State == "QUEUED" && available[site.Name()] == nil {
				o.State = "INFRA_FAIL"
			}
			if o.State == "INFRA_FAIL" && start {
				if s, ok := site.(StuckReporter); ok {
					s.Stuck(ctx, p, n, fmt.Sprintf("shard %d stuck or broken by the site (%.0f s)", n, o.Seconds))
				}
			}
			observed[site.Name()][n] = o
			r.Attempts = append(r.Attempts, o)
			if o.State == "CODE_FAIL" {
				r.FailureExcerpt = FailureExcerpt(o.Failure)
				r.Detail = o.FailureDetail()
				r.Shards = append(r.Shards, o)
				r.State = "FAILED"
				return r
			}
		}
	}
	fallback := false
	for n := range p.Shards {
		order := append(Assignment(n, day), "runner")
		if release {
			// Anchor the order to the candidate so polling across midnight
			// cannot change it: the primary site first, then the other sites
			// in rotation, so an unavailable or stuck site hands its shard to
			// a live platform and H96 builds only when every site is out
			// (S5.FAST.4: 0.21.0 put two shards on H96 for 40 min while
			// GitHub finished its own in 55 s).
			rotation, _ := strconv.ParseUint(p.Commit[:min(8, len(p.Commit))], 16, 32)
			order = order[:0]
			for k := range Sites {
				order = append(order, Sites[(n+int(rotation%uint64(len(Sites)))+k)%len(Sites)])
			}
		}
		if code := observeHolds[n]; code != "" {
			r.Code = code
			r.Shards = append(r.Shards, Observation{Shard: n, State: "UNKNOWN"})
			continue
		}
		var chosen *Observation
		// Preserve any valid success across date rotation and infrastructure retry.
		for _, site := range append(append([]string{}, Sites...), "runner") {
			if o, ok := observed[site][n]; ok && o.State == "PASS" {
				x := o
				chosen = &x
				break
			}
		}
		if chosen != nil {
			r.Shards = append(r.Shards, *chosen)
			continue
		}
		for _, site := range append(append([]string{}, Sites...), "runner") {
			if o, ok := observed[site][n]; ok && (o.State == "RUNNING" || o.State == "QUEUED" && available[site] != nil) {
				x := o
				chosen = &x
				break
			}
		}
		if chosen != nil {
			r.Shards = append(r.Shards, *chosen)
			r.State = "RUNNING"
			continue
		}
		selected := false
		for _, site := range order {
			adapter, ok := available[site]
			if !ok {
				continue
			}
			if o, ok := observed[site][n]; ok {
				if o.State == "INFRA_FAIL" {
					continue
				}
				r.Shards = append(r.Shards, o)
				selected = true
				break
			}
			o := Observation{Provider: site, Shard: n, State: "PENDING"}
			if start {
				if e := adapter.Start(ctx, p, n); e != nil {
					if errors.Is(e, ErrEvidence) {
						r.State = "HOLD"
						return r
					}
					if errors.Is(e, ErrDispatchUnknown) {
						o.State = "UNKNOWN"
					} else {
						// A silent failover hid why a site never got a shard (GitVerse, 29.11).
						r.Unavailable = append(r.Unavailable, Availability{Provider: site, Code: "CI_START_FAILED", Detail: probeDetail(e)})
						delete(available, site)
						continue
					}
				} else {
					o.State = "RUNNING"
				}
			}
			r.Shards = append(r.Shards, o)
			selected = true
			break
		}
		if !selected {
			r.Shards = append(r.Shards, Observation{Provider: "module", Shard: n, State: "REQUIRED"})
			fallback = true
		} else {
			r.State = "RUNNING"
		}
	}
	if len(observeHolds) > 0 {
		r.State = "HOLD"
		r.NextSafeAction = "restore provider observation for this exact snapshot; do not redispatch"
	}
	if fallback && r.State == "PASS" {
		r.State = "MODULE_REQUIRED"
		r.Code = "NO_LIVE_CI_PROVIDER"
		r.NextSafeAction = "restore a configured CI provider and retry distributed CI"
		if !release && len(r.Unavailable) > 0 && !slices.ContainsFunc(r.Unavailable, func(a Availability) bool { return a.Code != "CI_NOT_CONFIGURED" }) {
			r.NextSafeAction = "configure distributed CI for this project on at least one provider (repo/route/workflow) or use an owner-approved MCP-300 fallback, then retry"
		}
		if release {
			if slices.ContainsFunc(r.Shards, func(o Observation) bool { return o.State == "PASS" }) {
				r.Code = "H96_SHARDS_REQUIRED"
			}
			r.NextSafeAction = "seal the missing shards with integration_test_prepare evidence=distributed"
		}
	}
	return r
}

const ShardTableHeader = "shard\tprovider\tstate\trun/job id\tseconds\n"

func (r Report) Table() string {
	s := ShardTableHeader
	for _, o := range r.Shards {
		where, id := o.Provider, "-"
		if o.RunID > 0 {
			id = strconv.FormatInt(o.RunID, 10)
		}
		if o.RunSlug != "" {
			id = o.RunSlug
		}
		if where == "module" {
			where, id = "H96", "-"
			if o.JobID != "" {
				id = o.JobID
			}
		}
		s += fmt.Sprintf("%d\t%s\t%s\t%s\t%.3f\n", o.Shard, where, o.State, id, o.Seconds)
	}
	return s
}

// probeDetail keeps the first 200 bytes of a probe error on one line.
func probeDetail(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
