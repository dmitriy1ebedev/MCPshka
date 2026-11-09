package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/agents"
	"mcpshka/internal/authn"
	"mcpshka/internal/issues"
	"mcpshka/internal/jobs"
	"mcpshka/internal/knowledge"
	"mcpshka/internal/knowledgeops"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/searchindex"
)

// «Проблемы»: the registry of MCP-NNN cards lives in MCPshka, not in a
// markdown file outside Git. AI clients file cards with issue_create, mark
// fixes with issue_update and close only through issue_accept with evidence
// MCPshka verifies itself. Experience is reused: creating a card shows similar
// cards and knowledge hits, dispatching puts them into the agent's task and
// acceptance writes the lesson back into the knowledge base.

var (
	issueStatePath = "/var/lib/mcpshka/issues/issues.json"
	issueOwnerPath = "/var/lib/mcpshka/issues/owners"
	issueOnce      sync.Once
	issueDB        *issues.Store
	issueManager   *jobs.Manager
)

func issueStore() *issues.Store {
	issueOnce.Do(func() { issueDB = issues.NewStore(issueStatePath) })
	return issueDB
}

func issueActor(ctx context.Context) string {
	if id, ok := authn.IdentityFromContext(ctx); ok && id.ID != "" {
		rememberIssueOwner(id.ID)
		return id.ID
	}
	return "mcp"
}

// rememberIssueOwner keeps the last authenticated identities (ids, not
// credentials) so the owner page can find the owner's open Face ID window.
func rememberIssueOwner(owner string) {
	if owner == "" || owner == "local-stdio" || len(owner) > 128 || strings.ContainsAny(owner, "\n\r") {
		return
	}
	known := issueOwners()
	list := []string{owner}
	for _, o := range known {
		if o != owner && len(list) < 4 {
			list = append(list, o)
		}
	}
	if len(known) > 0 && known[0] == owner {
		return
	}
	_ = os.MkdirAll(filepath.Dir(issueOwnerPath), 0700)
	_ = os.WriteFile(issueOwnerPath, []byte(strings.Join(list, "\n")), 0600)
}

func issueOwners() []string {
	raw, err := os.ReadFile(issueOwnerPath)
	if err != nil {
		return nil
	}
	return strings.Fields(string(raw))
}

// verifyIssueEvidence proves acceptance: a successful MCPshka job, or the
// running release that carries the fix. "owner" is valid only from the page.
func verifyIssueEvidence(i issues.Issue, evidence string, fromOwnerPage bool) error {
	kind, id, _ := strings.Cut(evidence, ":")
	switch kind {
	case "job":
		if issueManager == nil {
			return errors.New("jobs unavailable")
		}
		j, err := issueManager.Get(id)
		if err != nil {
			return errors.New("job " + id + " not found")
		}
		if j.State != jobs.Done || j.ExitCode == nil || *j.ExitCode != 0 {
			return errors.New("job " + id + " is " + string(j.State) + ", not a passing run")
		}
		return nil
	case "release":
		if id != Version {
			return fmt.Errorf("release %s is not the running MCPshka %s", id, Version)
		}
		if i.Release != "" && !issues.VersionLE(i.Release, id) {
			return fmt.Errorf("card names release %s, newer than the running %s", i.Release, id)
		}
		return nil
	case "owner":
		if fromOwnerPage {
			return nil
		}
		return errors.New("owner acceptance is given on the «Проблемы» page")
	default:
		return errors.New("evidence must be job:<id>, release:<version> or owner acceptance on the page")
	}
}

// issueLesson writes what was learnt into the knowledge base (best effort).
func issueLesson(i issues.Issue) string {
	if issueManager == nil {
		return ""
	}
	id := "lesson-" + strings.ToLower(i.ID)
	body := i.Body
	if len(body) > 6000 {
		body = body[:6000] + "…"
	}
	rec := knowledge.Record{ID: id, Kind: "lesson", Source: "issues/" + i.ID, Scope: "mcpshka", Provenance: "issue_accept " + i.Acceptance.Evidence, Confidence: "verified", Freshness: "current", Timestamp: time.Now().UTC(),
		EvidenceRefs: []string{i.Acceptance.Evidence},
		Fields: map[string]knowledge.Field{
			"title":   {Value: i.ID + " · " + i.Title, Export: true},
			"problem": {Value: body, Export: true},
			"fix":     {Value: strings.TrimSpace("commit " + i.Commit + " release " + i.Release + " " + i.Acceptance.Note), Export: true},
		}}
	if _, err := knowledgeops.Write(issueManager, KnowledgeWriteInput{Action: "add", Record: &rec, IdempotencyKey: id}); err != nil {
		return ""
	}
	_, _, _ = knowledgeops.Reindex(context.Background(), issueManager, KnowledgeSearchInput{MaxBytes: 32768})
	return id
}

