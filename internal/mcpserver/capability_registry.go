package mcpserver

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpshka/internal/readiness"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/agentguide"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/catalogdigest"
	"mcpshka/internal/codemode"
	"mcpshka/internal/toolstats"
)

const capabilityInstructions = agentguide.DevelopmentInstructions + "\nAI agents: read mcpshka_guide topic=rules once per session (Russian operating rules: do not stop for progress reports, take verdicts from phase_gate/host_triage, retry lost replies with the same idempotency_key, wait for tests with job_wait). Start with capabilities_bootstrap for a compact authorized server catalog, then tool_resolve(goal) for exact schemas. These tools do not execute a plan. Server registration does not prove client exposure, provider authentication or approval; ready/backend_healthy come from observed health and self-tests (capability_selftest, capability_preflight before a roadmap step). If a needed tool is missing from this client's tools/list (stale or truncated snapshot, CLIENT_SCHEMA_STALE), call it through tool_invoke(name, arguments) with the schema from tool_resolve; if tool_invoke is missing too, call exec_start command=mcpshka args=[\"tool-invoke\",\"<name>\",\"<arguments JSON>\"] and read the result with job_output (also args [\"guide\",\"rules\"] and [\"resolve\",\"<goal>\"]); refreshing the connector is optional."

type CapabilityBootstrap struct {
	CatalogSHA256       string             `json:"catalog_sha256"`
	DeniedCount         int                `json:"denied_count"`
	Denied              []CapabilityDenied `json:"denied,omitempty"`
	DeniedInventoryTool string             `json:"denied_inventory_tool,omitempty"`
	ServerVersion       string             `json:"server_version"`
	BuildSHA256         string             `json:"build_sha256"`
	Revision            string             `json:"revision"`
	RegisteredCount     int                `json:"registered_count"`
	AuthorizedCount     int                `json:"authorized_count"`
	Categories          map[string]int     `json:"categories"`
	ClientExposed       string             `json:"client_exposed"`
	BackendHealthy      string             `json:"backend_healthy"`
	// Readiness counts authorized capabilities per readiness state from
	// existing evidence; capability_selftest refreshes it.
	Readiness             map[string]int `json:"readiness,omitempty"`
	ProviderAuthenticated string         `json:"provider_authenticated"`
	Instructions          string         `json:"instructions"`
	CapturedAt            string         `json:"captured_at"`
	// ClientSnapshot names tools the calling client's own last tools/list lacks.
	ClientSnapshot string `json:"client_snapshot,omitempty"`
}

type ToolResolveInput struct {
	CatalogSHA256    string            `json:"catalog_sha256,omitempty"`
	CatalogDelta     bool              `json:"catalog_delta,omitempty" jsonschema:"Return bounded authorized capability metadata; goal=catalog. known_tools maps IDs to tool_hash; catalog_sha256 pins continuation."`
	KnownTools       map[string]string `json:"known_tools,omitempty"`
	Cursor           int               `json:"cursor,omitempty"`
	Limit            int               `json:"limit,omitempty"`
	Goal             string            `json:"goal" jsonschema:"Tool name or short RU/EN goal; 1..256 UTF-8 bytes. Recommendations only, never execution."`
	ExpectedRevision string            `json:"expected_revision,omitempty" jsonschema:"Optional SHA-256 from capabilities_bootstrap. A mismatch requires client schema refresh."`
	Compact          bool              `json:"compact,omitempty" jsonschema:"true: only name, effect, input schema, mutation contract and a one-sentence description (no output schema) — for clients that must save tokens."`
	Format           string            `json:"format,omitempty" jsonschema:"ts: each candidate carries a TypeScript declaration of its arguments (field ts) instead of JSON Schemas — about a third fewer tokens, enough to write the call."`
}

