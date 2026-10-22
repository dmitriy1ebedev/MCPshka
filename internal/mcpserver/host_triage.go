package mcpserver

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/dockerops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/systemdsvc"
)

// host_triage answers «разберись» from a chat: what is wrong on the host, the
// evidence, and the exact MCPshka call that fixes it. It never acts itself;
// the chat runs the actions, then calls host_triage again to re-check.

type TriageAction struct {
	Tool     string         `json:"tool"`
	Args     map[string]any `json:"args,omitempty"`
	Approval string         `json:"approval"` // none, face_id, owner
}

type TriageProblem struct {
	Severity string        `json:"severity"` // critical, warning, info
	Kind     string        `json:"kind"`
	Subject  string        `json:"subject"`
	Evidence string        `json:"evidence"`
	Action   *TriageAction `json:"action,omitempty"`
	Note     string        `json:"note,omitempty"`
}

type HostTriageResult struct {
	CheckedAt  time.Time       `json:"checked_at"`
	Healthy    bool            `json:"healthy"`
	Problems   []TriageProblem `json:"problems"`
	Pressure   PhaseGateCheck  `json:"pressure"`
	NextAction string          `json:"next_action"`
}

// procSysRoot is swapped by tests.
var procSysRoot = "/proc/sys"

// kernelLinkProtection flags fs.protected_* switched off: any local user can
// then plant links in sticky world-writable directories (/tmp) that root
// follows, and a hard link to a foreign file survives a root chown walk. The
// stock kernel ships them on; this box's vendor kernel had all four at 0.
func kernelLinkProtection(root string) []TriageProblem {
	want := map[string]string{"protected_hardlinks": "1", "protected_symlinks": "1", "protected_fifos": "1", "protected_regular": "1"}
	var off []string
	for _, name := range []string{"protected_hardlinks", "protected_symlinks", "protected_fifos", "protected_regular"} {
		raw, err := os.ReadFile(filepath.Join(root, "fs", name))
		if err == nil && strings.TrimSpace(string(raw)) < want[name] {
			off = append(off, "fs."+name+"="+strings.TrimSpace(string(raw)))
		}
	}
	if len(off) == 0 {
		return nil
	}
	return []TriageProblem{{Severity: "warning", Kind: "kernel-hardening", Subject: "fs.protected_*", Evidence: strings.Join(off, ", "),
		Action: &TriageAction{Tool: "owner", Approval: "owner", Args: map[string]any{"run": "bash /root/mcpshka-run/harden-links.sh"}},
		Note:   "root-only sysctl; the script writes /etc/sysctl.d/60-mcpshka-links.conf and applies it"}}
}

var severityRank = map[string]int{"critical": 0, "warning": 1, "info": 2}

func failedUnits(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "list-units", "--failed", "--no-legend", "--plain", "--no-pager").Output()
	if err != nil {
		return nil, err
	}
	var units []string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) > 0 && len(units) < 64 {
			units = append(units, f[0])
		}
	}
	return units, nil
}

// stoppedOnPurpose: a clean exit (code 0, or 143 from docker stop's SIGTERM)
// of a container whose restart policy is "no".
func stoppedOnPurpose(ctx context.Context, docker *dockerops.Service, state, status, name string) bool {
	if state != "exited" || !(strings.HasPrefix(status, "Exited (0)") || strings.HasPrefix(status, "Exited (143)")) {
		return false
	}
	info, err := docker.Inspect(ctx, name)
	return err == nil && (info.RestartPolicy == "no" || info.RestartPolicy == "")
}

