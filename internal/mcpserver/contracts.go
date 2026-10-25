package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mcpshka/internal/toolcontract"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/approval"
	"mcpshka/internal/audit"
	"mcpshka/internal/healthlayer"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/readiness"
)

type mutationContract = toolcontract.Contract

var mutationContracts = toolcontract.Contracts

type probeHandler func(context.Context, map[string]any) (any, error)
type toolRegistry struct {
	catalog         map[string]*mcp.Tool
	catalogRevision string
	policyRevision  string
	gate            mutationGate
	yieldRecovery   func(context.Context, string, string, map[string]any) (WorkYieldResult, error)
	server          *mcp.Server
	audit           *audit.Logger
	store           *idempotency.Store
	approvals       *approval.Store
	leases          *projectlease.Service
	readers         map[string]probeHandler
	tools           map[string]bool
	inputs          map[string]func(map[string]any) (map[string]any, error)
	// invokers hold each tool's fully wrapped handler for tool_invoke.
	invokers map[string]toolInvoker
	// receipts stores exec_start tool-invoke compatibility results as jobs.
	receipts *jobs.Manager
	// clients records each MCP client's last tools/list.
	clients *clientCatalog
	// health feeds capability readiness; readiness caches self-tests.
	health    *healthlayer.Collector
	readiness readiness.Cache
}

func (r *toolRegistry) validate() {
	for name, readOnly := range r.tools {
		if readOnly {
			// Status probes such as self_heal_status have no mutation/replay contract.
			continue
		}
		c, ok := mutationContracts[name]
		if !ok {
			panic("missing mutation contract: " + name)
		}
		if err := c.Validate(); err != nil {
			panic(err)
		}
		if r.readers[c.Probe] == nil {
			panic("missing read-only probe for " + name)
		}
		if !c.Irreversible && c.Recovery != "bounded_expiry" {
			if _, ok := r.tools[c.Recovery]; !ok {
				panic("missing compensation tool for " + name)
			}
		}
	}
}
func object(v any) (map[string]any, error) { return toolcontract.Object(v) }

type contractEvidence = toolcontract.Evidence
type contractReceipt[T any] struct {
	Output T                `json:"output"`
	Before contractEvidence `json:"before"`
	After  contractEvidence `json:"after"`
}

