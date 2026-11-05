package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// integration_ship drives one commit through the whole integration conveyor:
// enqueue → sealed test → launch → fence → (explicit integration_approve) →
// worker → recover → publish. Each call performs the next safe step through the same wrapped
// tools as a direct call (tool_invoke), so authorization, Face ID, retry keys,
// receipts and admission run exactly as before. Retry keys are derived from
// the commit and step, so a lost reply or a restart is just another call.

type IntegrationShipInput struct {
	Path           string `json:"path" jsonschema:"Canonical repository root, e.g. /root/repos/mcpshka."`
	Branch         string `json:"branch" jsonschema:"Branch that holds the candidate commit."`
	Commit         string `json:"commit" jsonschema:"Full 40-hex candidate commit."`
	TargetBranch   string `json:"target_branch,omitempty" jsonschema:"Default main."`
	AdminSessionID string `json:"admin_session_id" jsonschema:"Active Face ID administrative session."`
	ApprovalID     string `json:"approval_id,omitempty" jsonschema:"ID from integration_approve; ship stops at READY_FOR_APPROVAL until it is given."`
	Evidence       string `json:"evidence,omitempty" jsonschema:"module (default), gitverse or ci — passed to integration_test_prepare."`
	Attempt        int    `json:"attempt,omitempty" jsonschema:"Test run 1-9 (default 1); raise it to retest the same commit after a failed run."`
	Scope          string `json:"scope,omitempty" jsonschema:"ROADMAP scope of the integration item (default P7)."`
	ID             string `json:"id,omitempty" jsonschema:"Integration item ID; default ship-<commit[:12]>."`
}

type IntegrationShipResult struct {
	Stage      string `json:"stage"`
	Done       bool   `json:"done"`
	Commit     string `json:"commit"`
	ItemID     string `json:"item_id"`
	PermitID   string `json:"permit_id,omitempty"`
	LaunchID   string `json:"launch_id,omitempty"`
	ApprovalID string `json:"approval_id,omitempty"`
	Detail     string `json:"detail,omitempty"`
	NextAction string `json:"next_action"`
}

var shipCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// shipEnv isolates the two host reads ship needs, for tests.
type shipEnv struct {
	head      func(ctx context.Context, repo, branch string) (string, error)
	roadmap   func(repo string) (string, error)
	active    func(ctx context.Context, unit string) bool
	unitState func(ctx context.Context, unit string) (string, error)
	now       func() time.Time
}

func defaultShipEnv() shipEnv {
	return shipEnv{
		head: func(ctx context.Context, repo, branch string) (string, error) {
			out, err := exec.CommandContext(ctx, "/usr/bin/git", "-C", repo, "rev-parse", "--verify", "refs/heads/"+branch).Output()
			return strings.TrimSpace(string(out)), err
		},
		roadmap: func(repo string) (string, error) {
			raw, err := os.ReadFile(filepath.Join(repo, "ROADMAP.md"))
			if err != nil {
				return "", err
			}
			sum := sha256.Sum256(raw)
			return hex.EncodeToString(sum[:]), nil
		},
		active: func(ctx context.Context, unit string) bool {
			return exec.CommandContext(ctx, "/usr/bin/systemctl", "is-active", "--quiet", unit).Run() == nil
		},
		unitState: func(ctx context.Context, unit string) (string, error) {
			child, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			out, err := exec.CommandContext(child, "/usr/bin/systemctl", "show", "--property=ActiveState", "--value", unit).Output()
			return strings.TrimSpace(string(out)), err
		},
		now: time.Now,
	}
}

func registerIntegrationShip(r *toolRegistry) {
	closed := false
	tool := &mcp.Tool{
		Name:        "integration_ship",
		Description: "Move one commit through the whole integration conveyor with repeated calls: each call performs the next safe step (enqueue, sealed test prepare/launch/fence, then — after the explicit integration_approve review, whose approval_id you pass back — worker, recover, publish main) and returns stage, every ID and next_action. Same gates as calling those tools directly; retry keys are derived from commit and step, so repeat the same call after a lost reply, restart or wait. Never merges, rebases or deploys.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed},
	}
	captureCapability[IntegrationShipInput, IntegrationShipResult](r, tool)
	env := defaultShipEnv()
	mcp.AddTool(r.server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in IntegrationShipInput) (*mcp.CallToolResult, IntegrationShipResult, error) {
		out, err := r.ship(ctx, env, in)
		return nil, out, err
	})
}

