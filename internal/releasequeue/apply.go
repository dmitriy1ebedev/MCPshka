package releasequeue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"mcpshka/internal/cardlane"
	"mcpshka/internal/versionbump"
)

func (w *Watcher) readyToApply(ctx context.Context, it *Item, now time.Time) bool {
	st, err := w.invoke(ctx, it, "release_apply_status", map[string]any{"version": it.Version})
	if err != nil {
		w.fail(it, now, err)
		return false
	}
	switch state := str(st, "state"); state {
	case "INSTALLED":
		it.move(now, "VERIFY", "installed; verifying production")
	case "RECOVERED", "FAILED":
		if state == "RECOVERED" && (str(st, "restored_version") != it.PreviousVersion || str(st, "recovery_receipt_sha256") == "") {
			it.Detail, it.UpdatedAt = "HOLD: recovery receipt differs from the rollback checkpoint", now
			return false
		}
		if it.Card != "" && it.ApplySession != "" {
			if err := w.CardObserver.Cancel(ctx, it.cardObservation()); err != nil {
				it.Detail, it.UpdatedAt = truncateRunes("HOLD: cannot clear card observation: "+err.Error(), 600), now
				return false
			}
		}
		if state == "RECOVERED" {
			it.move(now, "FAILED", "original install failed; recovery verified by receipt "+str(st, "recovery_receipt_sha256"))
			return false
		}
		it.move(now, "FAILED", "install failed; observed "+str(st, "observed_state")+", installed "+str(st, "installed_version")+": "+str(st, "hold_reason"))
	case "APPLYING":
		it.Detail, it.UpdatedAt = "installing ("+str(st, "unit_state")+")", now
	case "NOT_STARTED":
		if installed := str(st, "installed_version"); installed == "" || installed != it.PreviousVersion {
			it.Detail, it.UpdatedAt = "HOLD: installed version differs from the rollback checkpoint", now
			return false
		}
		if !NewerRelease(it.Version, it.PreviousVersion) {
			it.move(now, "FAILED", "automatic apply requires a newer release than the running controller")
			return false
		}
		err := w.phaseGate(ctx, it)
		if err == nil && w.Admit != nil {
			err = w.Admit(ctx, it.PreviousVersion)
		}
		if err != nil {
			it.Detail, it.UpdatedAt = truncateRunes("HOLD: "+err.Error(), 600), now
			return false
		}
		return true
	default:
		it.Detail, it.UpdatedAt = "HOLD: "+state+" "+str(st, "reason"), now
	}
	return false
}

func (w *Watcher) phaseGate(ctx context.Context, it *Item) error {
	gate, err := w.invoke(ctx, it, "phase_gate", map[string]any{"path": Repo})
	if err != nil {
		return err
	}
	if str(gate, "head") != it.Commit || str(gate, "verdict") != "PASS" {
		return fmt.Errorf("phase_gate must PASS on %s: %s", it.Commit, str(gate, "next_action"))
	}
	// A phase remains accepted under transient load; an install must wait.
	checks, _ := gate["checks"].([]any)
	for _, value := range checks {
		check, _ := value.(map[string]any)
		if str(check, "name") == "host_pressure" && str(check, "status") == "PASS" {
			return nil
		}
	}
	return errors.New("phase_gate host_pressure is not PASS")
}

func (w *Watcher) verify(ctx context.Context, it *Item, now time.Time) {
	st, err := w.invoke(ctx, it, "release_apply_status", map[string]any{"version": it.Version})
	if err != nil {
		w.fail(it, now, err)
		return
	}
	if str(st, "state") != "INSTALLED" {
		it.Detail, it.UpdatedAt = "HOLD: root apply is not verified: "+str(st, "reason"), now
		return
	}
	out, err := w.invoke(ctx, it, "project_verify", map[string]any{"path": Repo, "expected_version": it.Version})
	if err == nil && out["ok"] != true {
		err = fmt.Errorf("project_verify not ok: installed %s", str(out, "installed_version"))
	}
	if err == nil && str(out, "rollback_version") != it.PreviousVersion {
		err = fmt.Errorf("project_verify rollback %s differs from pinned %s", str(out, "rollback_version"), it.PreviousVersion)
	}
	// No second phase_gate here (0.27.0 R-8): the same commit passed it just
	// before the install, and project_verify proves production itself.
	if err != nil {
		w.fail(it, now, err)
		return
	}
	if it.Card != "" {
		card := it.cardObservation()
		if err := w.CardObserver.MarkInstalled(ctx, card); err != nil {
			it.Detail, it.UpdatedAt = truncateRunes("HOLD: journal and observation: "+err.Error(), 600), now
			return
		}
		if err := w.FixCard(card); err != nil {
			it.Detail, it.UpdatedAt = truncateRunes("HOLD: cannot record fixed card: "+err.Error(), 600), now
			return
		}
	} else if version, parseErr := versionbump.Parse(it.Version); parseErr == nil && version.Patch == 0 {
		if err := cardlane.RecordInstalled(w.DB, it.Version, "", it.Commit, now); err != nil {
			it.Detail, it.UpdatedAt = "HOLD: cannot journal installed train: "+err.Error(), now
			return
		}
	}
	finished := now
	if it.Card != "" {
		finished = w.Now().UTC()
	}
	it.move(finished, "DONE", it.Version+" in production and verified (project_verify; rollback "+str(out, "rollback_version")+")")
	// Open core follows production in the same Face ID window (0.27.0 R-6):
	// it lagged a version behind until someone published it by hand. Its
	// failure is a note, never a change of the release outcome.
	if it.Card == "" && it.ApplySession != "" {
		note := "OPENCORE "
		if job, err := w.invoke(ctx, it, "opencore_publish", map[string]any{"admin_session_id": it.ApplySession, "version": it.Version, "commit": it.Commit, "idempotency_key": "release-queue:" + it.Version + ":" + it.Commit + ":opencore"}); err != nil {
			note += "not started: " + err.Error()
		} else {
			note += "publication job " + str(job, "id")
		}
		it.History = append(it.History, now.UTC().Format("01-02 15:04")+" "+truncateRunes(note, 200))
	}
	// Cleanup never changes the outcome of the release (MCP-170).
	if w.Tidy != nil && it.Card == "" {
		for _, note := range w.Tidy(ctx, it.Branch) {
			it.History = append(it.History, now.UTC().Format("01-02 15:04")+" CLEANUP "+truncateRunes(note, 160))
		}
	}
}
