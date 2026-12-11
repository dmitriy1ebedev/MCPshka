package cardlane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/authn"
	candidate "mcpshka/internal/cardlane/candidate"
	"mcpshka/internal/cardlane/train"
	"mcpshka/internal/diffreview"
	"mcpshka/internal/issues"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/statestore"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/adminops"
	"mcpshka/internal/versionbump"
)

type TrainInput struct {
	Session string `json:"admin_session_id" jsonschema:"Your active Face ID window."`
	Key     string `json:"idempotency_key" jsonschema:"Reuse to recover the same train run."`
}

type Train struct {
	train.Journal
	Watcher   *releasequeue.Watcher
	Installed func(context.Context) string
	Issues    func() *issues.Store
	Guard     func(string, string) error
}

func RegisterTrain(add func(tooldef.Def), db *statestore.DB, t *Train) {
	t.Journal = train.Journal{DB: db}
	add(tooldef.New(&mcp.Tool{Name: "train_status", Description: "Read the last release train, cards since it, next run, and the current journal.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, train.Status, error) {
			status, _, err := t.Status(ctx, time.Now(), t.Installed(ctx))
			return nil, status, err
		}))
	add(tooldef.New(&mcp.Tool{Name: "train_run", Description: "Start a full release train in your active Face ID window. Reuse the key to read the same run.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in TrainInput) (*mcp.CallToolResult, train.Run, error) {
			var zero train.Run
			owner, err := adminops.Owner(ctx)
			if err != nil {
				return nil, zero, err
			}
			if t.Watcher == nil || in.Session == "" || len(in.Key) > 192 || strings.TrimSpace(in.Key) == "" {
				return nil, zero, errors.New("train_run requires the watcher, admin_session_id and idempotency_key")
			}
			if same, err := t.Find(ctx, owner, "manual:"+in.Key); err != nil || same.ID != "" {
				return nil, same, err
			}
			window, err := adminops.Run[rootbroker.AdminSessionView](ctx, "status", in.Session, owner)
			if err != nil {
				return nil, zero, err
			}
			if window.ID != in.Session || window.Owner != owner || window.State != "active" {
				return nil, zero, errors.New("train_run requires your active Face ID window")
			}
			now := time.Now()
			status, cards, err := t.Status(ctx, now, t.Installed(ctx))
			if err != nil {
				return nil, zero, err
			}
			run, err := t.Start(ctx, now, status.Last, owner, "manual:"+in.Key, "manual", cards, excluded(status))
			return nil, run, err
		}))
}

func excluded(s train.Status) map[string]string {
	if s.Run != nil && s.Run.Base == s.Last {
		return s.Run.Excluded
	}
	return nil
}

func (t *Train) Tick(ctx context.Context) error {
	err := t.tick(ctx, time.Now())
	if err != nil {
		slog.Warn("train tick", "error", err)
	}
	return err
}

func (t *Train) tick(ctx context.Context, now time.Time) error {
	r, before, err := t.Current(ctx)
	if err != nil {
		return err
	}
	if r.ID == "" || r.Done() {
		s, cards, err := t.Status(ctx, now, t.Installed(ctx))
		if err != nil || s.Next.After(now) {
			return err
		}
		window, err := adminops.Run[rootbroker.AdminSessionView](ctx, "window")
		if err != nil {
			return err
		}
		owner := window.Owner
		if window.State != "active" || owner == "" {
			owner = ""
		}
		_, err = t.Start(ctx, now, s.Last, owner, "auto:"+s.Last+":"+now.UTC().Format(time.RFC3339), s.Reason, cards, excluded(s))
		return err
	}
	items, err := releasequeue.Load(ctx, t.DB)
	if err != nil {
		return err
	}
	events := len(r.Events)
	if err = t.advance(ctx, now, &r, items); err != nil {
		t.hold(&r, now, err.Error())
	}
	if len(r.Events) > events {
		return t.Save(r, before)
	}
	return nil
}

func (t *Train) hold(r *train.Run, now time.Time, reason string) {
	reason = "HOLD: " + reason
	if len(r.Events) == 0 || r.Events[len(r.Events)-1].Detail != reason {
		r.Move(now, r.Stage, reason)
	}
}

func (t *Train) window(ctx context.Context, r *train.Run, now time.Time) (string, error) {
	w, err := adminops.Run[rootbroker.AdminSessionView](ctx, "window")
	if err != nil {
		return "", err
	}
	if w.State != "active" || w.ID == "" || w.Owner == "" || (r.Owner != "" && w.Owner != r.Owner) {
		return "", errors.New("waiting for owner's active Face ID window")
	}
	if r.Owner == "" {
		r.Owner = w.Owner
		r.Move(now, r.Stage, "owner Face ID window active")
	}
	return w.ID, nil
}

func (t *Train) call(ctx context.Context, r *train.Run, name string, args map[string]any) (map[string]any, error) {
	return t.Watcher.Call(authn.WithIdentity(ctx, authn.Identity{ID: r.Owner, Role: "owner", Scopes: []string{"*"}, Source: "release_train"}), name, args)
}

func trainGit(ctx context.Context, args ...string) ([]byte, error) {
	return diffreview.Repo(releasequeue.Repo)(ctx, append([]string{"--no-replace-objects"}, args...)...)
}