type CapabilityCandidate struct {
	Name                  string            `json:"name"`
	Description           string            `json:"description,omitempty"`
	InputSchema           any               `json:"input_schema,omitempty"`
	TS                    string            `json:"ts,omitempty"`
	OutputSchema          any               `json:"output_schema,omitempty"`
	Confidence            string            `json:"confidence"`
	Why                   string            `json:"why,omitempty"`
	Effect                string            `json:"effect"`
	RequiredPermission    string            `json:"required_permission"`
	PermissionGranted     bool              `json:"permission_granted"`
	ServerCapability      string            `json:"server_capability,omitempty"`
	ClientExposed         string            `json:"client_exposed,omitempty"`
	ProviderAuthenticated string            `json:"provider_authenticated,omitempty"`
	BackendHealthy        string            `json:"backend_healthy,omitempty"`
	Ready                 string            `json:"ready,omitempty"`
	Constraints           string            `json:"constraints,omitempty"`
	Mutation              *mutationContract `json:"mutation,omitempty"`
	FailureHistory        string            `json:"failure_history,omitempty"` // failed in half of 20+ calls: a fact for the planner, never a ban
}

// toolHistory is the lifetime calls/errors of a tool (swapped in tests).
var toolHistory = toolstats.Default.History

type ToolResolveResult struct {
	Catalog            *catalogdigest.Delta  `json:"catalog,omitempty"`
	Denied             []CapabilityDenied    `json:"denied,omitempty"`
	Revision           string                `json:"revision"`
	Code               string                `json:"code"`
	Candidates         []CapabilityCandidate `json:"candidates"`
	EstimatedToolCalls int                   `json:"estimated_tool_calls"`
	Instructions       string                `json:"instructions,omitempty"`
	// CallVia tells a client with a stale tools/list how to reach a candidate.
	CallVia string `json:"call_via,omitempty"`
}

