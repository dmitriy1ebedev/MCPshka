// Package jobtools registers job execution and observation tools.
package jobtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/toolcontract"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/execroute"
	"mcpshka/internal/tools/fstools"
	"mcpshka/internal/tools/processtools"
	"mcpshka/internal/trafficcompat"
)

// Service holds the job manager and the server's admission hooks for legacy routes and receipts.
type Service struct {
	Manager                *jobs.Manager
	Store                  *idempotency.Store
	NoteExec               func(string, []string, time.Time)
	RunExecCompat          func(context.Context, toolcontract.ExecStartInput) (jobs.Snapshot, bool, error)
	AuthorizeScopedReceipt func(context.Context, *jobs.Manager, string) error
	AuthorizeUploadReceipt func(context.Context, *jobs.Manager, string) error
}

// execStartRefusalHint follows every exec_start refusal.
const execStartRefusalHint = "a typed MCPshka tool may fit: exec_start command=mcpshka args=[\"resolve\",\"<goal>\"] finds it and args=[\"tool-invoke\",\"<tool>\",\"<arguments JSON>\"] calls it even when it is missing from your tools/list"

func (s Service) Register(add func(tooldef.Def)) {
	manager := s.Manager
	idempotencyStore := s.Store
	closed := false
	destructive := true

	add(tooldef.New(&mcp.Tool{
		Name:        "exec_start",
		Description: "Start one executable without shell interpretation after command-class policy checks. Optional idempotency_key makes transport retries return the original job instead of launching a duplicate. Compatibility: command=mcpshka with args beginning traffic-route is handled in-process through the bounded DIAG root-broker bridge so older cached MCP tool schemas remain usable without granting generic sudo. A client whose tools/list snapshot lacks a tool calls it with command=mcpshka args=[\"tool-invoke\",\"<tool>\",\"<arguments JSON>\"] (or [\"guide\",\"rules\"], [\"resolve\",\"<goal>\"]); read the result with job_output.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in toolcontract.ExecStartInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if err := execroute.TestRunnerRoute(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := execroute.FileList(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := execroute.FileContentSearch(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := execroute.GitAdd(in.Command, in.Args); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := execroute.JQJSON(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		s.NoteExec(in.Command, in.Args, time.Now())
		if out, handled, err := s.RunExecCompat(ctx, in); handled {
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "jobs-reconcile" || in.Args[0] == "jobs-audit") {
			if len(in.Env) > 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
				return nil, jobs.Snapshot{}, errors.New("control-plane recovery does not accept overrides and requires retry key")
			}
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			if in.Args[0] == "jobs-reconcile" {
				if len(in.Args) != 2 {
					return nil, jobs.Snapshot{}, errors.New("jobs-reconcile requires one job id")
				}
				out, err := idempotency.Run(idempotencyStore, in.IdempotencyKey, "jobs-reconcile", in.Args, func() (jobs.Snapshot, error) { return manager.Reconcile(in.Args[1]) })
				return nil, out, err
			}
			if len(in.Args) != 1 {
				return nil, jobs.Snapshot{}, errors.New("jobs-audit accepts no arguments")
			}
			data, err := json.Marshal(manager.RegistrySummary(64))
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, string(data))
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "rootledger-reap" {
			if len(in.Args) != 3 || len(in.Env) > 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
				return nil, jobs.Snapshot{}, errors.New("rootledger-reap requires operation, 16-hex identity and retry key; no environment or approval overrides")
			}
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			if !brokerclient.Enabled() {
				return nil, jobs.Snapshot{}, errors.New("rootledger-reap requires PID-bound broker")
			}
			invoke := func() (string, error) {
				data, err := brokerclient.Run(ctx, "rootledger-reap", in.Args[1:]...)
				return string(data), err
			}
			var output string
			var err error
			if in.Args[1] == "status" {
				output, err = invoke()
			} else {
				output, err = idempotency.Run(idempotencyStore, in.IdempotencyKey, "rootledger-reap", in.Args, invoke)
			}
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, output)
			return nil, out, err
		}
		if plan, compat, parseErr := trafficcompat.Parse(in.Command, in.Args); compat {
			if parseErr != nil {
				return nil, jobs.Snapshot{}, parseErr
			}
			out, err := trafficcompat.Run(ctx, manager, idempotencyStore, in, plan)
			return nil, out, err
		}
		payload := struct {
			Command          string
			Args             []string
			Workdir          string
			TimeoutSeconds   int64
			OutputLimitBytes int64
			MemoryLimitBytes int64
			CPUTimeSeconds   int64
			ProcessLimit     int
			CPUQuotaPercent  int
			PlanHash         string
			Env              map[string]string
			LeaseTokenSHA256 string
		}{in.Command, in.Args, in.Workdir, in.TimeoutSeconds, in.OutputLimitBytes, in.MemoryLimitBytes, in.CPUTimeSeconds, in.ProcessLimit, in.CPUQuotaPercent, in.PlanHash, in.Env, fstools.HolderTokenDigest(in.LeaseToken)}
		out, err := idempotency.Run(idempotencyStore, in.IdempotencyKey, "exec_start", payload, func() (jobs.Snapshot, error) {
			principal, err := authn.ProjectPrincipal(ctx)
			if err != nil {
				return jobs.Snapshot{}, failure.BeforeDispatch(err)
			}
			opts := jobs.StartOptions{
				OutputLimitBytes: in.OutputLimitBytes,
				MemoryLimitBytes: in.MemoryLimitBytes,
				ProcessLimit:     in.ProcessLimit,
				CPUQuotaPercent:  in.CPUQuotaPercent,
				ApprovalToken:    in.ApprovalToken,
				PlanHash:         in.PlanHash,
				Env:              in.Env,
				HolderToken:      in.LeaseToken,
				Principal:        principal,
			}
			if in.CPUTimeSeconds > 0 {
				opts.CPUTimeLimit = time.Duration(in.CPUTimeSeconds) * time.Second
			}
			if in.TimeoutSeconds > 0 {
				maxSeconds := int64(jobs.MaxJobTimeout / time.Second)
				if in.TimeoutSeconds > maxSeconds {
					opts.Timeout = jobs.MaxJobTimeout
				} else {
					opts.Timeout = time.Duration(in.TimeoutSeconds) * time.Second
				}
			}
			return manager.StartWithOptions(in.Command, in.Args, in.Workdir, opts)
		})
		if err != nil {
			// Clients that know only exec_start keep retrying shell-like
			// commands; name the typed path in every refusal.
			err = fmt.Errorf("%w; %s", err, execStartRefusalHint)
		}
		return nil, out, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "job_status",
		Description: "Return compact job state and exit information; verbose=true includes internal identities and default limits.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in processtools.JobStatusInput) (*mcp.CallToolResult, map[string]any, error) {
		if e := s.AuthorizeScopedReceipt(ctx, manager, in.JobID); e != nil {
			return nil, nil, e
		}
		if e := s.AuthorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, nil, e
		}
		out, err := manager.Get(in.JobID)
		if err != nil {
			return nil, nil, err
		}
		view, err := processtools.JobStatusView(out, in.Verbose)
		return nil, view, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "job_wait",
		Description: "Wait up to 45 seconds (larger timeout_seconds are capped to stay inside client call timeouts) for job state change or exit; repeat while running; return compact status and at most 2 KiB of output tails.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in processtools.JobWaitInput) (*mcp.CallToolResult, processtools.JobWaitResult, error) {
		if e := s.AuthorizeScopedReceipt(ctx, manager, in.JobID); e != nil {
			return nil, processtools.JobWaitResult{}, e
		}
		if e := s.AuthorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, processtools.JobWaitResult{}, e
		}
		out, err := Wait(ctx, manager, in.JobID, in.TimeoutSeconds)
		return nil, out, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "job_output",
		Description: "Read bounded stdout or stderr bytes for a job. Continue from next_cursor; output is never dumped without a server-side cap.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in toolcontract.JobOutputInput) (*mcp.CallToolResult, jobs.Output, error) {
		if e := s.AuthorizeScopedReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Output{}, e
		}
		if e := s.AuthorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Output{}, e
		}
		out, err := manager.Read(in.JobID, in.Stream, in.Cursor, in.Limit)
		return nil, out, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "job_cancel",
		Description: "Cancel a running job by signalling its entire process group; escalates from TERM to KILL after one second if necessary.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in toolcontract.JobIDInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if err := s.AuthorizeScopedReceipt(ctx, manager, in.JobID); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		out, err := manager.Cancel(in.JobID)
		return nil, out, err
	}))
}
