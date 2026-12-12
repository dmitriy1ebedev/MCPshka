package hosttriage

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"mcpshka/internal/brokerclient"
	"mcpshka/internal/hostboot"
)

func readBoot(ctx context.Context) hostboot.Boot {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if brokerclient.Enabled() {
		var view hostboot.Boot
		if raw, err := brokerclient.Run(ctx, "host-boot", "observe"); err == nil && json.Unmarshal(raw, &view) == nil {
			return view
		}
	}
	return hostboot.Observe(ctx, hostboot.Exec)
}

func bootProblems(view hostboot.Boot) (problems []TriageProblem, looping map[string]bool) {
	looping = make(map[string]bool, len(view.Loops))
	for _, loop := range view.Loops {
		looping[loop.Unit] = true
		p := TriageProblem{
			Severity: "critical", Kind: "systemd_restart_loop", Subject: loop.Unit,
			Evidence: fmt.Sprintf("%d starts, %d failures in the last %d minutes. Last journal error: %s", loop.Starts, loop.Failures, view.WindowMinutes, loop.LastError),
		}
		if slices.Contains(view.Blockers, loop.Unit) {
			p.Evidence += ". Holds multi-user.target"
		}
		if recipe := hostboot.RecipeForUnit(loop.Unit); recipe != "" {
			p.Action = &TriageAction{Tool: "systemd_recovery", Args: map[string]any{"action": "apply", "recipe": recipe}, Approval: "face_id"}
			p.Note = "Use an active Face ID admin_session_id and an idempotency_key. Check admin action=systemd_recovery_status before persisting."
		}
		problems = append(problems, p)
	}
	if view.TargetWaiting {
		evidence := "start job waiting. Blocking job details unavailable."
		if len(view.Blockers) > 0 {
			evidence = "start job waiting for " + strings.Join(view.Blockers, ", ")
		}
		problems = append(problems, TriageProblem{Severity: "critical", Kind: "systemd_boot_wait", Subject: "multi-user.target", Evidence: evidence})
	}
	if view.JournalUnavailable || view.JobsUnavailable {
		var missing []string
		if view.JournalUnavailable {
			missing = append(missing, "current boot journal")
		}
		if view.JobsUnavailable {
			missing = append(missing, "systemd job dependencies")
		}
		problems = append(problems, TriageProblem{Severity: "warning", Kind: "systemd_boot_evidence", Subject: "systemd", Evidence: "Unavailable: " + strings.Join(missing, ", ")})
	}
	return problems, looping
}