func (r *toolRegistry) call(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	if run, ok := ctx.Value(shipRunKey{}).(*shipRun); ok {
		run.step.Store(name)
	}
	res, err := r.invoke(ctx, ToolInvokeInput{Name: name, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	raw, err := json.Marshal(res.Output)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("%s: unexpected output", name)
		}
	}
	return out, nil
}

// canary runs executor-canary <action> and decodes its JSON reply.
func (r *toolRegistry) canary(ctx context.Context, workdir, action, permit, launch, key string) (map[string]any, error) {
	job, err := r.call(ctx, "exec_start", map[string]any{"command": "mcpshka", "args": []any{"executor-canary", action, permit, launch}, "workdir": workdir, "idempotency_key": key})
	if err != nil {
		return nil, err
	}
	id, _ := job["id"].(string)
	if id == "" {
		return nil, errors.New("executor-canary: no job id")
	}
	text, err := r.call(ctx, "job_output", map[string]any{"job_id": id})
	if err != nil {
		return nil, err
	}
	body, _ := text["text"].(string)
	out := map[string]any{}
	if err := json.Unmarshal([]byte(strings.TrimSpace(body)), &out); err != nil {
		return nil, fmt.Errorf("executor-canary %s: %s", action, strings.TrimSpace(body))
	}
	return out, nil
}

func str(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[k]
	}
	s, _ := cur.(string)
	return s
}

