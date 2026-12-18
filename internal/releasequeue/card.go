package releasequeue

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/authn"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/cardlane"
	"mcpshka/internal/cardlane/candidate"
	"mcpshka/internal/diffreview"
	"mcpshka/internal/distributedci"
	"mcpshka/internal/integrationqueue"
	"mcpshka/internal/offbox"
	"mcpshka/internal/opencore"
	"mcpshka/internal/repopath"
	"mcpshka/internal/versionbump"
)

const cardIntake = "card-ship/v1/"
const cardResult = "card-ship-result/v1/"
const cardTick = 5 * time.Second

type CardInput struct {
	Card           string `json:"card" jsonschema:"Card ID MCP-NNN."`
	Branch         string `json:"branch" jsonschema:"Development branch holding the code commit."`
	Commit         string `json:"commit" jsonschema:"Full commit SHA at the branch tip."`
	AdminSessionID string `json:"admin_session_id" jsonschema:"Active Face ID session of the caller."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Reuse the same key and input to read the current release stage."`
}

type CardStage struct {
	Stage                string    `json:"stage"`
	At                   time.Time `json:"at"`
	ElapsedSeconds       int64     `json:"elapsed_seconds"`
	PreviousStageSeconds int64     `json:"previous_stage_seconds"`
}

type cardRequest struct {
	Input   CardInput
	Version string
}

func cardGit(ctx context.Context, repo string) cardcandidate.GitRead {
	return func(args ...string) ([]byte, error) {
		return diffreview.Repo(repo)(ctx, append([]string{"--no-replace-objects"}, args...)...)
	}
}

func (w *Watcher) EnqueueCard(ctx context.Context, owner authn.Identity, in CardInput, admit func() error) (View, error) {
	if w == nil || w.DB == nil || w.CardObserver == nil || w.FixCard == nil {
		return View{}, errors.New("card release watcher unavailable")
	}
	if owner.ID == "" || !cardflag.Valid(in.Card) || !branchRe.MatchString(in.Branch) || in.Branch == "main" || !commitRe.MatchString(in.Commit) ||
		in.AdminSessionID == "" || strings.TrimSpace(in.IdempotencyKey) == "" || len(in.IdempotencyKey) > 192 {
		return View{}, errors.New("module_ship requires card, development branch, full commit, active admin_session_id and idempotency_key")
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(owner.ID+"\x00"+in.IdempotencyKey)))
	if view, found, err := w.lookupCard(key, in); found || err != nil {
		return view, err
	}
	start := w.Now().UTC()
	if err := admit(); err != nil {
		return View{}, err
	}
	git := cardGit(ctx, Repo)
	head, err := git("rev-parse", "--verify", "refs/heads/"+in.Branch)
	if err != nil || strings.TrimSpace(string(head)) != in.Commit {
		return View{}, errors.New("commit must be the current tip of the named development branch")
	}
	rawBase, err := git("rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return View{}, err
	}
	base := strings.TrimSpace(string(rawBase))
	if err := cardcandidate.CheckDiff(git, base, in.Commit); err != nil {
		return View{}, err
	}
	it := Item{Identity: owner, OAuthClientID: owner.OAuthClientID, Card: in.Card, CardKey: key, Branch: in.Branch, Code: in.Commit, Commit: in.Commit, Base: base, Evidence: "affected", CreatedAt: start}
	it.move(start, "CARD_REVIEW", "checking main..code with FastLaneAllowed and REV")
	findings, err := diffreview.Review(ctx, func(_ context.Context, args ...string) ([]byte, error) { return git(args...) }, base, in.Commit, opencore.ExcludedIn(Repo))
	if err != nil {
		return View{}, fmt.Errorf("REV: %w", err)
	}
	if len(findings) > 0 {
		return View{}, errors.New("REV: " + strings.Join(findings, "; "))
	}
	version, _, err := cardcandidate.BumpPlan(git, in.Commit)
	if err != nil {
		return View{}, err
	}
	it.Version = version
	it.PreviousVersion = w.Installed(ctx)
	declared, err := versionbump.Read(func(path string) ([]byte, error) { return git("show", in.Commit+":"+path) })
	if err != nil || declared.String() != it.PreviousVersion {
		return View{}, errors.New("code version must match the installed rollback checkpoint")
	}
	it.move(w.Now().UTC(), "CARD_TEST", "selecting affected packages and archlint")
	item, err := json.Marshal(it)
	if err != nil {
		return View{}, err
	}
	request, err := json.Marshal(cardRequest{Input: in, Version: version})
	if err != nil {
		return View{}, err
	}
	ok, err := w.claimCard(version, key, item, request)
	if err != nil {
		return View{}, err
	}
	if !ok {
		if view, found, err := w.lookupCard(key, in); found || err != nil {
			return view, err
		}
		return View{}, fmt.Errorf("release %s already has a queue item", version)
	}
	return it.view(), nil
}