func (r *toolRegistry) evidence(ctx context.Context, name string, in, out map[string]any, before bool) (contractEvidence, error) {
	c := mutationContracts[name]
	probe := c.Probe
	if name == "exec_start" {
		raw, err := json.Marshal(in)
		var command ExecStartInput
		if err != nil || json.Unmarshal(raw, &command) != nil {
			return contractEvidence{}, errors.New("invalid compatibility probe input")
		}
		if isArchiveCompat(name, in) {
			request, err := archiveCompatRequest(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "admin_archive_status"
			in = map[string]any{"session_id": request.SessionID, "scope": request.Scope}
		}
		if isCodexSessionCompat(name, in) {
			request, err := codexSessionCompatRequest(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "codex_session_creation_status"
			in = map[string]any{"admin_session_id": request.AdminSessionID, "creation_key": request.CreationKey, "load_key": request.LoadKey}
		}
		if (command.Command == "mcpshka" || command.Command == "/usr/local/bin/mcpshka") && len(command.Args) > 0 && command.Args[0] == "executor-canary" {
			_, request, err := executorCanaryRequest(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "executor_runtime_status"
			in = map[string]any{"permit_id": request.PermitID, "launch_id": request.LaunchID, "workdir": request.Workdir}
		}
		if (command.Command == "mcpshka" || command.Command == "/usr/local/bin/mcpshka") && len(command.Args) > 0 && command.Args[0] == "integration-worker" {
			request, err := integrationWorkerCompatInput(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "integration_worker_status"
			if request.Action == "launch" {
				probe = "integration_approval_status"
			}
			if request.Action == "abort" {
				probe = "integration_recovery_status"
			}
			in = map[string]any{"permit_id": request.PermitID, "approval_id": request.ApprovalID, "workdir": request.Workdir}
		}
		if (command.Command == "mcpshka" || command.Command == "/usr/local/bin/mcpshka") && len(command.Args) > 0 && command.Args[0] == "integration-recover" {
			request, err := integrationRecoveryCompatInput(command)
			if err != nil {
				return contractEvidence{}, err
			}
			// A transport receipt is not the integration outcome. The same
			// fixed root claim is observed before, after and on cold probes.
			probe = "integration_recovery_status"
			in = map[string]any{"permit_id": request.PermitID, "approval_id": request.ApprovalID, "workdir": request.Workdir}
		}
	}
	probe, args, err := toolcontract.ProbeArguments(name, probe, in, out, before)
	if err != nil {
		return contractEvidence{}, err
	}
	return toolcontract.Observe(ctx, probe, args, r.readers[probe])
}

type MutationApprovalInput struct {
	Tool           string         `json:"tool"`
	Input          map[string]any `json:"input"`
	IdempotencyKey string         `json:"idempotency_key"`
}
type MutationProbeInput struct {
	Tool  string         `json:"tool"`
	Key   string         `json:"key"`
	Input map[string]any `json:"input,omitempty"`
}

func registerContractTools(r *toolRegistry) {
	closed := false
	addTool(r, &mcp.Tool{Name: "mutation_contracts", Description: "Compact mandatory mutation contracts: retry key, live probe, compensation or approval-gated irreversibility, output cap and before/after evidence. Job cancellation stops future execution; it cannot undo arbitrary completed command side effects.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, map[string]mutationContract, error) {
		return nil, mutationContracts, nil
	})
	addTool(r, &mcp.Tool{Name: "mutation_probe", Description: "Reconcile a durable mutation receipt without replaying its effect. PENDING remains UNKNOWN; never clears it or authorizes a new key. Optional exact input adds a bounded live resource observation. No result payloads or secrets are returned.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in MutationProbeInput) (*mcp.CallToolResult, map[string]any, error) {
		if _, ok := mutationContracts[in.Tool]; !ok {
			return nil, nil, errors.New("unknown mutation tool")
		}
		if strings.TrimSpace(in.Key) == "" || len(in.Key) > 256 || strings.ContainsRune(in.Key, 0) {
			return nil, nil, errors.New("valid retry key required")
		}
		sum := sha256.Sum256([]byte(mutationReceiptKey(ctx, in.Tool, in.Key, in.Input)))
		key := "contract:" + hex.EncodeToString(sum[:])
		status, err := r.store.Lookup(key)
		if errors.Is(err, os.ErrNotExist) {
			// A principal-scoped receipt must not be distinguishable from a
			// foreign principal's receipt through this read-only probe.
			// Keep explicit not_found only for ordinary unscoped operations.
			if exclusiveYield(in.Tool, in.Input) || isRecoveryCompat(in.Tool, in.Input) || isIntegrationMutation(in.Tool, in.Input) {
				return nil, nil, errors.New("principal-scoped mutation receipt unavailable")
			}
			return nil, map[string]any{"outcome": "not_found", "retry_allowed": false, "message": "No durable receipt found; reconcile the resource before any mutation."}, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if status.Operation != "contract/"+in.Tool {
			return nil, nil, errors.New("receipt tool mismatch")
		}
		out := map[string]any{"receipt": status, "outcome": "UNKNOWN", "retry_allowed": false}
		if in.Tool == "admin_session_retire_deployment" && status.State == idempotency.Failed && strings.HasPrefix(status.Error, retirementRejectedBeforeWorker) {
			out["outcome"] = "rejected_before_execution"
		}
		if status.State == idempotency.Completed {
			out["outcome"] = "handler_completed"
		}
		var receipt contractReceipt[map[string]any]
		_, err = r.store.ReadResult(key, status.Operation, status.Fingerprint, &receipt)
		if err != nil {
			return nil, nil, err
		}
		// If the server died after the existing handler saved its result but
		// before the outer receipt, recover only safe resource handles. Never
		// rerun the handler or expose its result/lease/approval secrets.
		if status.State != idempotency.Completed {
			if in.Tool == "project_deploy" {
				if inner, e := r.store.Lookup(in.Key); e == nil && inner.Operation == reservedDeployOperation {
					if id, e := reservedDeploymentID(in.Key, inner); e == nil {
						receipt.Output = map[string]any{"deployment_id": id}
					}
				}
			}
			if inner, e := r.store.Lookup(in.Key); e == nil && inner.Operation == in.Tool && inner.State == idempotency.Completed {
				if _, e = r.store.ReadResult(in.Key, inner.Operation, inner.Fingerprint, &receipt.Output); e == nil {
					out["handler_receipt"] = "completed"
				}
			} else if e == nil && inner.Operation == in.Tool && inner.State == idempotency.Failed && inner.Fingerprint != "" {
				// runIdempotent keeps unknown-outcome errors PENDING, so a
				// FAILED handler receipt is a definite refusal: a missing
				// parent directory left fs_write UNKNOWN forever (BUG-20261023-70).
				var class *classifiedError
				if !errors.As(classifyFailure(errors.New(inner.Error)), &class) || class.class != FailFencedUnknown {
					out["handler_receipt"] = "failed"
					out["handler_error"] = strings.ToValidUTF8(inner.Error[:min(len(inner.Error), 512)], "")
					out["outcome"] = "handler_failed"
					out["retry_allowed"] = true
					out["message"] = "The handler refused without effect: fix the cause and repeat with a NEW idempotency_key (the old key replays the failure)."
				}
			}
		}
		recoveryInputMatches := false
		if exclusiveYield(in.Tool, in.Input) && len(in.Input) > 0 {
			if normalize := r.inputs[in.Tool]; normalize != nil {
				if exact, e := normalize(in.Input); e == nil {
					delete(exact, "contract_approval_token")
					exact["_yield_owner"] = uploadOwner(ctx)
					fp, e := idempotency.Fingerprint(in.Tool, exact)
					recoveryInputMatches = e == nil && fp == status.Fingerprint
				}
			}
		}
		if status.State != idempotency.Completed && exclusiveYield(in.Tool, in.Input) && r.yieldRecovery != nil && recoveryInputMatches {
			if proof, e := r.yieldRecovery(ctx, in.Tool, in.Key, in.Input); e == nil {
				receipt.Output, _ = object(proof)
				out["handler_receipt"] = "atomic_yield_proof"
				out["outcome"] = "release_committed"
			}
		}
		handles := map[string]any{}
		for _, field := range []string{"id", "deployment_id", "run_id", "backup_id", "queue_id", "session_id", "yield_id"} {
			if value, ok := receipt.Output[field].(string); ok && len(value) <= 128 {
				handles[field] = value
			}
		}
		if job, ok := receipt.Output["job"].(map[string]any); ok {
			if value, ok := job["id"].(string); ok && len(value) <= 128 {
				handles["job_id"] = value
			}
		}
		if len(handles) > 0 {
			out["handles"] = handles
		}
		out["before"] = receipt.Before
		out["after"] = receipt.After
		if len(in.Input) > 0 {
			evidence, e := r.evidence(ctx, in.Tool, in.Input, receipt.Output, false)
			out["live"] = evidence
			if e != nil {
				out["live_state"] = "UNKNOWN"
			}
		}
		return nil, out, nil
	})
	addTool(r, &mcp.Tool{Name: "mutation_approval_request", Description: "Request, never grant, a one-time administrative approval bound to an exact irreversible tool payload. Use approval_status; a trusted local administrator grants through the existing approval CLI.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in MutationApprovalInput) (*mcp.CallToolResult, approval.Request, error) {
		c, ok := mutationContracts[in.Tool]
		if !ok || !c.Irreversible {
			return nil, approval.Request{}, errors.New("tool is not approval-gated irreversible")
		}
		normalize := r.inputs[in.Tool]
		if normalize == nil {
			return nil, approval.Request{}, errors.New("target tool not registered")
		}
		normalized, err := normalize(in.Input)
		if err != nil {
			return nil, approval.Request{}, err
		}
		if pre := toolPreflights[in.Tool]; pre != nil {
			if err := pre(ctx, normalized); err != nil {
				return nil, approval.Request{}, err
			}
		}
		payload := make(map[string]any, len(normalized))
		for k, v := range normalized {
			if k != "contract_approval_token" {
				payload[k] = v
			}
		}
		if isDockerTerminal(in.Tool) {
			payload["_terminal_owner"] = uploadOwner(ctx)
		}
		raw, err := json.Marshal(payload)
		if err != nil || len(raw) > 32768 {
			return nil, approval.Request{}, errors.New("approval payload budget exceeded")
		}
		if _, err = toolcontract.RetryKey(c, payload); err != nil {
			return nil, approval.Request{}, err
		}
		fp, err := idempotency.Fingerprint(in.Tool, payload)
		if err != nil {
			return nil, approval.Request{}, err
		}
		out, err := r.approvals.RequestWithPlan("mcp:"+in.Tool, []string{fp}, "/root/repos/mcpshka", fp, approval.DefaultTTL)
		return nil, out, err
	})
}

func mutationReceiptKey(ctx context.Context, name, key string, input map[string]any) string {
	if strings.HasPrefix(name, "storage_") || strings.HasPrefix(name, "backup_") || name == "knowledge_import_chat" {
		return yieldHash(uploadOwner(ctx) + "\x00" + name + "\x00" + key)
	}
	if isDockerTerminal(name) {
		return yieldHash(uploadOwner(ctx) + "\x00" + name + "\x00" + key)
	}
	if exclusiveYield(name, input) || isRecoveryCompat(name, input) || isIntegrationMutation(name, input) {
		return yieldHash(uploadOwner(ctx) + "\x00" + name + "\x00" + key)
	}
	return uploadReceiptKey(ctx, name, key, input)
}
