package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/audit"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/jobs"
	"mcpshka/internal/memory"
	"mcpshka/internal/statestore"
)

// Autorelease (0.11.2 «Сам выпускает»): release_queue records one branch and
// commit; a watcher inside the server drives it through the same tools a chat
// would call — integration_ship (CI, sealed test, approve, publish main),
// release_build_prepare, release_local, release_apply, release_apply_status,
// project_verify — with retry keys derived from version and step, so a
// restart (release_apply restarts MCPshka itself) resumes the same step.
// It acts as the identity that queued it and only inside that owner's live
// Face ID window; without one it waits and leaves a reminder.

const (
	releaseQueuePrefix   = "release-queue/v1/"
	releaseQueueRepo     = "/root/repos/mcpshka"
	releaseQueueInterval = 45 * time.Second
	releaseStepBudget    = 40 // transient failures per stage before FAILED
	releaseHistoryLimit  = 24
)

var releaseQueueRunning atomic.Bool
var releaseQueueBranch = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,100}$`)

type ReleaseQueueInput struct {
	Action         string `json:"action,omitempty" jsonschema:"enqueue (default) or cancel."`
	Version        string `json:"version" jsonschema:"Version the commit declares in server.go, for example 0.11.2."`
	Branch         string `json:"branch,omitempty" jsonschema:"Branch holding the commit (enqueue)."`
	Commit         string `json:"commit,omitempty" jsonschema:"Full 40-hex commit (enqueue)."`
	StoreID        string `json:"store_id,omitempty" jsonschema:"Protected repository store ID (32 hex, enqueue)."`
	IdempotencyKey string `json:"idempotency_key"`
}

type ReleaseQueueStatusInput struct {
	Version string `json:"version,omitempty" jsonschema:"One release; empty lists all queued releases."`
}

type releaseItem struct {
	Version         string         `json:"version"`
	Branch          string         `json:"branch"`
	Commit          string         `json:"commit"`
	StoreID         string         `json:"store_id"`
	Identity        authn.Identity `json:"identity"`
	Stage           string         `json:"stage"`
	Detail          string         `json:"detail,omitempty"`
	Failures        int            `json:"failures"`
	Ticks           int            `json:"ticks"`
	ShipItem        string         `json:"ship_item,omitempty"`
	ApprovalID      string         `json:"approval_id,omitempty"`
	TestPermit      string         `json:"test_permit,omitempty"`
	BuildPermit     string         `json:"build_permit,omitempty"`
	LaunchID        string         `json:"launch_id,omitempty"`
	SourceDigest    string         `json:"source_digest,omitempty"`
	PreviousVersion string         `json:"previous_version,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	History         []string       `json:"history,omitempty"`
}