func (r *toolRegistry) shipStep(ctx context.Context, env shipEnv, in IntegrationShipInput) (IntegrationShipResult, error) {
	if !shipCommit.MatchString(in.Commit) || in.Path == "" || in.Branch == "" || in.AdminSessionID == "" {
		return IntegrationShipResult{}, errors.New("integration_ship needs path, branch, full commit and admin_session_id")
	}
	if in.TargetBranch == "" {
		in.TargetBranch = "main"
	}
	if in.Evidence == "" {
		in.Evidence = "module"
	}
	if in.Attempt == 0 {
		in.Attempt = 1
	}
	if in.Scope == "" {
		in.Scope = "P7"
	}
	if in.ID == "" {
		in.ID = "ship-" + in.Commit[:12]
	}
	out := IntegrationShipResult{Commit: in.Commit, ItemID: in.ID}
	// The item ID is part of the key: a new item for the same commit (after a
	// cancel) replayed the old item's worker launch (BUG-20261104-37).
	key := func(step string) string {
		return "ship:" + in.ID + ":" + in.Commit + ":" + strconv.Itoa(in.Attempt) + ":" + step
	}
	again := func(stage, detail string) (IntegrationShipResult, error) {
		out.Stage, out.Detail, out.NextAction = stage, detail, "call integration_ship again with the same arguments in ~60 s"
		return out, nil
	}

	// 1. Admission: an integration item pinned to the live target head.
	status, err := r.call(ctx, "integration_status", map[string]any{"path": in.Path, "id": in.ID})
	if err != nil {
		return out, err
	}
	switch item, _ := status["item"].(map[string]any); {
	case status["found"] != true:
		head, err := env.head(ctx, in.Path, in.TargetBranch)
		if err != nil || !shipCommit.MatchString(head) {
			return out, errors.New("target branch head unreadable: HOLD")
		}
		// The ROADMAP pin is part of the key: a refused enqueue (ROADMAP over
		// the size limit) burnt the key and the fixed retry conflicted
		// (BUG-20261023-72).
		sum, err := env.roadmap(in.Path)
		if err != nil {
			return out, fmt.Errorf("ROADMAP.md unreadable at %s: HOLD; it lives only in the canonical repository root, so pass that root as path and the worktree's branch as branch", in.Path)
		}
		if _, err := r.call(ctx, "integration_enqueue", map[string]any{"path": in.Path, "id": in.ID, "branch": in.Branch, "commit": in.Commit, "target_branch": in.TargetBranch, "target_head": head, "roadmap_sha256": sum, "scope": in.Scope, "idempotency_key": key("enqueue:" + sum[:min(len(sum), 16)])}); err != nil {
			return out, err
		}
	case str(item, "state") == "published":
		out.Stage, out.Done, out.NextAction = "PUBLISHED", true, "integration complete; deploy separately"
		return out, nil
	case str(item, "state") == "cancelled":
		return out, errors.New("integration item is cancelled: use a new id")
	case str(item, "request", "commit") != in.Commit:
		return out, errors.New("integration item belongs to another commit: use a new id")
	}

	// 2. Sealed test evidence for the exact commit. Polling needs a fresh key.
	bucket := strconv.FormatInt(env.now().Unix()/20, 10)
	// MCPshka drives CI itself (owner 03.11.2026: «не только ИИ-агенты, но и
	// сама MCPshka»): with GitVerse evidence it publishes the snapshot, fans
	// it out to MosHub and GitHub, and waits for the run before sealing.
	if in.Evidence == "ci" {
		if stage, detail, next := r.shipGitHubCI(ctx, in.Commit, key, bucket); stage != "" {
			out.Stage, out.Detail, out.NextAction = stage, detail, next
			return out, nil
		}
	}
	if in.Evidence == "gitverse" {
		if stage, detail, next := r.shipCI(ctx, in.Commit, key, bucket); stage != "" {
			out.Stage, out.Detail, out.NextAction = stage, detail, next
			return out, nil
		}
	}
	prep, err := r.call(ctx, "integration_test_prepare", map[string]any{"admin_session_id": in.AdminSessionID, "path": in.Path, "commit": in.Commit, "evidence": in.Evidence, "attempt": in.Attempt, "idempotency_key": key("prepare:" + bucket)})
	if err != nil {
		return out, err
	}
	out.PermitID, out.LaunchID = str(prep, "permit_id"), str(prep, "launch_id")
	if str(prep, "state") != "SEALED" {
		return again("TEST_PREPARING", "sealed test is being prepared ("+str(prep, "state")+")")
	}
	st, err := r.canary(ctx, in.Path, "status", out.PermitID, out.LaunchID, key("status:"+bucket))
	if err != nil {
		return out, err
	}
	launches, _ := st["launches"].([]any)
	result, _ := st["result"].(map[string]any)
	switch {
	case str(st, "state") == "ACTIVE" && len(launches) == 0:
		if _, err := r.canary(ctx, in.Path, "launch", out.PermitID, out.LaunchID, key("launch")); err != nil {
			return out, err
		}
		return again("TEST_LAUNCHED", "sealed test started")
	case str(st, "state") == "ACTIVE" && result == nil:
		if env.unitState == nil || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(out.LaunchID) {
			return again("TEST_UNKNOWN", "evidence worker unit cannot be observed")
		}
		state, err := env.unitState(ctx, "mcpshka-executor-"+out.LaunchID+".service")
		if err != nil {
			return again("TEST_UNKNOWN", "evidence worker unit observation unavailable")
		}
		if state == "inactive" || state == "failed" {
			// Close the race with a result committed just before the unit exited.
			fresh, err := r.canary(ctx, in.Path, "status", out.PermitID, out.LaunchID, key("lost-status:"+bucket))
			if err != nil {
				return out, err
			}
			if fresh["result"] != nil {
				return again("TEST_FINISHING", "result recorded while observing the stopped evidence worker")
			}
			out.Stage, out.Detail = "TEST_LOST", "sealed test unit is "+state+" without a result; reconcile the old permit"
			out.NextAction = "repeat integration_ship with attempt " + strconv.Itoa(in.Attempt+1) + " after reconciling the lost test permit"
			if in.Attempt >= 9 {
				out.NextAction = "test attempt limit reached; reconcile the lost test permit and prepare a new commit"
			}
			return out, nil
		}
		if state != "active" && state != "activating" && state != "deactivating" && state != "reloading" {
			return again("TEST_UNKNOWN", "evidence worker unit state is unknown")
		}
		return again("TEST_RUNNING", "sealed test is running")
	case str(st, "state") == "ACTIVE":
		if _, err := r.canary(ctx, in.Path, "canary-fence", out.PermitID, out.LaunchID, key("fence")); err != nil {
			out.Stage, out.Detail = "TEST_FENCE_UNVERIFIED", "result recorded, but the original worker stop or cgroup could not be verified: "+err.Error()
			out.NextAction = "reconcile the original test permit with executor-canary canary-recover; repeat integration_ship with the same attempt after the fence is verified"
			return out, nil
		}
		return again("TEST_FENCING", "result recorded; fence verified, including workers stopped by systemd")
	case str(st, "state") != "FENCED":
		return again("TEST_"+str(st, "state"), "waiting for the executor")
	case str(st, "result", "state") != "SUCCEEDED":
		out.Stage, out.NextAction = "TEST_FAILED", "fix the commit, or repeat with attempt "+strconv.Itoa(in.Attempt+1)+" for a flaky run"
		out.Detail = "sealed test " + str(st, "result", "state")
		return out, nil
	}

	// 3. Review stays an explicit act: ship never approves. The owner (or the
	// agent acting in the owner's Face ID window) calls integration_approve
	// after reading the target..candidate diff and passes its id back here.
	if in.ApprovalID == "" {
		out.Stage = "READY_FOR_APPROVAL"
		out.Detail = "sealed test SUCCEEDED; review the diff " + in.TargetBranch + ".." + in.Commit
		out.NextAction = "call integration_approve(path, id=" + in.ID + ", store_id, permit_id=" + out.PermitID + "), then integration_ship again with approval_id"
		return out, nil
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(in.ApprovalID) {
		return out, errors.New("approval_id must be the 64-hex id returned by integration_approve")
	}
	out.ApprovalID = in.ApprovalID
	ids := map[string]any{"permit_id": out.PermitID, "approval_id": out.ApprovalID, "workdir": in.Path}
	with := func(k, v string) map[string]any {
		m := map[string]any{k: v}
		for a, b := range ids {
			m[a] = b
		}
		if k == "action" {
			m["idempotency_key"] = key("worker")
		}
		return m
	}

	// 4. Integration worker, then root reconciliation once its unit stopped.
	launch, err := r.call(ctx, "integration_worker_launch", with("action", "launch"))
	if err != nil {
		return out, err
	}
	if id := str(launch, "runtime", "launch", "launch_id"); id != "" && env.active(ctx, "mcpshka-executor-"+id+".service") {
		// A worker that recorded its effect stays alive until it is fenced;
		// waiting for the unit to stop held ship for its whole 13 min runtime
		// (BUG-20261024-95).
		// The launch reply is an idempotent replay of the first call and never
		// carries a later result; read the live worker state (BUG-20261024-95).
		live, err := r.call(ctx, "integration_worker_status", with("action", "status"))
		if err != nil {
			return out, err
		}
		if str(live, "runtime", "worker", "result", "state") == "EXITED_UNFENCED" {
			fence := with("action", "fence")
			fence["idempotency_key"] = key("worker-fence")
			if _, err := r.call(ctx, "integration_worker_fence", fence); err != nil {
				return out, err
			}
			return again("WORKER_FENCING", "worker effect recorded; fence requested")
		}
		return again("WORKER_RUNNING", "integration worker is applying the fast-forward")
	}
	claim, err := r.call(ctx, "integration_recovery_status", ids)
	if err != nil {
		return out, err
	}
	if str(claim, "state") != "RELEASED" {
		claim, err = r.call(ctx, "integration_recover", with("idempotency_key", key("recover:"+bucket)))
		if err != nil {
			// A worker that recorded its effect but died unfenced (timeout
			// under load) holds recovery until it is recovered itself
			// (BUG-20261023-79); then reconcile once more.
			rec := with("action", "recover")
			rec["idempotency_key"] = key("worker-recover:" + bucket)
			if _, werr := r.call(ctx, "integration_worker_recover", rec); werr != nil {
				// Surface the worker's own reason instead of a bare HOLD.
				if live, e := r.call(ctx, "integration_worker_status", with("action", "status")); e == nil {
					if why := str(live, "runtime", "worker", "result", "output"); strings.Contains(why, "held or failed") {
						return out, errors.New(why + "; release the claim with integration_worker_abort, cancel this item and ship a new id")
					}
				}
				return out, err
			}
			if claim, err = r.call(ctx, "integration_recover", with("idempotency_key", key("recover2:"+bucket))); err != nil {
				return out, err
			}
		}
		if str(claim, "state") != "RELEASED" {
			return again("WORKER_RECONCILING", "claim "+str(claim, "state"))
		}
	}

	// 5. Fast-forward the working checkout; a repeat after success is a no-op.
	pub, err := r.call(ctx, "integration_publish_main", with("idempotency_key", key("publish")))
	if err != nil {
		return out, err
	}
	out.Stage, out.Done, out.Detail = "PUBLISHED", true, str(pub, "state")
	out.NextAction = "integration complete; prepare the release separately"
	// GitVerse main stayed behind until repointed by hand; the mirror job only
	// fast-forwards and its failure never undoes the integration.
	if in.TargetBranch == "main" {
		for _, site := range []string{"gitverse", "github", "sourcecraft"} {
			k := key("mirror")
			if site != "gitverse" {
				k = key("mirror:" + site)
			}
			if job, err := r.call(ctx, "forge_ci", map[string]any{"provider": site, "mode": "mirror", "commit": in.Commit, "idempotency_key": k}); err == nil {
				out.Detail += "; " + site + " main mirror job " + str(job, "id")
			} else {
				out.Detail += "; " + site + " main mirror not started: " + err.Error()
			}
		}
	}
	return out, nil
}

// forgeObserve runs one forge_ci job and decodes its JSON reply.
func (r *toolRegistry) forgeObserve(ctx context.Context, provider, mode, commit, key string) (map[string]any, error) {
	job, err := r.call(ctx, "forge_ci", map[string]any{"provider": provider, "mode": mode, "commit": commit, "idempotency_key": key})
	if err != nil {
		return nil, err
	}
	id := str(job, "id")
	if id == "" {
		return nil, errors.New("forge_ci: no job id")
	}
	if _, err := r.call(ctx, "job_wait", map[string]any{"job_id": id, "timeout_seconds": 40}); err != nil {
		return nil, err
	}
	text, err := r.call(ctx, "job_output", map[string]any{"job_id": id})
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(str(text, "text"))
	if body == "" {
		body = strings.TrimSpace(str(text, "stdout"))
	}
	if i := strings.LastIndex(body, "\n{"); i >= 0 {
		body = body[i+1:]
	}
	obs := map[string]any{}
	if json.Unmarshal([]byte(body), &obs) != nil {
		return nil, fmt.Errorf("forge_ci %s %s: no result yet", provider, mode)
	}
	return obs, nil
}

// shipCI gates sealing on GitVerse CI for the exact commit. An empty stage
// means CI passed; otherwise ship reports the stage and stops this step.
// shipGitHubCI makes GitHub a full CI site: MCPshka pushes the snapshot,
// opens the pull request its workflows need and waits for every required
// workflow before root seals the check runs (owner 03.11.2026).
func (r *toolRegistry) shipGitHubCI(ctx context.Context, commit string, key func(string) string, bucket string) (stage, detail, next string) {
	again := "call integration_ship again with the same arguments in ~60 s"
	st, err := r.forgeObserve(ctx, "github", "status", commit, key("gh-status:"+bucket))
	if err != nil {
		return "CI_OBSERVING", "GitHub CI status unavailable: " + err.Error(), again
	}
	switch {
	case str(st, "state") == "observed_pass":
		return "", "", ""
	case str(st, "state") == "observed_fail":
		return "CI_FAILED", "GitHub checks failed for this commit", "fix the failure, commit, then integration_ship with the new commit"
	case str(st, "code") == "no_run_for_commit":
		for _, mode := range []string{"publish", "pr"} {
			if _, err := r.forgeObserve(ctx, "github", mode, commit, key("gh-"+mode)); err != nil {
				return "CI_PUBLISHING", "GitHub " + mode + " failed: " + err.Error(), again
			}
		}
		return "CI_PUBLISHED", "MCPshka published the snapshot to GitHub and opened its pull request into main", again
	default:
		return "CI_RUNNING", "GitHub CI is running for this commit", again
	}
}

func (r *toolRegistry) shipCI(ctx context.Context, commit string, key func(string) string, bucket string) (stage, detail, next string) {
	again := "call integration_ship again with the same arguments in ~60 s"
	st, err := r.forgeObserve(ctx, "gitverse", "status", commit, key("ci-status:"+bucket))
	if err != nil {
		return "CI_OBSERVING", "GitVerse CI status unavailable: " + err.Error(), again
	}
	runs, _ := st["runs"].([]any)
	failure, _ := st["failure"].(map[string]any)
	switch {
	case str(st, "state") == "observed_pass":
		return "", "", ""
	case failure != nil || str(st, "state") == "observed_fail":
		d := "GitVerse CI failed for this commit"
		if jobs, ok := failure["jobs"].([]any); ok {
			for _, j := range jobs {
				jm, _ := j.(map[string]any)
				if ex, ok := jm["excerpt"].([]any); ok && len(ex) > 0 {
					d += ": " + fmt.Sprint(ex[0])
					break
				}
			}
		}
		return "CI_FAILED", d, "fix the failure, commit, then integration_ship with the new commit (do not rerun the same commit)"
	case len(runs) == 0:
		if _, err := r.call(ctx, "forge_ci", map[string]any{"provider": "gitverse", "mode": "publish", "commit": commit, "idempotency_key": key("ci-publish:gitverse")}); err != nil {
			return "CI_PUBLISHING", "GitVerse publish failed: " + err.Error(), again
		}
		fan := []string{"gitverse"}
		for _, site := range []string{"moshub", "github"} {
			if _, err := r.call(ctx, "forge_ci", map[string]any{"provider": site, "mode": "publish", "commit": commit, "idempotency_key": key("ci-publish:" + site)}); err == nil {
				fan = append(fan, site)
			}
		}
		return "CI_PUBLISHED", "MCPshka published the snapshot for CI: " + strings.Join(fan, ", "), again
	default:
		return "CI_RUNNING", "GitVerse CI is running for this commit", again
	}
}
