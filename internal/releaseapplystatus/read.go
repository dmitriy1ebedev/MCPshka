package releaseapplystatus

import (
	"context"
	"strings"
	"time"

	"mcpshka/internal/cardlane"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/statestore"
)

func Read(ctx context.Context, db *statestore.DB, version, unit string,
	installed func(context.Context) string, unitOutput func(context.Context, ...string) ([]byte, error),
	rootStatus func(context.Context, string) ([]byte, error)) Output {
	out := Output{Version: version, Unit: unit, Installed: installed(ctx), UnitState: "unknown"}
	show, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if raw, err := unitOutput(show, "show", "--property=ActiveState,Result", "--value", out.Unit+".service"); err == nil {
		out.UnitState = strings.Join(strings.Fields(string(raw)), "/")
	}
	if q, err := releasequeue.Read(ctx, db, releasequeue.StatusInput{Version: version}); err == nil && len(q.Releases) > 0 {
		out.Queue = &q.Releases[0]
	}
	out.Stages = releasequeue.StagesOf(out.Queue, out.Installed, version)
	switch {
	case out.Installed == version:
		out.State = "INSTALLED"
	case strings.HasPrefix(out.UnitState, "active") || strings.HasPrefix(out.UnitState, "activating"):
		out.State = "APPLYING"
	case strings.Contains(out.UnitState, "failed") || strings.HasSuffix(out.UnitState, "/exit-code"):
		out.State = "FAILED"
	default:
		out.State = "NOT_STARTED"
	}
	rootCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	raw, rootErr := rootStatus(rootCtx, version)
	stop()
	Reconcile(&out, raw, rootErr)
	out.Progress = releasequeue.ProgressOf(out.Queue, out.State, time.Now().UTC())
	out.VersionSummary = cardlane.Summary(ctx, db, out.Installed)
	return out
}