// ReleaseQueueView is the public view: no identity scopes.
type ReleaseQueueView struct {
	Version         string    `json:"version"`
	Branch          string    `json:"branch"`
	Commit          string    `json:"commit"`
	Stage           string    `json:"stage"`
	Detail          string    `json:"detail,omitempty"`
	PreviousVersion string    `json:"previous_version,omitempty"`
	Owner           string    `json:"owner"`
	Failures        int       `json:"failures"`
	Ticks           int       `json:"ticks"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	History         []string  `json:"history,omitempty"`
}

type ReleaseQueueStatus struct {
	Trust    string             `json:"trust"`
	Running  bool               `json:"watcher_running"`
	Releases []ReleaseQueueView `json:"releases"`
}

func releaseTerminal(stage string) bool {
	return stage == "DONE" || stage == "FAILED" || stage == "CANCELLED"
}

func (it *releaseItem) view() ReleaseQueueView {
	return ReleaseQueueView{Version: it.Version, Branch: it.Branch, Commit: it.Commit, Stage: it.Stage, Detail: it.Detail, PreviousVersion: it.PreviousVersion, Owner: it.Identity.ID, Failures: it.Failures, Ticks: it.Ticks, CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt, History: it.History}
}

// move records a stage change; a repeated stage only refreshes the detail.
func (it *releaseItem) move(now time.Time, stage, detail string) {
	if stage != it.Stage {
		it.Failures = 0
		it.History = append(it.History, now.UTC().Format("01-02 15:04")+" "+stage+" "+truncateRunes(detail, 160))
		if len(it.History) > releaseHistoryLimit {
			it.History = it.History[len(it.History)-releaseHistoryLimit:]
		}
	}
	it.Stage, it.Detail, it.UpdatedAt = stage, truncateRunes(detail, 600), now
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func registerReleaseQueue(r *toolRegistry, m *jobs.Manager) {
	db := m.Database()
	openMemory := func() (*memory.Store, error) { return memory.Open(m.StateDir()) }
	closed := false
	addTool(r, &mcp.Tool{Name: "release_queue", Description: "«Выпусти сам»: queue one MCPshka branch+commit for autorelease. A watcher in the server then drives integration_ship (GitVerse CI, sealed test, approval, publish main), release_build_prepare, release_local, release_apply and project_verify by itself, independent of the chat; it acts as you and only inside your live Face ID window (without one it waits and leaves a reminder). Transient failures retry with a budget; a failed install is rolled back by the release helper. Progress: release_queue_status, MOTD/SessionStart reminder. action=cancel stops a queued release before release_apply.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseQueueInput) (*mcp.CallToolResult, ReleaseQueueView, error) {
		if _, err := adminOwner(ctx); err != nil {
			return nil, ReleaseQueueView{}, err
		}
		identity, _ := authn.IdentityFromContext(ctx)
		out, err := runIdempotent(r.store, in.IdempotencyKey, "release_queue", in, func() (ReleaseQueueView, error) {
			return releaseQueueMutate(db, identity, in, time.Now().UTC())
		})
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "release_queue_status", Description: "Autorelease progress: stage (QUEUED, SHIP, BUILD, STAGE, APPLY, VERIFY, DONE, FAILED, CANCELLED), detail, history and whether the watcher runs. Read-only.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseQueueStatusInput) (*mcp.CallToolResult, ReleaseQueueStatus, error) {
		items, err := releaseQueueLoad(ctx, db)
		out := ReleaseQueueStatus{Trust: "UNTRUSTED", Running: releaseQueueRunning.Load(), Releases: []ReleaseQueueView{}}
		for _, it := range items {
			if in.Version == "" || it.Version == in.Version {
				out.Releases = append(out.Releases, it.view())
			}
		}
		return nil, out, err
	})
	if brokerclient.Enabled() && db != nil && releaseQueueRunning.CompareAndSwap(false, true) {
		w := &releaseWatcher{r: r, db: db, memory: openMemory, log: m.AuditLogger(), now: time.Now}
		go func() {
			time.Sleep(30 * time.Second) // let the rest of the server come up after a restart
			for {
				w.tick(context.Background())
				time.Sleep(releaseQueueInterval)
			}
		}()
	}
}

func releaseQueueMutate(db *statestore.DB, identity authn.Identity, in ReleaseQueueInput, now time.Time) (ReleaseQueueView, error) {
	if db == nil {
		return ReleaseQueueView{}, errors.New("state store unavailable: HOLD")
	}
	if !releaseApplyVersion.MatchString(in.Version) {
		return ReleaseQueueView{}, errors.New("version must look like 0.11.2")
	}
	key := releaseQueuePrefix + in.Version + ".json"
	raw, _ := db.Get(key)
	switch in.Action {
	case "cancel":
		var it releaseItem
		if len(raw) == 0 || json.Unmarshal(raw, &it) != nil {
			return ReleaseQueueView{}, errors.New("release not queued")
		}
		if releaseTerminal(it.Stage) {
			return it.view(), nil
		}
		if it.Stage == "APPLY" || it.Stage == "VERIFY" {
			return it.view(), errors.New("release_apply already started: watch release_apply_status, cancel is refused")
		}
		it.move(now, "CANCELLED", "cancelled by "+identity.ID)
		next, _ := json.Marshal(it)
		if ok, err := db.Replace(key, raw, next); err != nil || !ok {
			return ReleaseQueueView{}, errors.New("release changed concurrently: retry")
		}
		return it.view(), nil
	case "", "enqueue":
	default:
		return ReleaseQueueView{}, errors.New("action must be enqueue or cancel")
	}
	if !shipCommit.MatchString(in.Commit) || !releaseQueueBranch.MatchString(in.Branch) || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(in.StoreID) {
		return ReleaseQueueView{}, errors.New("enqueue needs branch, full 40-hex commit and 32-hex store_id")
	}
	if len(raw) > 0 {
		var old releaseItem
		if json.Unmarshal(raw, &old) == nil && !releaseTerminal(old.Stage) {
			if old.Commit == in.Commit {
				return old.view(), nil
			}
			return old.view(), errors.New("this version is already being released from another commit: cancel it first")
		}
	}
	it := releaseItem{Version: in.Version, Branch: in.Branch, Commit: in.Commit, StoreID: in.StoreID, Identity: identity, CreatedAt: now, ShipItem: "ship-" + in.Commit[:12]}
	it.move(now, "QUEUED", "queued by "+identity.ID)
	next, _ := json.Marshal(it)
	if len(raw) > 0 {
		if ok, err := db.Replace(key, raw, next); err != nil || !ok {
			return ReleaseQueueView{}, errors.New("release changed concurrently: retry")
		}
	} else if err := db.Put(key, next); err != nil {
		return ReleaseQueueView{}, err
	}
	return it.view(), nil
}

func releaseQueueLoad(ctx context.Context, db *statestore.DB) ([]releaseItem, error) {
	if db == nil {
		return nil, errors.New("state store unavailable")
	}
	items := []releaseItem{}
	err := db.ScanContext(ctx, releaseQueuePrefix, func(_ string, raw []byte) error {
		var it releaseItem
		if json.Unmarshal(raw, &it) == nil && it.Version != "" {
			items = append(items, it)
		}
		return nil
	})
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items, err
}

type releaseWatcher struct {
	r      *toolRegistry
	db     *statestore.DB
	memory memory.Opener
	log    *audit.Logger
	now    func() time.Time
	// call is the tool invoker; tests replace it.
	call func(ctx context.Context, name string, args map[string]any) (map[string]any, error)
}

// tick advances the oldest unfinished release by at most one step: releases
// go strictly one at a time.
func (w *releaseWatcher) tick(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	items, err := releaseQueueLoad(ctx, w.db)
	if err != nil {
		return
	}
	for _, it := range items {
		if releaseTerminal(it.Stage) {
			continue
		}
		key := releaseQueuePrefix + it.Version + ".json"
		before, err := w.db.GetContext(ctx, key)
		if err != nil {
			return
		}
		next := it
		w.step(ctx, &next)
		raw, _ := json.Marshal(next)
		if ok, _ := w.db.Replace(key, before, raw); ok && next.Stage != it.Stage {
			w.announce(ctx, &next)
		}
		return
	}
}

func (w *releaseWatcher) invoke(ctx context.Context, it *releaseItem, name string, args map[string]any) (map[string]any, error) {
	ctx = authn.WithIdentity(withRoute(ctx, "release_queue"), it.Identity)
	if w.call != nil {
		return w.call(ctx, name, args)
	}
	return w.r.call(ctx, name, args)
}

// fail counts a transient failure; past the budget the release stops.
func (w *releaseWatcher) fail(it *releaseItem, now time.Time, err error) {
	it.Failures++
	it.Detail, it.UpdatedAt = truncateRunes(err.Error(), 600), now
	if it.Failures >= releaseStepBudget {
		it.move(now, "FAILED", it.Stage+": "+err.Error())
	}
}

func (w *releaseWatcher) step(ctx context.Context, it *releaseItem) {
	now := w.now().UTC()
	it.Ticks++
	key := func(step string) string { return "release-queue:" + it.Version + ":" + it.Commit + ":" + step }
	bucket := strconv.FormatInt(now.Unix()/30, 10)
	// The live Face ID grant of the queuing owner; none means wait.
	session, err := w.invoke(ctx, it, "admin_session_status", map[string]any{})
	sessionID := str(session, "id")
	if err != nil || str(session, "state") != "active" || sessionID == "" {
		const waiting = "waiting for an active Face ID window of "
		if !strings.HasPrefix(it.Detail, waiting) {
			// Once per wait: the reminder reaches MOTD and the SessionStart hook.
			it.History = append(it.History, now.Format("01-02 15:04")+" WAITING_FACEID at "+it.Stage)
			w.remind(ctx, it, "ждёт Face ID: открой окно администратора, выпуск продолжится сам")
		}
		it.Detail, it.UpdatedAt = waiting+it.Identity.ID+" (stage "+it.Stage+")", now
		return
	}
	switch it.Stage {
	case "QUEUED":
		it.PreviousVersion = installedVersion(ctx)
		it.move(now, "SHIP", "integration_ship "+it.Branch+" "+it.Commit[:12]+" (installed "+it.PreviousVersion+")")
	case "SHIP":
		args := map[string]any{"path": releaseQueueRepo, "branch": it.Branch, "commit": it.Commit, "admin_session_id": sessionID, "evidence": "auto", "id": it.ShipItem}
		if it.ApprovalID != "" {
			args["approval_id"] = it.ApprovalID
		}
		out, err := w.invoke(ctx, it, "integration_ship", args)
		if err != nil {
			w.fail(it, now, err)
			return
		}
		if p := str(out, "permit_id"); p != "" {
			it.TestPermit = p
		}
		stage := str(out, "stage")
		switch {
		case stage == "PUBLISHED":
			if it.TestPermit == "" {
				it.move(now, "FAILED", "main published but the sealed test permit is unknown")
				return
			}
			it.move(now, "BUILD", "main published; sealing the paired build")
		case stage == "READY_FOR_APPROVAL" && it.ApprovalID == "":
			a, err := w.invoke(ctx, it, "integration_approve", map[string]any{"admin_session_id": sessionID, "path": releaseQueueRepo, "id": it.ShipItem, "store_id": it.StoreID, "permit_id": it.TestPermit, "idempotency_key": key("approve")})
			if err != nil {
				w.fail(it, now, err)
				return
			}
			it.ApprovalID = str(a, "id")
			it.Detail, it.UpdatedAt = "approved in the Face ID window", now
		case stage == "TEST_FAILED" || stage == "CI_FAILED" || stage == "TEST_LOST" || stage == "TEST_FENCE_UNVERIFIED":
			it.move(now, "FAILED", stage+": "+str(out, "detail"))
		default:
			it.Detail, it.UpdatedAt = stage+": "+str(out, "detail"), now
		}
	case "BUILD":
		out, err := w.invoke(ctx, it, "release_build_prepare", map[string]any{"admin_session_id": sessionID, "path": releaseQueueRepo, "commit": it.Commit, "idempotency_key": key("build:" + bucket)})
		if err != nil {
			w.fail(it, now, err)
			return
		}
		switch str(out, "state") {
		case "SEALED":
			it.BuildPermit, it.LaunchID, it.SourceDigest = str(out, "permit_id"), str(out, "launch_id"), str(out, "manifest", "source", "release_digest")
			if it.BuildPermit == "" || it.LaunchID == "" || it.SourceDigest == "" {
				w.fail(it, now, errors.New("sealed build without permit, launch or digest"))
				return
			}
			it.move(now, "STAGE", "build sealed; running it")
		case "FAILED":
			it.move(now, "FAILED", "build prepare failed: "+str(out, "reason"))
		default:
			it.Detail, it.UpdatedAt = "build "+str(out, "state")+" "+str(out, "reason"), now
		}
	case "STAGE":
		out, err := w.invoke(ctx, it, "release_local", map[string]any{"version": it.Version, "current_version": it.PreviousVersion, "source_digest": it.SourceDigest, "build_permit": it.BuildPermit, "launch_id": it.LaunchID, "test_permit": it.TestPermit, "idempotency_key": key("local:" + bucket)})
		if err != nil {
			w.fail(it, now, err)
			return
		}
		// Once the build is fenced release_apply re-hashes the images itself.
		if s := str(out, "stage"); s == "COLLECTING" || s == "STAGED" {
			it.move(now, "APPLY", "build fenced; installing")
		} else {
			it.Detail, it.UpdatedAt = s+": "+str(out, "detail"), now
		}
	case "APPLY":
		st, err := w.invoke(ctx, it, "release_apply_status", map[string]any{"version": it.Version})
		if err != nil {
			w.fail(it, now, err)
			return
		}
		switch str(st, "state") {
		case "INSTALLED":
			it.move(now, "VERIFY", "installed; verifying production")
		case "FAILED":
			it.move(now, "FAILED", "install failed, the release helper rolled back to "+it.PreviousVersion+" ("+str(st, "unit_state")+")")
		case "APPLYING":
			it.Detail, it.UpdatedAt = "installing ("+str(st, "unit_state")+")", now
		default:
			// The same key replays the original apply after a lost reply.
			if _, err := w.invoke(ctx, it, "release_apply", map[string]any{"admin_session_id": sessionID, "version": it.Version, "store_id": it.StoreID, "build_permit": it.BuildPermit, "test_permit": it.TestPermit, "idempotency_key": key("apply")}); err != nil {
				w.fail(it, now, err)
				return
			}
			it.Detail, it.UpdatedAt = "release_apply started", now
		}
	case "VERIFY":
		out, err := w.invoke(ctx, it, "project_verify", map[string]any{"path": releaseQueueRepo, "expected_version": it.Version})
		if err == nil && out["ok"] == true {
			it.move(now, "DONE", it.Version+" in production and verified (rollback "+str(out, "rollback_version")+")")
			return
		}
		if err == nil {
			err = fmt.Errorf("project_verify not ok: installed %s", str(out, "installed_version"))
		}
		if it.Failures >= 4 {
			it.move(now, "FAILED", "installed but verification keeps failing: "+err.Error()+"; roll back to "+it.PreviousVersion+" by hand")
			return
		}
		w.fail(it, now, err)
	}
}

// announce leaves the stage change in the audit log and, for waits and
// outcomes, a due reminder that MOTD and the SessionStart hook show.
func (w *releaseWatcher) announce(ctx context.Context, it *releaseItem) {
	if w.log != nil {
		_ = w.log.Log(audit.Event{Type: "release_queue", Result: it.Version + " " + it.Stage + " " + it.Detail})
	}
	switch it.Stage {
	case "DONE":
		w.remind(ctx, it, "в проде и проверен: "+it.Detail)
		w.record(ctx, it, "decision", "Автовыпуск "+it.Version+": в проде", "Ветка "+it.Branch+" "+it.Commit[:12]+" выпущена без ручных шагов: "+strings.Join(it.History, "; "))
	case "FAILED":
		w.remind(ctx, it, "остановлен: "+it.Detail)
		w.record(ctx, it, "problem", "Автовыпуск "+it.Version+": остановлен", it.Detail+". Ход: "+strings.Join(it.History, "; "))
	}
}

func (w *releaseWatcher) remind(ctx context.Context, it *releaseItem, text string) {
	now := w.now().UTC()
	w.write(ctx, memory.Record{Kind: "reminder", Project: "mcpshka", Title: "Автовыпуск " + it.Version, Body: text, Tags: []string{"release", "autorelease"}, Source: "release_queue/" + it.Version, RemindAt: &now}, "remind:"+it.Version+":"+it.Stage+":"+text)
}

func (w *releaseWatcher) record(ctx context.Context, it *releaseItem, kind, title, body string) {
	w.write(ctx, memory.Record{Kind: kind, Project: "mcpshka", Title: title, Body: truncateRunes(body, 1200), Tags: []string{"release", "autorelease"}, Source: "release_queue/" + it.Version}, "record:"+it.Version+":"+it.Stage)
}

func (w *releaseWatcher) write(ctx context.Context, rec memory.Record, key string) {
	if w.memory == nil {
		return
	}
	_, _ = memory.WriteWith(ctx, w.memory, memory.WriteInput{Record: rec, IdempotencyKey: key})
}
