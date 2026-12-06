// Package hostboot reads the current boot's unit failures and job dependencies.
package hostboot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mcpshka/internal/systemdsvc"
)

const (
	windowMinutes   = 5
	startingID      = "7d4958e842da4a758f6c1cdc7b36dcc5"
	startedID       = "39f53479d3a045ac8e11786248231fbf"
	failedID        = "be02cf6855d2428ba40df7e9d022f03d"
	failureResultID = "d9b373ed55a64feb8242e02dbe79a49c"
)

type Loop struct {
	Unit      string
	Starts    int
	Failures  int
	LastError string
}

type Boot struct {
	WindowMinutes      int
	Loops              []Loop
	Blockers           []string
	TargetWaiting      bool
	JournalUnavailable bool
	JobsUnavailable    bool
}

type Command func(context.Context, string, ...string) ([]byte, error)

func Exec(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"LANG=C", "SYSTEMD_COLORS=0"}
	return cmd.Output()
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9_:.@\\-]+\.service$`)

func scanLoops(r io.Reader) ([]Loop, error) {
	type attempts struct {
		Loop
		counted   bool
		hasResult bool
	}
	units := map[string]*attempts{}
	s := bufio.NewScanner(r)
	// A binary or oversized journal message is skipped by journalctl's JSON
	// formatter. The input itself is capped by the entry limit of the query.
	for s.Scan() {
		var event struct {
			Unit    string `json:"UNIT"`
			ID      string `json:"MESSAGE_ID"`
			Message string `json:"MESSAGE"`
		}
		if json.Unmarshal(s.Bytes(), &event) != nil || len(event.Unit) > 255 || !serviceName.MatchString(event.Unit) {
			continue
		}
		a := units[event.Unit]
		switch event.ID {
		case startingID:
			if a == nil {
				a = &attempts{Loop: Loop{Unit: event.Unit}}
				units[event.Unit] = a
			}
			a.Starts++
			a.counted = false
			a.hasResult = false
		case startedID:
			delete(units, event.Unit)
		case failedID, failureResultID:
			if a == nil {
				continue
			}
			if !a.counted {
				a.Failures++
				a.counted = true
			}
			if !a.hasResult || event.ID == failureResultID {
				message := []rune(systemdsvc.DiagnosticText(event.Message))
				a.LastError = string(message[:min(len(message), 512)])
				a.hasResult = event.ID == failureResultID
			}
		}
	}
	var loops []Loop
	for _, a := range units {
		if a.Starts >= 3 && a.Failures >= 3 {
			loops = append(loops, a.Loop)
		}
	}
	sort.Slice(loops, func(i, j int) bool {
		if loops[i].Failures != loops[j].Failures {
			return loops[i].Failures > loops[j].Failures
		}
		return loops[i].Unit < loops[j].Unit
	})
	return loops, s.Err()
}

// bootBlockers follows the actual waiting-job edges, including through targets
// that group multiple startup services. Edge labels differ in capitalization
// across systemd versions. Both flags are passed as their meanings have swapped.
func bootBlockers(raw string) ([]string, bool) {
	var parent, target string
	names, edges := map[string]string{}, map[string][]string{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(strings.ToLower(line))
		if len(f) < 4 {
			continue
		}
		if _, err := strconv.ParseUint(f[0], 10, 32); err == nil {
			fields := strings.Fields(line)
			parent = f[0]
			names[parent] = fields[1]
			if f[1] == "multi-user.target" && f[2] == "start" && f[3] == "waiting" {
				target = parent
			}
			continue
		}
		for i := 0; i+3 < len(f); i++ {
			if f[i] == "waiting" && f[i+1] == "for" && f[i+2] == "job" && parent != "" {
				edges[parent] = append(edges[parent], f[i+3])
				break
			}
		}
	}
	if target == "" {
		return nil, false
	}
	seen := map[string]bool{target: true}
	pending := []string{target}
	var blockers []string
	for len(pending) > 0 {
		job := pending[0]
		pending = pending[1:]
		for _, dep := range edges[job] {
			if seen[dep] {
				continue
			}
			seen[dep] = true
			pending = append(pending, dep)
			if unit := names[dep]; unit != "" {
				blockers = append(blockers, unit)
			}
		}
	}
	slices.Sort(blockers)
	return slices.Compact(blockers), true
}

func Observe(ctx context.Context, command Command) Boot {
	journal, err := command(ctx, "/usr/bin/journalctl", "--boot", "--since=-5min", "--lines=480", "--no-pager",
		"--output=json", "--output-fields=UNIT,MESSAGE_ID,MESSAGE", "_PID=1",
		"MESSAGE_ID="+startingID, "MESSAGE_ID="+startedID, "MESSAGE_ID="+failedID, "MESSAGE_ID="+failureResultID)
	view := Boot{WindowMinutes: windowMinutes, JournalUnavailable: err != nil}
	if err == nil {
		view.Loops, err = scanLoops(strings.NewReader(string(journal)))
		view.JournalUnavailable = err != nil
		view.Loops = view.Loops[:min(len(view.Loops), 12)]
	}
	jobs, err := command(ctx, "/usr/bin/systemctl", "list-jobs", "--before", "--after", "--no-legend", "--no-pager", "--full")
	view.JobsUnavailable = err != nil
	if err == nil {
		view.Blockers, view.TargetWaiting = bootBlockers(string(jobs))
		view.Blockers = view.Blockers[:min(len(view.Blockers), 80)]
	}
	return view
}

func Read(ctx context.Context, args []string) ([]byte, error) {
	if len(args) == 1 && args[0] == "observe" {
		return json.Marshal(Observe(ctx, Exec))
	}
	if len(args) == 2 && args[0] == "recovery-status" {
		view, err := System.Status(ctx, args[1])
		if err != nil {
			return nil, err
		}
		return json.Marshal(view)
	}
	return nil, errors.New("unknown host boot query")
}
