package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/audit"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/projectctx"
	"mcpshka/internal/toolcontract"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/autonomy"
	"mcpshka/internal/tools/jobtools"
	"os"
	"strings"
)

// retiredTools translates names still present in cached clients.
var retiredTools = map[string]string{
	"fs_read_many": "fs_read", "idempotency_status": "mutation_probe",
	"knowledge_read": "memory_recall", "project_detect": "project_context",
	"storage_oauth_app_set": "storage_connect", "storage_auth_accept": "storage_connect", "storage_rename": "storage_move",
}

func retiredToolError(name string) error {
	if replacement := retiredTools[name]; replacement != "" {
		return fmt.Errorf("%s удалён, используйте %s", name, replacement)
	}
	return nil
}

func refuseRetiredTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == "tools/call" {
			if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && params != nil {
				if err := retiredToolError(params.Name); err != nil {
					return toolError(err), nil
				}
			}
		}
		return next(ctx, method, req)
	}
}

// ownFaceIDGrant lists tools whose Face ID grant is verified by the root broker.
var ownFaceIDGrant = map[string]bool{"approved_task_execute": true}

func addTool[In, Out any](r *toolRegistry, tool *mcp.Tool, handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)) {
	r.install(tooldef.New(tool, handler))
}

func (r *toolRegistry) install(d tooldef.Def) {
	tool := d.Tool
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	fillHints(tool)
	readOnly := tool.Annotations.ReadOnlyHint
	if r.catalog == nil {
		r.catalog = map[string]*mcp.Tool{}
	}
	r.catalog[tool.Name] = d.Catalog()
	r.tools[tool.Name] = readOnly
	if r.inputs == nil {
		r.inputs = map[string]func(map[string]any) (map[string]any, error){}
	}
	r.inputs[tool.Name] = func(input map[string]any) (map[string]any, error) {
		in, err := d.Decode(input)
		if err != nil {
			return nil, err
		}
		return object(in)
	}

	c, known := mutationContracts[tool.Name]
	if !known && !readOnly && strings.HasPrefix(tool.Name, "x_") {
		c, known = toolcontract.Replay(tool.Name), true
		if r.dynamicContracts == nil {
			r.dynamicContracts = map[string]mutationContract{}
		}
		r.dynamicContracts[tool.Name] = c
	}
	if !readOnly {
		if !known {
			panic("missing mutation contract: " + tool.Name)
		}
		if err := c.Validate(); err != nil {
			panic(err)
		}
		toolcontract.RequireInputKey(tool.Name, c, d.InputType)
	}
	if readOnly {
		r.readers[tool.Name] = func(ctx context.Context, input map[string]any) (any, error) {
			in, err := d.Decode(input)
			if err != nil {
				return nil, err
			}
			if err = authorizeTool(ctx, tool); err != nil {
				return nil, err
			}
			result, out, err := d.Handler(cardflag.WithStore(ctx, r.cardFlags), nil, in)
			if err == nil && result != nil && result.IsError {
				err = fmt.Errorf("%s probe reported an MCP error: %s", tool.Name, mcpErrorText(result))
			}
			return out, err
		}
	}
	if tool.OutputSchema == nil {
		tool.OutputSchema = d.DefaultOutput()
	}
	wait := d.ProjectWaiter(r.receipts)
	wrapped := func(ctx context.Context, req *mcp.CallToolRequest, in any) (*mcp.CallToolResult, any, error) {
		zero := d.Zero
		ctx = cardflag.WithStore(invocationContext(ctx, req), r.cardFlags)
		if err := authorizeTool(ctx, tool); err != nil {
			return nil, zero, failure.BeforeDispatch(err)
		}
		if readOnly {
			return d.Handler(ctx, req, in)
		}
		input, err := object(in)
		if err != nil {
			return nil, zero, err
		}
		if in, err = d.CoreInput(ctx, input, in, r.git); err != nil {
			return nil, zero, err
		}
		mutate := func(ctx context.Context) (*mcp.CallToolResult, any, error) {
			return r.mutate(ctx, tool, input, c, func() (*mcp.CallToolResult, any, error) { return d.Handler(ctx, req, in) },
				func(key, operation, fingerprint string) (*mcp.CallToolResult, any, idempotency.State, error) {
					isError, text, out, state, err := d.ReadReceipt(r.store, key, operation, fingerprint)
					return &mcp.CallToolResult{IsError: isError, Content: receiptErrorContent(text)}, out, state, err
				})
		}
		return wait(ctx, input, mutate)
	}
	wrapped = classifyHandler(wrapped)
	wrapped = autonomy.Track(r.audit, tool.Name, routeOf, wrapped)
	if r.invokers == nil {
		r.invokers = map[string]toolInvoker{}
	}
	r.invokers[tool.Name] = toolInvoker(d.Invoker(wrapped))
	d.Install(r.server, wrapped)
	if r.catalogRevision != "" {
		r.catalogDirty = true
	}
}

