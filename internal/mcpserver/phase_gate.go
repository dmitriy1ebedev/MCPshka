package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
)

// The phase gate turns facts into one verdict so a chat never re-derives
// gates by eye (BUG-20261021-24: absolute load compared with a per-CPU limit,
// PASS/WAIVED checkpoint gates re-examined, a passing test cancelled).

type PhaseGateInput struct {
	Path  string `json:"path" jsonschema:"Project path (any onboarded repository or worktree)."`
	Phase string `json:"phase,omitempty" jsonschema:"Optional roadmap phase or item id, e.g. P02; selects the project checkpoint."`
}

type PhaseGateCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // PASS, FAIL, MISSING, RUNNING (blocking); WARN, INFO
	Detail string `json:"detail"`
}

type PhaseGateResult struct {
	Verdict    string           `json:"verdict"` // PASS or BLOCKED
	Root       string           `json:"root"`
	Head       string           `json:"head,omitempty"`
	Phase      string           `json:"phase,omitempty"`
	Checks     []PhaseGateCheck `json:"checks"`
	Blockers   []string         `json:"blockers,omitempty"`
	NextAction string           `json:"next_action"`
}

// Pressure limits match the DIAG/H96 policy: per logical CPU, not absolute.
const (
	gateMaxLoadPerCPU   = 1.5
	gateMinMemAvailable = 0.10
	gateMinDiskBytes    = 3 << 30
)

// checkpointStateRoot is the MCPshka state directory holding checkpoints.
var checkpointStateRoot = "/var/lib/mcpshka"

var phaseID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// checkpointPaths lists where a project's phase checkpoint may live: the
// generic per-project store, then DIAG's historical location.
func checkpointPaths(root, phase string) []string {
	name := filepath.Base(root)
	paths := []string{filepath.Join(checkpointStateRoot, "project-checkpoints", name, phase+".json")}
	if name == "diag" {
		paths = append(paths, filepath.Join(checkpointStateRoot, "diag-checkpoints", phase+".json"))
	}
	return paths
}

func passingGate(value string) bool {
	v := strings.ToUpper(strings.TrimSpace(value))
	return strings.HasPrefix(v, "PASS") || strings.HasPrefix(v, "WAIVED")
}