func hostTriage(ctx context.Context, docker *dockerops.Service, services *systemdsvc.Service, manager *jobs.Manager) HostTriageResult {
	out := HostTriageResult{CheckedAt: time.Now().UTC(), Problems: []TriageProblem{}}
	add := func(p TriageProblem) { out.Problems = append(out.Problems, p) }

	if list, err := docker.List(ctx, dockerops.MaxListEntries); err != nil {
		add(TriageProblem{Severity: "warning", Kind: "docker", Subject: "docker", Evidence: "container list unavailable: " + err.Error(), Action: &TriageAction{Tool: "docker_status", Approval: "none"}})
	} else {
		for _, c := range list.Containers {
			status := strings.ToLower(c.Status)
			bad := ""
			switch {
			case strings.Contains(status, "unhealthy"):
				bad = "unhealthy"
			case c.State == "restarting":
				bad = "restart loop"
			case c.State == "exited" || c.State == "dead":
				bad = c.State
			}
			if bad == "" {
				continue
			}
			p := TriageProblem{Severity: "critical", Kind: "container", Subject: c.Name, Evidence: bad + ": " + c.Status}
			if stoppedOnPurpose(ctx, docker, c.State, c.Status, c.Name) {
				// docker stop + restart policy "no" is the owner's decision, not a fault.
				p.Severity = "info"
				p.Evidence += "; restart policy no"
				p.Note = "stopped on purpose; start it with docker_action only if the owner wants it back"
				add(p)
				continue
			}
			if docker.RestartAllowed(c.Name) {
				p.Action = &TriageAction{Tool: "docker_restart", Args: map[string]any{"name": c.Name}, Approval: "none"}
				p.Note = "read docker_logs first if it fails again within minutes"
			} else {
				p.Action = &TriageAction{Tool: "docker_logs", Args: map[string]any{"name": c.Name}, Approval: "none"}
				p.Note = "not in the restart allowlist; the owner decides"
			}
			add(p)
		}
	}

	if list, err := services.List(ctx); err == nil {
		for _, s := range list.Services {
			if s.ActiveState == "active" || s.LoadState == "not-found" {
				continue
			}
			p := TriageProblem{Severity: "critical", Kind: "service", Subject: s.Service, Evidence: fmt.Sprintf("%s/%s result=%s", s.ActiveState, s.SubState, s.Result)}
			if cause := lastJournalError(ctx, services, s.Service); cause != "" {
				// A restart loop repeats this failure: show the cause, not a restart.
				p.Evidence += "; last error: " + cause
				p.Action = &TriageAction{Tool: "journal_read", Args: map[string]any{"service": s.Service}, Approval: "none"}
				p.Note = "the unit keeps failing on start; fix the cause above before restarting"
			} else if services.RestartAllowed(s.Service) {
				p.Action = &TriageAction{Tool: "service_restart", Args: map[string]any{"name": s.Service}, Approval: "none"}
			} else {
				p.Action = &TriageAction{Tool: "service_logs", Args: map[string]any{"name": s.Service}, Approval: "none"}
				p.Note = "not in the restart allowlist; the owner decides"
			}
			add(p)
		}
	}

	if units, err := failedUnits(ctx); err == nil {
		for _, u := range units {
			p := TriageProblem{Severity: "warning", Kind: "failed_unit", Subject: u, Evidence: "systemd unit in failed state"}
			if strings.HasPrefix(u, "mcpshka-executor-") || strings.HasPrefix(u, "mcpshka-recipe-prepare-") || strings.HasPrefix(u, "mcpshka-lease-recovery-") {
				p.Severity, p.Note = "info", "finished MCPshka worker unit; evidence only, cleared on the next fence"
			} else if services.StatusAllowed(u) {
				p.Action = &TriageAction{Tool: "journal_read", Args: map[string]any{"service": u}, Approval: "none"}
				if cause := lastJournalError(ctx, services, u); cause != "" {
					p.Evidence += "; last error: " + cause
				}
			} else {
				p.Note = "outside the MCPshka journal allowlist; the owner reads it or adds the unit to MCPSHKA_SYSTEMD_SERVICES"
			}
			add(p)
		}
	}

	activity := manager.RegistrySummary(32)
	for _, j := range activity.Jobs {
		if j.State == jobs.Unknown {
			add(TriageProblem{Severity: "warning", Kind: "job", Subject: j.ID, Evidence: "MCPshka job in UNKNOWN", Action: &TriageAction{Tool: "job_status", Args: map[string]any{"job_id": j.ID}, Approval: "none"}, Note: "job_status reconciles; never replay the original call"})
		}
	}

	for _, p := range kernelLinkProtection(procSysRoot) {
		add(p)
	}

	out.Pressure = hostPressure()
	if out.Pressure.Status != "PASS" {
		add(TriageProblem{Severity: "warning", Kind: "pressure", Subject: "host", Evidence: out.Pressure.Detail, Action: &TriageAction{Tool: "docker_resources", Approval: "none"}, Note: "find the heaviest container; defer heavy jobs meanwhile"})
	}

	sort.SliceStable(out.Problems, func(i, j int) bool {
		return severityRank[out.Problems[i].Severity] < severityRank[out.Problems[j].Severity]
	})
	out.Healthy = true
	for _, p := range out.Problems {
		if p.Severity != "info" {
			out.Healthy = false
		}
	}
	switch {
	case out.Healthy:
		out.NextAction = "nothing to fix"
	case out.Problems[0].Action != nil:
		a := out.Problems[0].Action
		out.NextAction = fmt.Sprintf("%s %v for %s, then call host_triage again", a.Tool, a.Args, out.Problems[0].Subject)
	default:
		out.NextAction = "report " + out.Problems[0].Subject + " to the owner"
	}
	return out
}

func registerHostTriageTool(registry *toolRegistry, docker *dockerops.Service, services *systemdsvc.Service, manager *jobs.Manager) {
	closed := false
	addTool(registry, &mcp.Tool{
		Name:        "host_triage",
		Description: "«Разберись»: one read-only pass over the host — unhealthy/exited/restarting containers, inactive allowlisted services, failed systemd units, UNKNOWN MCPshka jobs, pressure per CPU — each with evidence and the exact MCPshka call to fix it (restart where allowlisted). Run the actions, then call host_triage again to verify; report what stayed broken.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, HostTriageResult, error) {
		return nil, hostTriage(ctx, docker, services, manager), nil
	})
}

// lastJournalError returns the newest failure line of an allowlisted unit in
// the last ten minutes, trimmed for evidence; empty when none or unreadable.
func lastJournalError(ctx context.Context, services *systemdsvc.Service, unit string) string {
	if !services.StatusAllowed(unit) {
		return ""
	}
	page, err := services.JournalRead(ctx, unit, 10*time.Minute, 40, 16384, "")
	if err != nil {
		return ""
	}
	for i := len(page.Lines) - 1; i >= 0; i-- {
		line := page.Lines[i]
		low := strings.ToLower(line)
		if strings.Contains(low, "systemd[1]") {
			continue
		}
		if strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "in use") || strings.Contains(low, "denied") {
			if _, msg, ok := strings.Cut(line, "]: "); ok {
				line = msg
			}
			if len(line) > 200 {
				line = line[:200]
			}
			return line
		}
	}
	return ""
}