// issueExperience returns knowledge hits on the card's main words.
func issueExperience(ctx context.Context, text string) []string {
	if issueManager == nil {
		return nil
	}
	words := strings.Fields(text)
	if len(words) > 3 {
		words = words[:3]
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hits, err := knowledgeops.Search(c, issueManager, KnowledgeSearchInput{Query: searchindex.Query{Text: strings.Join(words, " "), Limit: 5}, MaxBytes: 8192})
	if err != nil {
		return nil
	}
	var out []string
	for _, h := range hits {
		t := h.Record.Text
		if r := []rune(t); len(r) > 200 {
			t = string(r[:200]) + "…"
		}
		out = append(out, h.Record.ID+": "+t)
	}
	return out
}

func issuePrompt(i issues.Issue, related []issues.Summary, experience []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Задача: исправить проблему MCPshka %s (%s) — %s.\n\n", i.ID, i.Priority, i.Title)
	b.WriteString("Порядок: mcpshka_guide topic=rules; knowledge_search по теме; воспроизвести; исправить с регрессионным тестом; project_test; project_commit. Затем issue_update id=" + i.ID + " status=fixed commit=<sha> (release — если выпущено). Карточку не закрывай: закрытие — только приёмкой (issue_accept) с доказательством.\n\n")
	b.WriteString("## Карточка\n" + i.Body + "\n")
	if len(related) > 0 {
		b.WriteString("\n## Похожие карточки (проверь, не та же ли причина)\n")
		for _, r := range related {
			fmt.Fprintf(&b, "- %s [%s] %s\n", r.ID, r.Status, r.Title)
		}
	}
	if len(experience) > 0 {
		b.WriteString("\n## Опыт из базы знаний\n")
		for _, e := range experience {
			b.WriteString("- " + e + "\n")
		}
	}
	out := b.String()
	if len(out) > 60<<10 {
		out = out[:60<<10]
	}
	return out
}

func relatedIssues(i issues.Issue) []issues.Summary {
	similar, _ := issueStore().Similar(i.Title, 6)
	var out []issues.Summary
	for _, s := range similar {
		if s.ID != i.ID && len(out) < 5 {
			out = append(out, s)
		}
	}
	return out
}

// dispatchIssue starts agent_task with the card as the task inside an
// active owner Face ID window and links the task to the card.
func dispatchIssue(ctx context.Context, session, owner, id, agent, path, actor string) (issues.Issue, string, error) {
	if agent != agents.Codex && agent != agents.Claude {
		return issues.Issue{}, "", errors.New("agent must be codex or claude")
	}
	i, err := issueStore().Get(id)
	if err != nil {
		return issues.Issue{}, "", err
	}
	if i.Status == issues.Closed || i.Status == issues.Rejected {
		return issues.Issue{}, "", errors.New(i.ID + " is " + i.Status + "; reopen it first")
	}
	if path == "" {
		path = "/root/repos/mcpshka"
	}
	prompt := issuePrompt(i, relatedIssues(i), issueExperience(ctx, i.Title))
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return issues.Issue{}, "", err
	}
	task := hex.EncodeToString(raw)
	if err := os.MkdirAll(agents.TaskDir, 0750); err != nil {
		return issues.Issue{}, "", err
	}
	if err := os.WriteFile(filepath.Join(agents.TaskDir, task+".prompt"), []byte(prompt), 0640); err != nil {
		return issues.Issue{}, "", err
	}
	if _, err := runAdminSession[map[string]any](ctx, "agent-task", session, owner, task, agent, filepath.Clean(path)); err != nil {
		return issues.Issue{}, "", err
	}
	empty := ""
	updated, err := issueStore().Update(i.ID, issues.Patch{Status: issues.InProgress, AgentTask: task, Dispatch: &empty, Note: "agent " + agent + " in " + path}, actor)
	return updated, task, err
}