func (t *Train) advance(ctx context.Context, now time.Time, r *train.Run, items []releasequeue.Item) error {
	switch r.Stage {
	case "QUEUED":
		return t.prepare(ctx, now, r, items)
	case "FULL_TEST":
		item, ok := findRelease(items, r.Version, r.Commit)
		if !ok {
			return t.enqueue(ctx, now, r, items)
		}
		switch item.Stage {
		case "DONE":
			if item.TestPermit == "" || item.TestLaunch == "" {
				return errors.New("full train has no sealed test job evidence")
			}
			r.Evidence = "job:" + item.TestLaunch
			r.Move(now, "ACCEPT", "installed version verified with "+r.Evidence)
		case "FAILED":
			return t.startSearch(ctx, now, r, item)
		case "CANCELLED":
			r.Move(now, "RED", item.Stage+": "+item.Detail)
		default:
			detail := item.Stage + ": " + item.Detail
			if detail != r.Events[len(r.Events)-1].Detail {
				r.Move(now, r.Stage, detail)
			}
		}
	case "BISECT":
		return t.probe(ctx, now, r)
	case "RECOVER":
		return t.recover(ctx, now, r, items)
	case "ACCEPT":
		return t.accept(ctx, now, r)
	}
	return nil
}

func findRelease(items []releasequeue.Item, version, commit string) (releasequeue.Item, bool) {
	for _, it := range items {
		if it.Version == version && it.Commit == commit {
			return it, true
		}
	}
	return releasequeue.Item{}, false
}

func (t *Train) prepare(ctx context.Context, now time.Time, r *train.Run, items []releasequeue.Item) error {
	if r.Owner == "" {
		prior := protectedRelease(items, t.Installed(ctx))
		if prior.Identity.ID == "" || prior.Identity.Role != "owner" {
			if _, err := t.window(ctx, r, now); err != nil {
				return err
			}
		} else {
			r.Owner = prior.Identity.ID
			r.Move(now, r.Stage, "release owner verified from installed release history")
		}
	}
	for _, it := range items {
		switch it.Stage {
		case "DONE", "FAILED", "CANCELLED", "DISCOVERED":
		default:
			return fmt.Errorf("release %s is %s", it.Version, it.Stage)
		}
	}
	installed := t.Installed(ctx)
	v, err := versionbump.Parse(installed)
	if err != nil {
		return err
	}
	if v.Train().String() != r.Base {
		r.Move(now, "RED", "base train changed to "+v.Train().String())
		return nil
	}
	_, cards, err := t.Releases(ctx, installed)
	if err != nil {
		return err
	}
	r.Cards = nil
	for _, c := range cards {
		if r.Excludes(c) {
			continue
		}
		d, err := candidate.ReadCandidate(func(args ...string) ([]byte, error) { return trainGit(ctx, args...) }, c.Commit)
		if err != nil || d.Card != c.ID {
			return fmt.Errorf("cannot verify card %s at %s", c.ID, c.Commit)
		}
		c.Base, c.Code = d.Base, d.Code
		r.Cards = append(r.Cards, c)
	}
	slices.SortFunc(r.Cards, func(a, b train.Card) int {
		av, _ := versionbump.Parse(a.Version)
		bv, _ := versionbump.Parse(b.Version)
		return av.Patch - bv.Patch
	})
	tip, err := trainGit(ctx, "rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return err
	}
	r.Version = (versionbump.Version{Minor: v.Minor + 1}).String()
	r.Tip = strings.TrimSpace(string(tip))
	r.Branch = "train/" + r.ID + "/release-" + r.Tip[:12]
	for _, c := range r.Cards {
		if _, err := trainGit(ctx, "merge-base", "--is-ancestor", c.Commit, r.Tip); err != nil {
			return fmt.Errorf("card %s is absent from the pinned main history: %w", c.ID, err)
		}
	}
	pinned, err := versionbump.Read(func(path string) ([]byte, error) { return trainGit(ctx, "show", r.Tip+":"+path) })
	if err != nil {
		return err
	}
	if pinned.String() != installed {
		return errors.New("main version differs from the installed rollback checkpoint")
	}
	r.Commit, err = candidate.TrainCommit(ctx, releasequeue.Repo, r.Branch, r.Tip, r.Version, nil)
	if err != nil {
		return err
	}
	r.Move(now, "FULL_TEST", "pinned "+r.Version+" at "+r.Commit)
	return nil
}

func (t *Train) enqueue(ctx context.Context, now time.Time, r *train.Run, items []releasequeue.Item) error {
	tip, err := trainGit(ctx, "rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(tip)) != r.Tip {
		r.Move(now, "QUEUED", "main advanced before queue admission; rebuilding the candidate")
		return nil
	}
	store := protectedRelease(items, t.Installed(ctx)).StoreID
	if store == "" {
		return errors.New("no protected store from the installed release")
	}
	// release_apply admits only an active Face ID window (01.12: the first
	// nightly train held at FULL_TEST on a missing admin_session_id).
	window, err := t.window(ctx, r, now)
	if err != nil {
		return err
	}
	_, err = t.call(ctx, r, "release_apply", map[string]any{"action": "queue", "version": r.Version, "branch": r.Branch, "commit": r.Commit, "store_id": store, "evidence": "auto", "admin_session_id": window, "idempotency_key": "train:" + r.ID + ":" + r.Commit})
	if err == nil {
		r.Move(now, "FULL_TEST", "queued full release_apply with evidence=auto")
	}
	return err
}

func protectedRelease(items []releasequeue.Item, installed string) releasequeue.Item {
	if installed == "" {
		return releasequeue.Item{}
	}
	var previous releasequeue.Item
	for _, it := range items {
		if it.Stage != "DONE" || it.StoreID == "" {
			continue
		}
		if it.Version == installed {
			return it
		}
		if releasequeue.NewerRelease(installed, it.Version) && (previous.Version == "" || releasequeue.NewerRelease(it.Version, previous.Version)) {
			previous = it
		}
	}
	return previous
}