func readCheckpointGates(root, phase string) (string, map[string]string, error) {
	for _, path := range checkpointPaths(root, phase) {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return path, nil, err
		}
		if len(raw) > 256<<10 {
			return path, nil, errors.New("checkpoint exceeds 256 KiB")
		}
		var doc struct {
			Gates map[string]any `json:"gates"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return path, nil, err
		}
		gates := map[string]string{}
		for k, v := range doc.Gates {
			gates[k] = fmt.Sprint(v)
		}
		return path, gates, nil
	}
	return "", nil, os.ErrNotExist
}

func hostPressure() PhaseGateCheck {
	var reasons, facts []string
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(raw)); len(f) > 0 {
			load, _ := strconv.ParseFloat(f[0], 64)
			per := load / float64(runtime.NumCPU())
			facts = append(facts, fmt.Sprintf("load1 %.2f / %d CPU = %.2f per CPU (limit %.1f)", load, runtime.NumCPU(), per, gateMaxLoadPerCPU))
			if per > gateMaxLoadPerCPU {
				reasons = append(reasons, "load per CPU")
			}
		}
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail float64
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				v, _ := strconv.ParseFloat(f[1], 64)
				switch f[0] {
				case "MemTotal:":
					total = v
				case "MemAvailable:":
					avail = v
				}
			}
		}
		if total > 0 {
			facts = append(facts, fmt.Sprintf("memory available %.0f%% (limit %.0f%%)", 100*avail/total, 100*gateMinMemAvailable))
			if avail/total < gateMinMemAvailable {
				reasons = append(reasons, "memory")
			}
		}
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/", &fs) == nil {
		free := fs.Bavail * uint64(fs.Bsize)
		need := uint64(gateMinDiskBytes)
		if tenth := fs.Blocks * uint64(fs.Bsize) / 10; tenth > need {
			need = tenth
		}
		facts = append(facts, fmt.Sprintf("disk free %.1f GiB (need %.1f GiB)", float64(free)/(1<<30), float64(need)/(1<<30)))
		if free < need {
			reasons = append(reasons, "disk")
		}
	}
	c := PhaseGateCheck{Name: "host_pressure", Status: "PASS", Detail: strings.Join(facts, "; ")}
	if len(reasons) > 0 {
		// Momentary load never fails an accepted phase; it only defers new
		// heavy jobs (tests, builds, deploys) until the host calms down.
		c.Status, c.Detail = "WARN", "defer heavy jobs, over limit: "+strings.Join(reasons, ", ")+"; "+c.Detail
	}
	return c
}

func evaluatePhaseGate(git *gitops.Service, manager *jobs.Manager, in PhaseGateInput) (PhaseGateResult, error) {
	if in.Phase != "" && !phaseID.MatchString(in.Phase) {
		return PhaseGateResult{}, errors.New("phase must be a short roadmap id like P02")
	}
	st, err := git.Status(in.Path, 64)
	if err != nil {
		return PhaseGateResult{}, err
	}
	out := PhaseGateResult{Root: st.Root, Phase: in.Phase}
	add := func(c PhaseGateCheck) {
		out.Checks = append(out.Checks, c)
		if c.Status == "FAIL" || c.Status == "MISSING" || c.Status == "RUNNING" {
			out.Blockers = append(out.Blockers, c.Name+": "+c.Detail)
		}
	}
	head, err := git.Revision(st.Root)
	if err != nil {
		return PhaseGateResult{}, err
	}
	out.Head = head
	if st.Dirty {
		add(PhaseGateCheck{Name: "git_clean", Status: "FAIL", Detail: fmt.Sprintf("%d uncommitted entries on %s; commit or use a sibling worktree", len(st.Entries), st.Branch)})
	} else {
		add(PhaseGateCheck{Name: "git_clean", Status: "PASS", Detail: "clean " + st.Branch + " at " + head[:12]})
	}
	activity := manager.ProjectActivity(st.Root, 16)
	switch {
	case activity.UnknownCount > 0:
		add(PhaseGateCheck{Name: "project_jobs", Status: "FAIL", Detail: fmt.Sprintf("%d job(s) in UNKNOWN; reconcile with job_status", activity.UnknownCount)})
	case activity.Count > 0:
		add(PhaseGateCheck{Name: "project_jobs", Status: "RUNNING", Detail: fmt.Sprintf("%d job(s) active; wait with job_wait", activity.Count)})
	default:
		add(PhaseGateCheck{Name: "project_jobs", Status: "PASS", Detail: "no active jobs"})
	}
	add(hostPressure())

	testsPassed := false
	if job, ok := manager.SealedTestEvidence(st.Root, head); ok {
		switch {
		case job.State == jobs.Done && job.ExitCode != nil && *job.ExitCode == 0:
			testsPassed = true
			add(PhaseGateCheck{Name: "sealed_test", Status: "PASS", Detail: "job " + job.ID + " passed on " + head[:12]})
		case job.State == jobs.Queued || job.State == jobs.Running || job.State == jobs.Unknown || job.State == jobs.Cancelling:
			add(PhaseGateCheck{Name: "sealed_test", Status: "RUNNING", Detail: "job " + job.ID + " " + string(job.State) + "; job_wait, never cancel a progressing test"})
		default:
			add(PhaseGateCheck{Name: "sealed_test", Status: "FAIL", Detail: "job " + job.ID + " " + string(job.State) + "; read job_output, fix, commit, rerun"})
		}
	}

	if in.Phase != "" {
		path, gates, err := readCheckpointGates(st.Root, in.Phase)
		switch {
		case errors.Is(err, os.ErrNotExist):
			add(PhaseGateCheck{Name: "checkpoint", Status: "INFO", Detail: "no checkpoint for " + in.Phase})
		case err != nil:
			add(PhaseGateCheck{Name: "checkpoint", Status: "FAIL", Detail: path + ": " + err.Error()})
		default:
			// Facts proven here supersede stale checkpoint text; marking the
			// roadmap done is the closing action itself, never its precondition.
			delete(gates, "roadmap_done")
			if testsPassed {
				for _, k := range []string{"go_test", "tests", "full_test"} {
					delete(gates, k)
				}
			}
			if !st.Dirty && (st.Branch == "main" || st.Branch == "master") {
				delete(gates, "git_integrated_main")
			}
			names := make([]string, 0, len(gates))
			for k := range gates {
				names = append(names, k)
			}
			sort.Strings(names)
			var open []string
			for _, k := range names {
				if !passingGate(gates[k]) {
					open = append(open, k+"="+gates[k])
				}
			}
			if len(open) == 0 {
				add(PhaseGateCheck{Name: "checkpoint", Status: "PASS", Detail: fmt.Sprintf("%d gates PASS/WAIVED in %s", len(names), path)})
			} else {
				add(PhaseGateCheck{Name: "checkpoint", Status: "FAIL", Detail: "open gates: " + strings.Join(open, ", ")})
			}
		}
	}
	if !testsPassed && !hasCheck(out.Checks, "sealed_test") {
		add(PhaseGateCheck{Name: "sealed_test", Status: "MISSING", Detail: "no sealed test for HEAD " + head[:12] + "; run project_test"})
	}
	out.Verdict, out.NextAction = "PASS", "proceed: the phase gates hold for "+head[:12]
	if len(out.Blockers) > 0 {
		out.Verdict = "BLOCKED"
		out.NextAction = out.Blockers[0]
	}
	return out, nil
}

func hasCheck(checks []PhaseGateCheck, name string) bool {
	for _, c := range checks {
		if c.Name == name {
			return true
		}
	}
	return false
}

func registerPhaseGateTool(registry *toolRegistry, manager *jobs.Manager) {
	git := gitops.New(manager.Policy())
	closed := false
	addTool(registry, &mcp.Tool{
		Name:        "phase_gate",
		Description: "One verdict (PASS/BLOCKED) for a roadmap phase of any repository: clean Git, no active/UNKNOWN jobs, host pressure per CPU (load ≤1.5/CPU, RAM ≥10%, disk; WARN only defers heavy jobs), a passing sealed test on exact HEAD, and the phase checkpoint gates (PASS/WAIVED pass). Use this instead of judging gates by hand; act on next_action.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in PhaseGateInput) (*mcp.CallToolResult, PhaseGateResult, error) {
		out, err := evaluatePhaseGate(git, manager, in)
		return nil, out, err
	})
}