// ownerWindow finds an active owner Face ID window for the page.
func ownerWindow(ctx context.Context) (string, string, error) {
	for _, owner := range issueOwners() {
		view, err := runAdminSession[rootbroker.AdminSessionView](ctx, "status", "", owner)
		if err == nil && view.State == "active" && view.ID != "" {
			return view.ID, owner, nil
		}
	}
	return "", "", errors.New("нет открытого Face ID-окна владельца: откройте его в чате (admin_session_prepare → begin), и задача запустится")
}

type IssueListInput struct {
	Status   string `json:"status,omitempty" jsonschema:"open, in_progress, fixed, closed, rejected or active (open+in_progress+fixed); empty = all."`
	Priority string `json:"priority,omitempty" jsonschema:"P0..P3."`
	Project  string `json:"project,omitempty" jsonschema:"Project name for PRJ cards."`
	Text     string `json:"text,omitempty" jsonschema:"Words that must all occur (id, title, body)."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Max cards (default 500)."`
}

type IssueListResult struct {
	Issues []issues.Summary `json:"issues"`
	Counts issues.Counts    `json:"counts"`
}

type IssueIDInput struct {
	ID string `json:"id" jsonschema:"Card id, e.g. MCP-125."`
}

type IssueCreateInput struct {
	Title          string `json:"title" jsonschema:"One line: what is wrong."`
	Priority       string `json:"priority" jsonschema:"P0 (blocks work or safety), P1, P2, P3."`
	Body           string `json:"body" jsonschema:"Markdown: facts with ids, reproduction, expected fix, acceptance."`
	Category       string `json:"category,omitempty" jsonschema:"Area, e.g. Executor, Leases, Release."`
	Project        string `json:"project,omitempty" jsonschema:"Project when the card is about another repository."`
	Source         string `json:"source,omitempty" jsonschema:"Where it was seen: chat, job id, report file."`
	Force          bool   `json:"force,omitempty" jsonschema:"Create even if similar cards exist (after checking them)."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type IssueCreateResult struct {
	Issue      *issues.Issue    `json:"issue,omitempty"`
	Similar    []issues.Summary `json:"similar,omitempty"`
	Experience []string         `json:"experience,omitempty"`
	Next       string           `json:"next"`
}

type IssueUpdateInput struct {
	ID             string `json:"id" jsonschema:"Card id."`
	Status         string `json:"status,omitempty" jsonschema:"open, in_progress, fixed (needs commit) or rejected (needs note). Closing is issue_accept."`
	Priority       string `json:"priority,omitempty" jsonschema:"P0..P3."`
	Commit         string `json:"commit,omitempty" jsonschema:"Fixing commit id."`
	Release        string `json:"release,omitempty" jsonschema:"MCPshka version that ships the fix, e.g. 0.7.0."`
	Note           string `json:"note,omitempty" jsonschema:"Short reason for the change."`
	Append         string `json:"append,omitempty" jsonschema:"New findings appended to the card body."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type IssueAcceptInput struct {
	ID             string `json:"id" jsonschema:"Fixed card id."`
	Evidence       string `json:"evidence" jsonschema:"job:<id> of a passing MCPshka test/check that proves the fix, or release:<running version> that ships it."`
	Note           string `json:"note,omitempty" jsonschema:"What was checked."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type IssueImportInput struct {
	Path           string `json:"path" jsonschema:"Markdown registry, e.g. /root/repos/mcpshka/docs/ISSUE_REGISTRY_2026-11-01_r20.md. Existing ids are kept."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type IssueDispatchInput struct {
	SessionID      string `json:"admin_session_id" jsonschema:"Active Face ID window."`
	ID             string `json:"id" jsonschema:"Card id."`
	Agent          string `json:"agent" jsonschema:"codex or claude."`
	Path           string `json:"path,omitempty" jsonschema:"Repository (default /root/repos/mcpshka)."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

func registerIssueTools(r *toolRegistry, manager *jobs.Manager) {
	issueManager = manager
	closed := false
	addTool(r, &mcp.Tool{Name: "issue_list", Description: "Problem registry «Проблемы» (MCP-NNN cards): filter by status (active = open+in_progress+fixed), priority, project, words; most urgent first, with counts. Check it before reporting a new problem.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in IssueListInput) (*mcp.CallToolResult, IssueListResult, error) {
		list, counts, err := issueStore().List(issues.Filter{Status: in.Status, Priority: in.Priority, Project: in.Project, Text: in.Text, Limit: in.Limit})
		return nil, IssueListResult{Issues: list, Counts: counts}, err
	})
	addTool(r, &mcp.Tool{Name: "issue_get", Description: "One problem card with body, commit, release, agent task, acceptance and history.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in IssueIDInput) (*mcp.CallToolResult, issues.Issue, error) {
		i, err := issueStore().Get(in.ID)
		return nil, i, err
	})
	addTool(r, &mcp.Tool{Name: "issue_create", Description: "File a new MCPshka problem card (next MCP-NNN) instead of editing a registry file. First returns similar cards and knowledge-base experience; if they already cover it, add findings with issue_update append instead, else repeat with force=true.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in IssueCreateInput) (*mcp.CallToolResult, IssueCreateResult, error) {
		actor := issueActor(ctx)
		similar, err := issueStore().Similar(in.Title, 5)
		if err != nil {
			return nil, IssueCreateResult{}, err
		}
		experience := issueExperience(ctx, in.Title)
		if len(similar) > 0 && !in.Force {
			return nil, IssueCreateResult{Similar: similar, Experience: experience, Next: "check the similar cards (issue_get); same cause → issue_update append; new problem → repeat with force=true"}, nil
		}
		i, err := issueStore().Create(issues.NewIssue{Title: in.Title, Priority: in.Priority, Body: in.Body, Category: in.Category, Project: in.Project, Source: in.Source}, actor)
		if err != nil {
			return nil, IssueCreateResult{}, err
		}
		return nil, IssueCreateResult{Issue: &i, Similar: similar, Experience: experience, Next: "fix it, then issue_update status=fixed commit=<sha>"}, nil
	})
	addTool(r, &mcp.Tool{Name: "issue_update", Description: "Change a problem card: status open/in_progress/fixed (with commit)/rejected (with note), priority, commit, release, findings (append). It never closes a card: closing is issue_accept with verified evidence.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in IssueUpdateInput) (*mcp.CallToolResult, issues.Issue, error) {
		i, err := issueStore().Update(in.ID, issues.Patch{Status: in.Status, Priority: in.Priority, Commit: in.Commit, Release: in.Release, Note: in.Note, Append: in.Append}, issueActor(ctx))
		return nil, i, err
	})
	addTool(r, &mcp.Tool{Name: "issue_accept", Description: "Close a fixed problem card by acceptance: evidence job:<id> (MCPshka verifies the job passed) or release:<version> (must be the running MCPshka). The lesson is written to the knowledge base for next time.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in IssueAcceptInput) (*mcp.CallToolResult, issues.Issue, error) {
		i, err := issueStore().Accept(in.ID, in.Evidence, in.Note, issueActor(ctx), func(i issues.Issue, ev string) error { return verifyIssueEvidence(i, ev, false) })
		if err == nil {
			if lesson := issueLesson(i); lesson != "" && issueStore().SetLesson(i.ID, lesson) == nil {
				i.Lesson = lesson
			}
		}
		return nil, i, err
	})
	addTool(r, &mcp.Tool{Name: "issue_import", Description: "Import cards from a markdown issue registry (### MCP-NNN · … headings) into «Проблемы». Existing ids are never overwritten, so it is safe to repeat.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, IdempotentHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in IssueImportInput) (*mcp.CallToolResult, issues.ImportResult, error) {
		path, err := manager.Policy().ResolveExisting(in.Path)
		if err != nil || !strings.HasSuffix(path, ".md") {
			return nil, issues.ImportResult{}, errors.New("path must be a .md file inside an allowed project root")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, issues.ImportResult{}, err
		}
		if len(raw) > 4<<20 {
			return nil, issues.ImportResult{}, errors.New("registry exceeds 4 MiB")
		}
		out, err := issueStore().Import(string(raw), filepath.Base(path), issueActor(ctx))
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "issue_dispatch", Description: "Hand a problem card to Codex or Claude Code (agent_task) with the card, similar cards and knowledge-base experience as the task; the card goes in_progress with the task id. Only when the owner asked for an agent. Needs the active Face ID window.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in IssueDispatchInput) (*mcp.CallToolResult, map[string]any, error) {
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, nil, err
		}
		rememberIssueOwner(owner)
		out, err := runIdempotent(r.store, in.IdempotencyKey, "issue_dispatch", in, func() (map[string]any, error) {
			i, task, err := dispatchIssue(ctx, in.SessionID, owner, in.ID, in.Agent, in.Path, owner)
			if err != nil {
				return nil, err
			}
			return map[string]any{"issue": i.Summary(), "agent_task": task, "next": "agent_task_status id=" + task}, nil
		})
		return nil, out, err
	})
}