// Failed work that never reached integration can release its patch slot.
func (w *Watcher) claimCard(version, key string, item, request []byte) (bool, error) {
	slot := Prefix + version + ".json"
	old, err := w.DB.Get(slot)
	if errors.Is(err, os.ErrNotExist) {
		return w.DB.PutAllIfAbsent(map[string][]byte{slot: item, cardIntake + key: request}, "", 0)
	}
	if err != nil {
		return false, err
	}
	var prior Item
	if err := json.Unmarshal(old, &prior); err != nil {
		return false, err
	}
	if prior.Stage != "DISCOVERED" {
		if prior.Card == "" || prior.Stage != "FAILED" || prior.Commit != prior.Code {
			return false, nil
		}
		if _, err := w.DB.Get(cardResult + prior.CardKey); err != nil {
			return false, err
		}
	}
	return w.DB.ReplaceWithJournal(slot, old, item, cardIntake+key, request)
}

func (w *Watcher) lookupCard(key string, in CardInput) (View, bool, error) {
	raw, err := w.DB.Get(cardIntake + key)
	if errors.Is(err, os.ErrNotExist) {
		return View{}, false, nil
	}
	if err != nil {
		return View{}, false, err
	}
	var request cardRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return View{}, true, err
	}
	if request.Input != in {
		return View{}, true, errors.New("idempotency_key already used with different module_ship input")
	}
	item, err := w.DB.Get(Prefix + request.Version + ".json")
	if err != nil {
		return View{}, true, err
	}
	var it Item
	if err := json.Unmarshal(item, &it); err != nil {
		return View{}, true, err
	}
	if it.CardKey != key {
		raw, err := w.DB.Get(cardResult + key)
		if err != nil {
			return View{}, true, err
		}
		var result View
		err = json.Unmarshal(raw, &result)
		return result, true, err
	}
	return it.view(), true, nil
}

func (it *Item) cardObservation() cardlane.Card {
	return cardlane.Card{Version: it.Version, ID: it.Card, Commit: it.Commit, Owner: it.Identity.ID}
}

func (it *Item) cardPath() string {
	return filepath.Join("/root/repos/wt", "card-ship-"+it.CardKey)
}

func (it *Item) cardCheckout(ctx context.Context) error {
	path := it.cardPath()
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if _, err := readReleaseGit(ctx, Repo, "worktree", "add", "--detach", "--", path, it.Code); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if repopath.Worktree(path) != Repo {
		return errors.New("card test worktree is outside the release repository")
	}
	git := cardGit(ctx, path)
	head, err := git("rev-parse", "--verify", "HEAD")
	if err != nil || strings.TrimSpace(string(head)) != it.Code {
		return errors.New("card test worktree has a different commit")
	}
	dirty, err := git("status", "--porcelain", "--untracked-files=all")
	if err != nil || len(dirty) != 0 {
		return errors.New("card test worktree must be clean")
	}
	return nil
}

