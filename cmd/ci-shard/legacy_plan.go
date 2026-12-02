package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"
)

const defaultPlan = "packaging/ci/plan.json"

type racePlan struct {
	Sites map[string]struct {
		Speed  *float64
		Suites []string
	}
	Weights map[string]float64
}

func assignPackages(packages []string, weights, speeds map[string]float64) map[string][]string {
	names := make([]string, 0, len(speeds))
	assignment := make(map[string][]string, len(speeds))
	for name := range speeds {
		names = append(names, name)
		assignment[name] = []string{}
	}
	slices.Sort(names)
	var known []float64
	for _, p := range packages {
		if w, ok := weights[p]; ok {
			known = append(known, w)
		}
	}
	slices.Sort(known)
	fallback := 1.0
	if len(known) > 0 {
		fallback = (known[(len(known)-1)/2] + known[len(known)/2]) / 2
	}
	weight := func(p string) float64 {
		if w, ok := weights[p]; ok {
			return w
		}
		return fallback
	}
	packages = slices.Clone(packages)
	slices.Sort(packages)
	packages = slices.Compact(packages)
	sort.SliceStable(packages, func(i, j int) bool { return weight(packages[i]) > weight(packages[j]) })
	loads := map[string]float64{}
	for _, p := range packages {
		w := weight(p)
		best := names[0]
		for _, name := range names[1:] {
			if (loads[name]+w)/speeds[name] < (loads[best]+w)/speeds[best] {
				best = name
			}
		}
		loads[best] += w
		assignment[best] = append(assignment[best], p)
	}
	for _, pkgs := range assignment {
		slices.Sort(pkgs)
	}
	return assignment
}

func (p racePlan) speeds(suite, sites string) (map[string]float64, error) {
	active := strings.FieldsFunc(sites, func(r rune) bool { return r == ',' })
	speeds := map[string]float64{}
	for name, site := range p.Sites {
		if !slices.Contains(site.Suites, suite) || len(active) > 0 && !slices.Contains(active, name) {
			continue
		}
		speed := 1.0
		if site.Speed != nil {
			speed = *site.Speed
		}
		if speed <= 0 {
			return nil, fmt.Errorf("invalid speed for site %q", name)
		}
		speeds[name] = speed
	}
	if len(speeds) == 0 {
		return nil, fmt.Errorf("no active site runs suite %s", suite)
	}
	return speeds, nil
}

func packagePlan(ctx context.Context, plan, suite, sites string) (map[string][]string, map[string]float64, error) {
	raw, err := os.ReadFile(plan)
	if err != nil {
		return nil, nil, err
	}
	var p racePlan
	if err = json.Unmarshal(raw, &p); err != nil {
		return nil, nil, err
	}
	speeds, err := p.speeds(suite, sites)
	if err != nil {
		return nil, nil, err
	}
	out, err := exec.CommandContext(ctx, "go", "list", "./...").Output()
	if err != nil {
		return nil, nil, err
	}
	return assignPackages(strings.Fields(string(out)), p.Weights, speeds), p.Weights, nil
}

func relativePackages(pkgs []string) []string {
	out := make([]string, 0, len(pkgs))
	for _, pkg := range pkgs {
		_, suffix, ok := strings.Cut(pkg, "/")
		if ok {
			out = append(out, "./"+suffix)
		} else {
			out = append(out, ".")
		}
	}
	return out
}

func runPackagePlan(args []string) int {
	flags := flag.NewFlagSet("plan", flag.ContinueOnError)
	site := flags.String("site", "", "CI site")
	suite := flags.String("suite", "race", "suite")
	sites := flags.String("sites", "", "comma-separated active sites")
	plan := flags.String("plan", defaultPlan, "plan file")
	explain := flags.Bool("explain", false, "print assignment summary")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *site == "" || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	assignments, weights, err := packagePlan(ctx, *plan, *suite, *sites)
	if err != nil {
		fmt.Fprintln(os.Stderr, "CI package planning failed:", err)
		return 1
	}
	if *explain {
		names := make([]string, 0, len(assignments))
		for name := range assignments {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			var total float64
			for _, p := range assignments[name] {
				w, ok := weights[p]
				if !ok {
					w = 1
				}
				total += w
			}
			fmt.Fprintf(os.Stderr, "%s: %d pkgs, ~%.0fs base\n", name, len(assignments[name]), total)
		}
	}
	fmt.Println(strings.Join(relativePackages(assignments[*site]), " "))
	return 0
}