// Match the pinned SDK's generic schema inference without changing its nil-output handling.
func capabilitySchema[T any](provided any, input bool) any {
	if provided != nil {
		return provided
	}
	t := reflect.TypeFor[T]()
	if t == reflect.TypeFor[any]() {
		if input {
			return &jsonschema.Schema{Type: "object"}
		}
		return nil
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	s, err := jsonschema.ForType(t, &jsonschema.ForOptions{TypeSchemas: rawJSONSchemas})
	if err != nil {
		panic(fmt.Errorf("capability schema %v: %w", t, err))
	}
	return s
}

func captureCapability[In, Out any](r *toolRegistry, t *mcp.Tool) {
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	captureCapabilityLocked[In, Out](r, t)
	if r.catalogRevision != "" {
		r.refreshCatalogRevisionLocked()
	}
}

func captureCapabilityLocked[In, Out any](r *toolRegistry, t *mcp.Tool) {
	if r.catalog == nil {
		r.catalog = map[string]*mcp.Tool{}
	}
	tt := *t
	tt.InputSchema = capabilitySchema[In](t.InputSchema, true)
	tt.OutputSchema = capabilitySchema[Out](t.OutputSchema, false)
	r.catalog[t.Name] = &tt
}

func capabilityHash(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Errorf("capability metadata: %w", err))
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var capabilityBuild = sync.OnceValues(func() (string, error) {
	// /proc/self/exe pins this running image even while the installed pathname changes.
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return "", err
	}
	defer f.Close()
	const max = 128 << 20
	h := sha256.New()
	n, err := io.CopyBuffer(h, io.LimitReader(f, max+1), make([]byte, 64<<10))
	if err != nil {
		return "", err
	}
	if n > max {
		return "", errors.New("running image exceeds capability identity budget")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
})

func (r *toolRegistry) capabilityRevision(ctx context.Context) (string, string, error) {
	return r.capabilityRevisionFor(ctx, r.snapshotRegistry().revision)
}

func (r *toolRegistry) capabilityRevisionFor(ctx context.Context, catalogRevision string) (string, string, error) {
	build, err := capabilityBuild()
	if err != nil {
		return "", "", err
	}
	role := "trusted_in_process"
	var scopes []string
	if id, ok := authn.IdentityFromContext(ctx); ok {
		role = strings.ToLower(strings.TrimSpace(id.Role))
		if role == "" {
			role = "operator"
		}
		scopes = slices.Clone(id.Scopes)
		slices.Sort(scopes)
		scopes = slices.Compact(scopes)
	}
	return capabilityHash(struct {
		Catalog, Policy, Build, Version, Role string
		Scopes                                []string
		Broker                                bool
		UID                                   int
	}{catalogRevision, r.policyRevision, build, Version, role, scopes, brokerclient.Enabled(), os.Geteuid()}), build, nil
}

func (r *toolRegistry) capabilityAvailable(ctx context.Context, t *mcp.Tool) bool {
	return r.capabilityDenial(ctx, t) == nil
}

func (r *toolRegistry) capabilityNames() []string {
	return r.snapshotRegistry().names()
}

func registerCapabilityTools(r *toolRegistry, policy any) {
	r.policyRevision = capabilityHash(policy)
	addTool(r, &mcp.Tool{Name: "capabilities_bootstrap", Description: "Compact authorized MCPshka server capability revision and categories. Does not prove client exposure or backend readiness. Start discovery here.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, _ EmptyInput) (*mcp.CallToolResult, CapabilityBootstrap, error) {
		view := r.snapshotRegistry()
		revision, build, err := r.capabilityRevisionFor(ctx, view.revision)
		if err != nil {
			return nil, CapabilityBootstrap{}, err
		}
		out := CapabilityBootstrap{ServerVersion: Version, BuildSHA256: build, Revision: revision, RegisteredCount: len(view.catalog), Categories: map[string]int{}, ClientExposed: "unknown", BackendHealthy: "unknown", ProviderAuthenticated: "unknown", Instructions: capabilityInstructions, CapturedAt: time.Now().UTC().Format(time.RFC3339)}
		out.CatalogSHA256 = catalogdigest.Hash(view.catalog)
		out.Readiness = map[string]int{}
		for _, t := range view.catalog {
			if r.capabilityAvailable(ctx, t) {
				out.AuthorizedCount++
				category, _, _ := strings.Cut(t.Name, "_")
				out.Categories[category]++
				out.Readiness[r.cachedReadiness(t.Name).State]++
			}
		}
		inventory, err := r.deniedInventorySnapshot(ctx, CapabilityInventoryInput{Limit: 4}, view)
		if err != nil {
			return nil, out, err
		}
		out.DeniedCount, out.Denied = inventory.DeniedCount, inventory.Denied
		if out.DeniedCount > 0 {
			out.DeniedInventoryTool = "capability_inventory"
		}
		out.BackendHealthy = bootstrapBackendHealthy(out.Readiness)
		if r.clients != nil && req != nil {
			out.ClientSnapshot = r.clients.hint(req.Session, view.exposedNames(), view.schemas())
		}
		return nil, out, nil
	})
	addTool(r, &mcp.Tool{Name: "tool_resolve", Description: "Recommend up to three authorized existing native MCPshka tools for a short RU/EN goal; return exact schemas and constraints without executing actions. Optional expected_revision detects stale clients.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in ToolResolveInput) (*mcp.CallToolResult, ToolResolveResult, error) {
		if in.CatalogDelta {
			view := r.snapshotRegistry()
			catalog := map[string]*mcp.Tool{}
			aliases := map[string]string{}
			for name, tool := range view.catalog {
				if r.capabilityAvailable(ctx, tool) {
					catalog[name] = tool
					aliases[name] = capabilityAliases[name] + " " + toolAliasesRU[name]
				}
			}
			if in.Limit == 0 {
				in.Limit = 16
			}
			delta, err := catalogdigest.CatalogDelta(catalog, aliases, in.KnownTools, in.Cursor, in.Limit, time.Now(), in.CatalogSHA256)
			return nil, ToolResolveResult{Code: "CATALOG_DELTA", Catalog: &delta}, err
		}
		out, err := r.resolveCapabilities(ctx, in)
		if err == nil {
			names := []string{}
			for _, c := range out.Candidates {
				names = append(names, c.Name)
			}
			toolstats.Default.Resolution(names, time.Now())
		}
		return nil, out, err
	})
	registerCapabilityInventory(r)
	registerCapabilityReadiness(r)
	registerHostDiagnose(r)
	registerApprovedTask(r)
	registerAcceptance(r)
	registerMediaStream(r)
	registerWebOSDeploy(r)
	registerWebOSTest(r)
	registerHAConfig(r)
	registerToolForge(r, defaultAuditPath())
	registerAdminCoverage(r)
	registerToolInvoke(r)
	registerCodeRun(r)
	registerGatewayTools(r)
	registerIntegrationShip(r)
	r.catalogMu.Lock()
	r.refreshCatalogRevisionLocked()
	r.catalogMu.Unlock()
}

var capabilityAliases = map[string]string{

	"executor_admin_stale_preview":   "executor stale orphan abandoned permit preview старые брошенные permit предпросмотр",
	"executor_admin_stale_reconcile": "executor stale orphan abandoned permit reconcile закрыть брошенные permit сверка",

	"self_heal_status":       "self healing repair status самолечение самовосстановление контейнеров история ремонтов лимиты",
	"fs_find":                "find files search files найти файл поиск файлов",
	"git_status":             "git status состояние гит",
	"project_context":        "project context контекст проекта",
	"phase_gate":             "phase gate verdict гейт фазы готовность закрыть этап roadmap",
	"mcpshka_guide":          "guide help справка правила инструкция как работать индекс инструментов",
	"providers_status":       "providers sites ci площадки квоты github gitverse moshub gigaide vps",
	"tool_usage":             "tool usage telemetry calls latency p95 статистика вызовов инструментов задержки",
	"integration_ship":       "ship integration conveyor test then publish main влить в main конвейер вливания по шагам",
	"tool_invoke":            "invoke call tool by name missing tool not in tools list chatgpt вызвать инструмент по имени нет в списке",
	"forge_ci":               "test on gitverse moshub snapshot publish ci status прогнать тесты на другой площадке без github",
	"roadmap_next":           "roadmap next следующий пункт фаза этап делай пункты work order",
	"project_release":        "release install deploy any project lane recipe выпустить установить проект релиз",
	"project_release_status": "project release progress result статус выпуска проекта",
	"roadmap_close":          "roadmap close закрыть пункт отметить выполненным done item",
	"mission_status":         "mission progress phase heartbeat blockers independent work status наблюдаемость блокировок прогресс миссии",
	"agent_task":             "delegate agent codex claude поручить задачу другому агенту",
	"agent_task_cancel":      "cancel stop agent task отменить остановить задачу агента",
	"cloud_agent_task":       "launch cloud codex immutable snapshot задача облачного агента",
	"cloud_agent_poll":       "poll cloud task provider status опрос облачного агента",
	"project_repo_preview":   "create move adopt project repository /root/repos chown root-owned создать перенести проект в repos отдать права",
	"project_repo_adopt":     "create move adopt project repository /root/repos chown root-owned создать перенести проект в repos отдать права",
	"diag_release_apply":     "install update DIAG release diag diagd обновить установить диаг",
	"diag_release_status":    "DIAG release install status статус установки диаг",
	"release_apply":          "install release apply upgrade deploy production autorelease queue установить релиз выкатить в прод обновить mcpshka выпусти сам автовыпуск",
	"release_apply_status":   "release apply install status установлен ли релиз статус установки",
	"project_git_unlock":     "git index.lock stale unlock снять блокировку git",
	"roadmap_run":            "night run autonomous roadmap ночной режим развивай проект до конца",
	"roadmap_run_status":     "night run report journal утренний отчёт ночной прогон",
	"host_triage":            "triage разберись что сломалось проблемы хоста health fix",
	"ha_states":              "home assistant entities сущности умный дом states",
	"ha_service_call":        "home assistant service call вызвать сервис включить выключить reload",
	"project_onboard":        "onboard register project profile подключить проект репозиторий",
	"project_run":            "project task задача проекта",
	"project_test":           "project test run tests тесты проекта",
	"job_wait":               "job wait await completion ожидание задания",
	"job_status":             "job status статус задания",
	"job_output":             "job output вывод задания",
	"state_backup_status":    "backup status состояние резервной копии",
}

func (r *toolRegistry) resolveCapabilities(ctx context.Context, in ToolResolveInput) (ToolResolveResult, error) {
	out := ToolResolveResult{Candidates: []CapabilityCandidate{}}
	if len(in.Goal) > 256 || !utf8.ValidString(in.Goal) {
		return out, errors.New("goal must contain 1..256 valid UTF-8 bytes")
	}
	goal := strings.ToLower(strings.TrimSpace(in.Goal))
	if goal == "" {
		return out, errors.New("goal must contain 1..256 valid UTF-8 bytes")
	}
	if in.Format != "" && in.Format != "ts" {
		return out, errors.New("format must be ts or empty")
	}
	if in.ExpectedRevision != "" {
		if len(in.ExpectedRevision) != 64 {
			return out, errors.New("expected_revision must be a lowercase SHA-256")
		}
		b, err := hex.DecodeString(in.ExpectedRevision)
		if err != nil || len(b) != 32 || strings.ToLower(in.ExpectedRevision) != in.ExpectedRevision {
			return out, errors.New("expected_revision must be a lowercase SHA-256")
		}
	}
	view := r.snapshotRegistry()
	revision, _, err := r.capabilityRevisionFor(ctx, view.revision)
	if err != nil {
		return out, err
	}
	out.Revision = revision
	if in.ExpectedRevision != "" && in.ExpectedRevision != revision {
		out.Code, out.Instructions = "CLIENT_SCHEMA_STALE", capabilityInstructions
		return out, nil
	}
	if t, ok := view.catalog[goal]; ok {
		if denied := r.capabilityDenial(ctx, t); denied != nil {
			out.Code, out.Denied = "CAPABILITY_DENIED", []CapabilityDenied{*denied}
			out.Instructions = denied.NextSafeAction
			return out, nil
		}
	} else if hostEnrollmentGoal(goal) {
		out.Code = "CAPABILITY_MISSING"
		out.Instructions = "Host enrollment is not implemented by a reviewed MCPshka workflow. Record the missing capability with tool_forge action=request; keep the host unchanged."
		return out, nil
	}
	type match struct {
		name  string
		score int
	}
	var matches []match
	preferred, routeInstructions := workflowRouteForGoal(goal)
	// An exact registered tool name must beat semantic intent routing. Otherwise
	// `project_lease_admin_recover` could silently resolve to stale_preview.
	if _, exactName := view.catalog[goal]; exactName {
		preferred = nil
		routeInstructions = ""
	}
	for i, name := range preferred {
		t, exists := view.catalog[name]
		if exists && r.capabilityAvailable(ctx, t) {
			matches = append(matches, match{name: name, score: 900 - i})
		}
	}
	if len(preferred) > 0 && len(matches) == 0 {
		out.Code = "CAPABILITY_MISSING"
		out.Instructions = "The reviewed workflow exists, but its tools are not available to this caller. Inspect capability permissions and prerequisites; do not replace this operation with an unrelated tool. " + routeInstructions
		return out, nil
	}
	if len(matches) == 0 {
		for _, name := range view.names() {
			t := view.catalog[name]
			if !r.capabilityAvailable(ctx, t) {
				continue
			}
			// A superseded duplicate answers only its exact name.
			if _, old := supersededTools[name]; old && goal != name {
				continue
			}
			score := 0
			if goal == name {
				matches = []match{{name, 10000}}
				break
			}
			score = capabilityScore(capabilityWords(goal), capabilityWords(name+" "+strings.ReplaceAll(name, "_", " ")+" "+t.Description+" "+capabilityAliases[name]+" "+toolAliasesRU[name]), capabilityWords(categoryAliases(name)))
			if score > 0 {
				matches = append(matches, match{name, score})
			}
		}
	}
	// Equal scores: a tool with a verified failure history goes after a reliable one; it is never dropped.
	slices.SortStableFunc(matches, func(a, b match) int {
		return cmp.Or(b.score-a.score, toolstats.Rank(toolHistory(a.name))-toolstats.Rank(toolHistory(b.name)))
	})
	if len(matches) > 3 {
		matches = matches[:3]
	}
	for _, m := range matches {
		t := view.catalog[m.name]
		rd := r.cachedReadiness(t.Name)
		c := CapabilityCandidate{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, OutputSchema: t.OutputSchema, Confidence: "lexical", Why: "Matched registered name, description or RU/EN alias; recommendation only.", Effect: "read_only", RequiredPermission: t.Name, PermissionGranted: true, ServerCapability: "registered", ClientExposed: "unknown", ProviderAuthenticated: "unknown", BackendHealthy: rd.BackendHealthy, Ready: rd.State, Constraints: "Native MCPshka entrypoint. Readiness is from existing evidence (" + readinessHint(rd) + "); client exposure is not probed. Original argument, policy, lease, approval and deployment gates still apply."}
		if m.score == 10000 {
			c.Confidence = "exact_name"
		}
		if !view.tools[t.Name] {
			c.Effect = "gated_mutation"
			// Dispatchers registered outside addTool (tool_invoke,
			// integration_ship) carry the contracts of the tools they call.
			if contract, ok := view.contracts[t.Name]; ok {
				c.Mutation = &contract
			}
		}
		c.FailureHistory = toolstats.FailureNote(toolHistory(t.Name))
		if in.Compact {
			c = CapabilityCandidate{FailureHistory: c.FailureHistory, Name: c.Name, Description: firstSentence(c.Description), InputSchema: c.InputSchema, Confidence: c.Confidence, Effect: c.Effect, RequiredPermission: c.RequiredPermission, PermissionGranted: c.PermissionGranted, Mutation: c.Mutation}
		}
		if in.Format == "ts" {
			c.TS, c.InputSchema, c.OutputSchema = codemode.Declaration(c.Name, c.InputSchema), nil, nil
		}
		out.Candidates = append(out.Candidates, c)
	}
	out.Code = "OK"
	if routeInstructions != "" {
		out.Instructions = routeInstructions
	}
	switch {
	case len(out.Candidates) == 0 || (len(matches) > 0 && matches[0].score < 3):
		// Only guide-category words matched, or nothing: no tool does this.
		out.Candidates = []CapabilityCandidate{}
		out.Code, out.Instructions = "CAPABILITY_MISSING", "No tool covers this goal. Compose only tools that cover the task, or record the missing capability with tool_forge action=request and implement it through the native development workflow. Additional agents require the owner\u0027s direct permission; do not present an unrelated tool as the solution."
	case changeGoal(goal) && allReadOnly(out.Candidates):
		out.Code, out.Instructions = "CAPABILITY_PARTIAL", "Only read-only tools match a goal that changes something: they observe, they do not perform the change. Look for a mutating tool or use tool_forge."
	}
	if len(preferred) > 0 && len(matches) < len(preferred) {
		out.Code = "CAPABILITY_PARTIAL"
		out.Instructions = "Required workflow tools are unavailable to this caller; do not dispatch a partial release or lease recovery. " + routeInstructions
	}
	// A single large schema must fall back to standard discovery, never be truncated.
	for len(out.Candidates) > 0 {
		b, err := json.Marshal(out)
		if err != nil {
			return out, err
		}
		if len(b) <= 32<<10 {
			break
		}
		out.Candidates = out.Candidates[:len(out.Candidates)-1]
		out.Code, out.Instructions = "SCHEMA_OUTPUT_LIMIT", "Use standard tools/list with pagination for full schemas."
	}
	if len(out.Candidates) > 0 {
		out.EstimatedToolCalls = 1
		out.CallVia = "If a candidate is missing from your tools/list, call tool_invoke(name, arguments); without tool_invoke, " + toolInvokeCompatHint
	}
	return out, nil
}

// workflowRouteForGoal selects a reviewed task recipe before broad lexical search.
// It recommends existing tools only; lease, CI, approval and deploy gates remain mandatory.
// shortcut: known missing enrollment intent; replace with its reviewed route when implemented.
func hostEnrollmentGoal(goal string) bool {
	vps, remote, host, enroll := false, false, false, false
	for _, word := range capabilityWords(goal) {
		switch word {
		case "vps", "vds":
			vps = true
		case "ssh", "tailscale":
			remote = true
		case "host", "server":
			host = true
		case "enroll", "onboard", "connect", "add", "register", "attach":
			enroll = true
		}
		host = host || strings.HasPrefix(word, "сервер") || strings.HasPrefix(word, "узел")
		enroll = enroll || strings.HasPrefix(word, "подключ") || strings.HasPrefix(word, "добав") ||
			strings.HasPrefix(word, "зарегистр") || strings.HasPrefix(word, "присоедин")
	}
	return enroll && (vps || remote && host)
}

func workflowRouteForGoal(goal string) ([]string, string) {
	has := func(parts ...string) bool {
		for _, part := range parts {
			if strings.Contains(goal, part) {
				return true
			}
		}
		return false
	}
	if has("lease", "лиз", "writer") && has("занят", "блокировк", "завис", "stale", "recover", "reclaim", "снят", "освобод", "восстанов") {
		return []string{"project_lease_admin_stale_preview", "project_lease_admin_stale_release", "project_lease_status"},
			"Probe holder and deployment first. Require active Face ID, original pinned stale-preview and stopped-writer evidence before release; otherwise HOLD. Never force an active lease, kill sessions or replay UNKNOWN."
	}
	if has("mcpshka", "мспишк", "мспшк", "мцпшк", "mspshka") && !has("diag", "диаг", "lane", "лэйн") && has("подним", "обнов", "выпуст", "выпуск", "релиз", "выкат", "install", "upgrade", "deploy", "release") {
		return []string{"release_prepare", "project_deploy", "project_verify"},
			"Primary self-release: pin protected main and authenticated GitHub CI five-suite ARM64 artifact; release_prepare(source=github) -> release_status(success) -> signed paired project_deploy -> reconcile project_deploy_status -> project_verify exact installed controller/broker SHA, tunnel, rollback and cleanup. Local fenced release_apply is fallback only when valid permits exist. UNKNOWN requires original ID reconciliation; never bypass policy using root/RDC."
	}
	return nil, ""
}

// firstSentence keeps compact descriptions to about one line.
func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 && i < 200 {
		return s[:i+1]
	}
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// capabilityWords lowercases s and splits it on everything but letters,
// digits and underscores, so "tool," and "(Face" still match.
func capabilityWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	})
}