func (r *toolRegistry) mutate(ctx context.Context, tool *mcp.Tool, input map[string]any, c mutationContract,
	handler func() (*mcp.CallToolResult, any, error),
	readReceipt func(string, string, string) (*mcp.CallToolResult, any, idempotency.State, error),
) (*mcp.CallToolResult, any, error) {
	// Runs before the admission gate: the target tool enters it itself.
	if jobtools.IsToolInvokeCompat(tool.Name, input) {
		snapshot, err := jobtools.InvokeCompat(withRoute(ctx, "exec_compat"), input, r.receipts, r.invoke, func(name string) any {
			if tool := r.lookupTool(name).tool; tool != nil {
				return tool.InputSchema
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, snapshot, nil
	}
	// A post-migration service user cannot install the privileged broker.
	// Reject this before allocating a mutation receipt or consuming a local
	// administrator approval token. Bootstrap is an independent root action.
	if tool.Name == "broker_install" && (brokerclient.Enabled() || os.Geteuid() != 0) {
		return nil, nil, errors.New("broker_install is unavailable after service-user activation; use the reviewed root-owned maintenance bootstrap")
	}
	if tool.Name == "exec_start" {
		if isCodexSessionCompat(tool.Name, input) {
			raw, _ := json.Marshal(input)
			var command ExecStartInput
			if json.Unmarshal(raw, &command) != nil {
				return nil, nil, errors.New("invalid Codex session compatibility input")
			}
			request, err := codexSessionCompatRequest(command)
			if err != nil {
				return nil, nil, err
			}
			name, readOnly := codexSessionTool(request.Action)
			if err := authorizeTool(ctx, &mcp.Tool{Name: name, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}}); err != nil {
				return nil, nil, err
			}
		}
		if isArchiveCompat(tool.Name, input) {
			raw, _ := json.Marshal(input)
			var command ExecStartInput
			if json.Unmarshal(raw, &command) != nil {
				return nil, nil, errors.New("invalid archive compatibility request")
			}
			request, err := archiveCompatRequest(command)
			if err != nil {
				return nil, nil, err
			}
			if err := authorizeTool(ctx, &mcp.Tool{Name: "admin_archive_" + request.Action, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: request.Action == "status"}}); err != nil {
				return nil, nil, err
			}
		}
		command, _ := input["command"].(string)
		args, _ := input["args"].([]any)
		if (command == "mcpshka" || command == "/usr/local/bin/mcpshka") && len(args) > 0 && args[0] == "executor-fence" {
			if err := authorizeTool(ctx, &mcp.Tool{Name: "executor_fence", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}); err != nil {
				return nil, nil, err
			}
		}
	}
	if tool.Name == "exec_start" && isIntegrationMutation(tool.Name, input) {
		args, _ := input["args"].([]any)
		if len(args) < 2 {
			return nil, nil, errors.New("integration action missing")
		}
		name := "integration_recover"
		readOnly := false
		if args[0] == "integration-worker" {
			raw, _ := json.Marshal(input)
			var command ExecStartInput
			if json.Unmarshal(raw, &command) != nil {
				return nil, nil, errors.New("invalid integration worker request")
			}
			request, err := integrationWorkerCompatInput(command)
			if err != nil {
				return nil, nil, err
			}
			name, readOnly = integrationWorkerAction(request.Action)
		} else if args[0] != "integration-recover" {
			action, _ := args[1].(string)
			if action != "enqueue" && action != "cancel" && action != "status" {
				return nil, nil, errors.New("invalid integration action")
			}
			name = "integration_" + action
			readOnly = action == "status"
		}
		if err := authorizeTool(ctx, &mcp.Tool{Name: name, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}}); err != nil {
			return nil, nil, err
		}
	}
	releaseAdmission, err := r.gate.enter(ctx, exclusiveYield(tool.Name, input))
	if err != nil {
		return nil, nil, err
	}
	defer releaseAdmission()
	key, err := toolcontract.RetryKey(c, input)
	if err != nil {
		return nil, nil, err
	}
	payload := make(map[string]any, len(input))
	for k, v := range input {
		if k != "contract_approval_token" && !(tool.Name == "root_task_authorize" && k == "code") {
			payload[k] = v
		}
	}
	if tool.Name == "root_task_authorize" || tool.Name == "root_task_execute" {
		payload["_root_task_owner"] = uploadOwner(ctx)
	}
	if tool.Name == "cloud_agent_task" || tool.Name == "cloud_agent_poll" || strings.HasPrefix(tool.Name, "admin_session_") || strings.HasPrefix(tool.Name, "admin_archive_") || strings.HasPrefix(tool.Name, "codex_session_") || isArchiveCompat(tool.Name, input) || isCodexSessionCompat(tool.Name, input) {
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, nil, err
		}
		payload["_admin_session_owner"] = owner
	}
	if exclusiveYield(tool.Name, input) {
		payload["_yield_owner"] = uploadOwner(ctx)
	}
	if isRecoveryCompat(tool.Name, input) {
		payload["_diagnostic_owner"] = uploadOwner(ctx)
	}
	if isArtifactUploadMutation(tool.Name, input) {
		payload["_artifact_owner"] = uploadOwner(ctx)
	}
	if isIntegrationMutation(tool.Name, input) {
		payload["_integration_owner"] = uploadOwner(ctx)
	}
	if toolcontract.SessionTool(tool.Name) || isDockerTerminal(tool.Name) {
		payload["_terminal_owner"] = uploadOwner(ctx)
	}
	key = mutationReceiptKey(ctx, tool.Name, key, input)
	fingerprint, err := idempotency.Fingerprint(tool.Name, payload)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256([]byte(key))
	ledgerKey := "contract:" + hex.EncodeToString(sum[:])
	operation := "contract/" + tool.Name
	if err := r.retirementPreflight(tool.Name, input, ledgerKey, operation, fingerprint); err != nil {
		return nil, nil, err
	}
	token, _ := input["contract_approval_token"].(string)
	cleanupFingerprint, _ := input["expected_fingerprint"].(string)
	irreversible := c.Irreversible && !(tool.Name == "project_cleanup_candidates" && cleanupFingerprint == "") && !ownFaceIDGrant[tool.Name]
	// A target that can never run is refused before any approval is asked
	// for (a grant would not help).
	if pre := toolPreflights[tool.Name]; pre != nil {
		if err := pre(ctx, input); err != nil {
			return nil, nil, err
		}
	}
	// Check missing authorization before creating a held receipt. The caller
	// can obtain a grant and submit this same untouched request once.
	if irreversible && token == "" {
		prior, e := r.store.Lookup(ledgerKey)
		if e != nil || prior.State != idempotency.Completed || prior.Operation != operation {
			return nil, nil, errors.New("APPROVAL_REQUIRED: create mutation_approval_request and obtain a local administrative grant")
		}
	}
	defer r.inflight.claim(ledgerKey)()
	begin, err := r.store.Begin(ledgerKey, operation, fingerprint)
	if err != nil {
		return nil, nil, err
	}
	replayPending := false
	if !begin.Fresh {
		if refused := toolcontract.ReplayCacheRefusal(begin.Entry); refused != nil {
			return nil, nil, refused
		}
		_, _, state, err := readReceipt(ledgerKey, operation, fingerprint)
		if err != nil {
			return nil, nil, err
		}
		replayPending = state == idempotency.Pending && c.ReplayPending
		// The resource itself proves the earlier attempt left no effect: free
		// the key and run this same call afresh (MCP-135).
		if state == idempotency.Pending && !replayPending && r.provenNoEffect(tool.Name, ledgerKey, input) && r.store.Discard(ledgerKey, operation, fingerprint) == nil {
			r.releaseInner(tool.Name, input)
			if begin, err = r.store.Begin(ledgerKey, operation, fingerprint); err != nil {
				return nil, nil, err
			}
		}
		if !begin.Fresh && state != idempotency.Completed && !replayPending {
			return nil, nil, errors.New("contract outcome UNKNOWN; use mutation_probe; do not retry with a new key")
		}
	}
	if !begin.Fresh && !replayPending {
		if tool.Name == "module_ship" || tool.Name == "train_run" || (tool.Name == "project_lease_resume" && (input["token"] == nil || input["token"] == "")) {
			return handler()
		}
		previousResult, previous, _, err := readReceipt(ledgerKey, operation, fingerprint)
		if err != nil {
			return nil, nil, err
		}
		if tool.Name == "project_lease_acquire" || tool.Name == "project_lease_resume" {
			cached, e := object(previous)
			if e != nil {
				return nil, nil, e
			}
			path, _ := input["path"].(string)
			token, _ := cached["token"].(string)
			if r.leases == nil {
				return nil, nil, errors.New("local lease authority unavailable: HOLD")
			}
			if _, e = r.leases.ValidateHolder(path, token); e != nil {
				return nil, nil, e
			}
		}
		if tool.Name == "project_lease_admin_recover" {
			reader := r.lookupTool("project_lease_admin_recovery_status").reader
			if reader == nil {
				return nil, nil, errors.New("administrative recovery status authority unavailable: HOLD")
			}
			path, _ := input["path"].(string)
			current, e := reader(ctx, map[string]any{"path": path, "session_id": input["session_id"]})
			if e != nil {
				return nil, nil, e
			}
			if e := toolcontract.ValidateRecoveryReceipt(path, previous, current); e != nil {
				return nil, nil, e
			}
		}
		if isArtifactUploadMutation(tool.Name, input) {
			cached, e := object(previous)
			if e != nil {
				return nil, nil, e
			}
			if e = validateCachedUpload(ctx, r, tool.Name, input, cached); e != nil {
				return nil, nil, e
			}
		}
		return previousResult, previous, nil
	}
	phase, reason := "UNKNOWN", "BEFORE_PROBE_FAILED"
	var auditBefore, auditAfter contractEvidence
	var output map[string]any
	var toolFailed bool
	if r.audit != nil {
		details := map[string]any{"tool": tool.Name, "key_sha256": hex.EncodeToString(sum[:]), "receipt_key_sha256": begin.Entry.KeyHash, "fingerprint": fingerprint}
		event := audit.Event{Type: "mutation_contract", Workdir: autonomy.MutationProject(input), Result: "started", Details: details}
		if err = r.audit.Log(event); err != nil {
			return nil, nil, r.store.RejectBeforeAudit(ledgerKey, begin, err)
		}
		root, owner := projectctx.StepScope(ctx, r.receipts, tool.Name, input)
		defer func() {
			event.Result = phase
			details["before"], details["after"], details["reason_code"] = auditBefore, auditAfter, reason
			projectctx.RecordStep(details, root, owner, output, toolFailed)
			_ = r.audit.Log(event)
		}()
	}
	before, err := r.evidence(ctx, tool.Name, input, nil, true)
	auditBefore = before
	if err != nil {
		// A fresh key can be released before dispatch. A replay may already have had an effect.
		if begin.Fresh {
			if discardErr := r.store.Discard(ledgerKey, operation, fingerprint); discardErr == nil {
				phase = "rejected_no_effect"
				return nil, nil, failure.BeforeDispatch(fmt.Errorf("before probe failed; nothing was done, the same call may be repeated: %w", err))
			}
		}
		return nil, nil, failure.NewHold(failure.FencedUnknown, "BEFORE_PROBE_FAILED", "mcpserver.mutate", "before probe failed; request held", err)
	}
	// An expired request must release its key before the handler runs (MCP-135).
	if ctxErr := ctx.Err(); ctxErr != nil && begin.Fresh {
		reason = "CONTEXT_DEADLINE"
		if discardErr := r.store.Discard(ledgerKey, operation, fingerprint); discardErr == nil {
			phase = "rejected_no_effect"
			return nil, nil, failure.RejectedAs(failure.Deadline, "CONTEXT_DEADLINE", "mcpserver.tool_handler", "request budget was spent before the tool ran; nothing was done — repeat the same call", ctxErr)
		}
	}
	if irreversible {
		reason = "APPROVAL_CONSUME_FAILED"
		if _, err = r.approvals.ConsumeWithPlan(token, "mcp:"+tool.Name, []string{fingerprint}, "/root/repos/mcpshka", fingerprint); err != nil {
			return nil, nil, err
		}
	}

	result, out, err := handler()
	if err != nil {
		reason = "HANDLER_ERROR_UNCLASSIFIED"
		if details := failure.Details(err); details != nil {
			reason = details.Code
		}
		// A proven pre-effect refusal releases the retry key.
		if failure.IsNoEffect(err) {
			if !begin.Fresh {
				held := failure.NewHold(failure.FencedUnknown, "REPLAY_REFUSED_ORIGINAL_UNKNOWN", "mcpserver.mutate", "This retry was refused before execution; the original effect remains UNKNOWN. Reconcile the original receipt.", err)
				recoveryKey, _ := toolcontract.RetryKey(c, input)
				held.NextSafeAction = failure.Action{Tool: "gateway_reconcile", Arguments: map[string]any{"tool": tool.Name, "key": recoveryKey}}
				return result, out, held
			}
			if failure.Details(err).Code == failure.GoCacheMaintenance {
				recorded := toolcontract.RecordCacheRefusal(r.store, ledgerKey, operation, fingerprint, err)
				if failure.IsNoEffect(recorded) {
					phase = "rejected_no_effect"
				}
				return result, out, recorded
			}
			if discardErr := r.store.Discard(ledgerKey, operation, fingerprint); discardErr == nil {
				phase = "rejected_no_effect"
			}
		}
		return result, out, err
	}
	reason = "OUTPUT_ENCODING_FAILED"
	encoded, err := json.Marshal(out)
	if err != nil || len(encoded) > c.OutputLimit {
		return nil, nil, errors.New("mutation output budget exceeded; reconcile held request")
	}
	output, err = object(out)
	if err != nil {
		return nil, nil, err
	}
	reason = "AFTER_PROBE_FAILED"
	after, err := r.evidence(ctx, tool.Name, input, output, false)
	auditAfter = after
	if err != nil {
		return result, out, failure.NewHold(failure.FencedUnknown, "AFTER_PROBE_FAILED", "mcpserver.mutate", "after probe failed; effect UNKNOWN", err)
	}
	receipt := contractReceipt[any]{Output: out, Before: before, After: after}
	if result != nil && result.IsError {
		toolFailed = true
		receipt.IsError = true
		receipt.ErrorText = mcpErrorText(result)
	}
	reason = "RECEIPT_WRITE_FAILED"
	if err = r.store.Complete(ledgerKey, operation, fingerprint, receipt); err != nil {
		return result, out, failure.NewHold(failure.FencedUnknown, "RECEIPT_WRITE_FAILED", "mcpserver.mutate", "effect UNKNOWN: cannot persist receipt", err)
	}
	phase, reason = "completed", ""
	if result == nil {
		result = &mcp.CallToolResult{}
	}
	evidence, _ := json.Marshal(map[string]any{"contract": tool.Name, "before": before, "after": after})
	result.Content = append(result.Content, &mcp.TextContent{Text: string(evidence)})
	return result, out, nil
}

func authorizeTool(ctx context.Context, tool *mcp.Tool) error {
	identity, ok := authn.IdentityFromContext(ctx)
	if !ok {
		// In-process adapters/tests are trusted local callers. Network MCP always
		// passes through bearerAuth and therefore carries an authenticated identity.
		return nil
	}
	role := strings.ToLower(strings.TrimSpace(identity.Role))
	if role == "" {
		role = "operator"
	}
	readOnly := tool != nil && tool.Annotations != nil && tool.Annotations.ReadOnlyHint
	if role != "operator" && role != "reader" {
		return fmt.Errorf("identity %q has unsupported role %q", identity.ID, role)
	}
	if !readOnly && role != "operator" {
		return fmt.Errorf("identity %q role %q cannot call mutating tool %q", identity.ID, role, tool.Name)
	}
	allowed := false
	for _, scope := range identity.Scopes {
		if scope == "*" || scope == tool.Name {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("identity %q lacks scope for tool %q", identity.ID, tool.Name)
	}
	return nil
}

// toolPreflights check policy and independently approved agent scope before
// APPROVAL_REQUIRED or either approval/mutation receipt is recorded.
var toolPreflights = map[string]func(context.Context, map[string]any) error{}