func (w *Watcher) testCard(ctx context.Context, it *Item, now time.Time) {
	if it.CardJob == "" {
		w.startCardTests(ctx, it, now, false)
		return
	}
	out, err := w.invoke(ctx, it, "job_status", map[string]any{"job_id": it.CardJob})
	if err != nil {
		it.Detail, it.UpdatedAt = "waiting for affected test status: "+err.Error(), now
		return
	}
	state := str(out, "state")
	if state == "failed" && strings.HasSuffix(str(out, "error"), offbox.RestartedFallback) {
		w.startCardTests(ctx, it, now, true)
		return
	}
	switch state {
	case "done", "failed", "cancelled", "timed_out":
	default:
		it.Detail, it.UpdatedAt = "affected tests "+it.CardJob+" "+state, now
		return
	}
	if _, err := readReleaseGit(ctx, Repo, "worktree", "remove", "--", it.cardPath()); err != nil {
		if _, statErr := os.Lstat(it.cardPath()); !errors.Is(statErr, os.ErrNotExist) {
			it.move(now, "FAILED", "test checkout retained at "+it.cardPath()+": "+err.Error())
			return
		}
	}
	if state != "done" || fmt.Sprint(out["exit_code"]) != "0" {
		it.move(now, "FAILED", "affected tests "+it.CardJob+" "+state)
		return
	}
	it.move(now, "CARD_BUMP", "affected tests and archlint passed")
}

// cardTestTimeout grows with the selection: 7 min for a small card, a
// minute per package beyond seven, at most 20 min.
func cardTestTimeout(packages int) int {
	return min(1200, 420+60*max(0, packages-7))
}

func (w *Watcher) startCardTests(ctx context.Context, it *Item, now time.Time, local bool) {
	packages, err := distributedci.CardAffected(ctx, Repo, it.Code, it.Base)
	if err == nil && len(packages) == 0 {
		err = errors.New("affected selection requires the full suite; use the release train")
	}
	if err != nil {
		it.move(w.Now().UTC(), "FAILED", err.Error())
		return
	}
	const archlint = "./internal/archlint"
	found := false
	for _, pkg := range packages {
		found = found || pkg == archlint
	}
	if !found {
		packages = append(packages, archlint)
	}
	if err := it.cardCheckout(ctx); err != nil {
		w.fail(it, now, err)
		return
	}
	key := "card-test:" + it.CardKey
	if local {
		key += ":resumed-h96"
	}
	out, err := w.invoke(offbox.WithCardTest(ctx, it.cardPath()), it, "project_test", map[string]any{"path": it.cardPath(), "packages": packages, "timeout_seconds": cardTestTimeout(len(packages)), "local": local, "idempotency_key": key})
	if err == nil {
		if id := str(out, "job", "id"); id != "" {
			it.CardJob = id
		} else {
			err = errors.New("project_test did not return a job")
		}
	}
	if err != nil {
		w.fail(it, now, err)
	}
}

func (w *Watcher) bumpCard(ctx context.Context, it *Item, now time.Time) {
	branch := "card-release/" + it.CardKey
	commit, err := cardcandidate.CommitBump(ctx, Repo, branch, it.Card, it.Base, it.Code, it.Version)
	if err != nil {
		w.fail(it, now, err)
		return
	}
	it.Branch, it.Commit = branch, commit
	it.ShipItem = integrationqueue.DefaultShipID(commit)
	it.move(w.Now().UTC(), "SHIP", "version bump committed; sealing protected card integration")
}

func cardStore(out map[string]any) string {
	dir := str(out, "repository", "common_dir")
	if filepath.Dir(dir) != "/root/repos/mcpshka-controlled" {
		return ""
	}
	id, ok := strings.CutSuffix(filepath.Base(dir), ".git")
	if !ok || len(id) != 32 {
		return ""
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return ""
		}
	}
	return id
}