// capabilityScore weighs each goal word: 3 for a word of the tool itself
// (name, description, aliases), 2 for the same stem, 1 when only the tool's
// guide category has it. Russian goals inflect ("перезапусти", "логов",
// "задачу") while descriptions use another form, so words sharing a 6-rune
// prefix, or all but the last rune of a shorter word, count as one stem.
func capabilityScore(goal, own, category []string) int {
	score := 0
	for _, g := range goal {
		gr := []rune(g)
		if len(gr) < 3 || capabilityStopWords[g] {
			continue
		}
		best := 0
		for _, w := range own {
			if w == g {
				best = 3
				break
			}
			if best == 0 && sameStem(gr, []rune(w)) {
				best = 2
			}
		}
		if best == 0 {
			for _, w := range category {
				if w == g || sameStem(gr, []rune(w)) {
					best = 1
					break
				}
			}
		}
		score += best
	}
	return score
}

// capabilityStopWords carry no intent ("что в журнале", "how to ...").
var capabilityStopWords = map[string]bool{"что": true, "как": true, "это": true, "для": true, "где": true, "все": true, "всё": true, "или": true, "the": true, "and": true, "for": true, "how": true, "what": true, "with": true, "mcpshka": true, "мцпшка": true,
	// A bare "дом" ("на дом", "домой") is a place, not smart-home intent;
	// "умный дом" still matches through "умный" (MCP-085 negative eval).
	"дом": true}

func sameStem(a, b []rune) bool {
	short := min(len(a), len(b))
	if short < 4 {
		return false
	}
	cp := 0
	for cp < short && a[cp] == b[cp] {
		cp++
	}
	return cp >= 6 || cp >= short-1
}

// categoryAliases gives every tool the Russian words of its guide category,
// so a Russian goal reaches tools that have no alias of their own.
func categoryAliases(name string) string {
	for _, c := range guideCategories {
		for _, p := range strings.Fields(c.prefixes) {
			if strings.HasPrefix(name, p) {
				return c.name + " " + c.words
			}
		}
	}
	return ""
}

// bootstrapBackendHealthy is true only when every authorized capability with
// declared dependencies is ready, false when any is degraded or blocked.
func bootstrapBackendHealthy(counts map[string]int) string {
	switch {
	case counts[readiness.Degraded]+counts[readiness.Blocked] > 0:
		return "false"
	case counts[readiness.Preflight] > 0 || counts[readiness.Ready] == 0:
		return "unknown"
	}
	return "true"
}

func readinessHint(rd CapabilityReadiness) string {
	if rd.Reason != "" {
		return rd.State + ": " + rd.Reason
	}
	return rd.State
}

var changeWords = []string{"настро", "измен", "добав", "переимен", "удал", "созда", "установ", "включ", "экспорт", "change", "add", "rename", "delete", "remove", "create", "configure", "set ", "install", "export"}

func changeGoal(goal string) bool {
	for _, w := range changeWords {
		if strings.Contains(goal, w) {
			return true
		}
	}
	return false
}

func allReadOnly(cs []CapabilityCandidate) bool {
	for _, c := range cs {
		if c.Effect != "read_only" {
			return false
		}
	}
	return len(cs) > 0
}
