package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/failure"
	"mcpshka/internal/issues"
	"mcpshka/internal/jobs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func registerJobTools(registry *toolRegistry, d *serverDeps) {
	manager := d.manager
	profiles := d.profiles
	deploys := d.deploys
	leases := d.leases
	pipelines := d.pipelines
	idempotencyStore := d.idempotencyStore
	healthCollector := d.healthCollector
	inbox := d.inbox
	integrations := d.integrations
	closed := false
	destructive := true
	registry.receipts = manager

	addTool(registry, &mcp.Tool{
		Name:        "exec_start",
		Description: "Start one executable without shell interpretation after command-class policy checks. Optional idempotency_key makes transport retries return the original job instead of launching a duplicate. Compatibility: command=mcpshka with args beginning traffic-route is handled in-process through the bounded DIAG root-broker bridge so older cached MCP tool schemas remain usable without granting generic sudo. A client whose tools/list snapshot lacks a tool calls it with command=mcpshka args=[\"tool-invoke\",\"<tool>\",\"<arguments JSON>\"] (or [\"guide\",\"rules\"], [\"resolve\",\"<goal>\"]); read the result with job_output.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExecStartInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if err := testRunnerRoute(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := fileListRoute(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := fileContentSearchRoute(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := gitAddRoute(in.Command, in.Args); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		if err := jqJSONRoute(in.Command, in.Args, in.Workdir); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		issues.NoteExec(in.Command, in.Args, time.Now())
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "candidate-image" {
			out, err := candidatePublishCompat(ctx, manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "executor-fence" {
			out, e := executorFenceCompat(ctx, manager, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "executor-canary" {
			out, e := executorCanaryCompat(ctx, manager, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "health-snapshot" {
			out, e := healthSnapshotCompat(ctx, manager, healthCollector, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "release-prepare" {
			out, err := releasePrepareCompat(ctx, manager, idempotencyStore, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "admin-archive" {
			out, err := adminArchiveCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "codex-session" {
			out, err := codexSessionCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "artifact-upload" {
			out, err := artifactUploadCompat(ctx, manager, inbox, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "lease-review" {
			out, err := leaseReviewCompat(manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "recovery-diagnose" {
			out, e := recoveryDiagnosisCompat(ctx, manager, leases, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "work-yield" {
			out, err := workYieldCompat(ctx, manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "lease-heartbeat" {
			out, err := leaseHeartbeatCompat(manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "project-context" {
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := projectContextCompat(manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "integration-worker" {
			out, err := integrationWorkerCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "integration-recover" {
			out, err := integrationRecoveryCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "integration" {
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := integrationCompat(ctx, integrations, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "pipeline" {
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := pipelineCompat(pipelines, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "project-task" || in.Args[0] == "lease-reconcile") {
			if len(in.Env) > 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
				return nil, jobs.Snapshot{}, errors.New("managed recovery requires retry key and no overrides")
			}
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			var data any
			if in.Args[0] == "project-task" {
				if len(in.Args) != 3 {
					return nil, jobs.Snapshot{}, errors.New("project-task requires project path and workflow")
				}
				out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project-task", in.Args, func() (ProjectRunResult, error) {
					return startManagedWorkflow(manager, leases, deploys, profiles, ProjectRunInput{Path: in.Args[1], Workflow: in.Args[2], Managed: true, IdempotencyKey: in.IdempotencyKey})
				})
				if err != nil {
					return nil, jobs.Snapshot{}, err
				}
				return nil, out.Job, nil
			}
			if len(in.Args) != 2 {
				return nil, jobs.Snapshot{}, errors.New("lease-reconcile requires project path")
			}
			out, err := leases.RecoverManaged(in.Args[1], manager, deploys)
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			data = out
			raw, err := json.Marshal(data)
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			receipt, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, string(raw))
			return nil, receipt, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "knowledge" || in.Args[0] == "diag") {
			out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "knowledge-diag-compat", in.Args, func() (jobs.Snapshot, error) { return knowledgeDIAGCompat(ctx, manager, in) })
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
				out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "jobs-reconcile", in.Args, func() (jobs.Snapshot, error) { return manager.Reconcile(in.Args[1]) })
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
				output, err = runIdempotent(idempotencyStore, in.IdempotencyKey, "rootledger-reap", in.Args, invoke)
			}
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, output)
			return nil, out, err
		}
		if plan, compat, parseErr := parseTrafficRouteCompat(in.Command, in.Args); compat {
			if parseErr != nil {
				return nil, jobs.Snapshot{}, parseErr
			}
			out, err := runTrafficRouteCompat(ctx, manager, idempotencyStore, in, plan)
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
		}{in.Command, in.Args, in.Workdir, in.TimeoutSeconds, in.OutputLimitBytes, in.MemoryLimitBytes, in.CPUTimeSeconds, in.ProcessLimit, in.CPUQuotaPercent, in.PlanHash, in.Env, holderTokenDigest(in.LeaseToken)}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "exec_start", payload, func() (jobs.Snapshot, error) {
			opts := jobs.StartOptions{
				OutputLimitBytes: in.OutputLimitBytes,
				MemoryLimitBytes: in.MemoryLimitBytes,
				ProcessLimit:     in.ProcessLimit,
				CPUQuotaPercent:  in.CPUQuotaPercent,
				ApprovalToken:    in.ApprovalToken,
				PlanHash:         in.PlanHash,
				Env:              in.Env,
				HolderToken:      in.LeaseToken,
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
	})

	addTool(registry, &mcp.Tool{
		Name:        "job_status",
		Description: "Return compact job state and exit information; verbose=true includes internal identities and default limits.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobStatusInput) (*mcp.CallToolResult, map[string]any, error) {
		if e := authorizeScopedWorkReceipt(ctx, manager, in.JobID); e != nil {
			return nil, nil, e
		}
		if e := authorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, nil, e
		}
		out, err := manager.Get(in.JobID)
		if err != nil {
			return nil, nil, err
		}
		view, err := jobStatusView(out, in.Verbose)
		return nil, view, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "job_wait",
		Description: "Wait up to 45 seconds (larger timeout_seconds are capped to stay inside client call timeouts) for job state change or exit; repeat while running; return compact status and at most 2 KiB of output tails.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobWaitInput) (*mcp.CallToolResult, JobWaitResult, error) {
		if e := authorizeScopedWorkReceipt(ctx, manager, in.JobID); e != nil {
			return nil, JobWaitResult{}, e
		}
		if e := authorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, JobWaitResult{}, e
		}
		out, err := waitJob(ctx, manager, in.JobID, in.TimeoutSeconds)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "job_output",
		Description: "Read bounded stdout or stderr bytes for a job. Continue from next_cursor; output is never dumped without a server-side cap.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobOutputInput) (*mcp.CallToolResult, jobs.Output, error) {
		if e := authorizeScopedWorkReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Output{}, e
		}
		if e := authorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Output{}, e
		}
		out, err := manager.Read(in.JobID, in.Stream, in.Cursor, in.Limit)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "job_cancel",
		Description: "Cancel a running job by signalling its entire process group; escalates from TERM to KILL after one second if necessary.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobIDInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if err := authorizeScopedWorkReceipt(ctx, manager, in.JobID); err != nil {
			return nil, jobs.Snapshot{}, err
		}
		out, err := manager.Cancel(in.JobID)
		return nil, out, err
	})
}

// fileListRoute sends directory discovery to the native bounded fs_list
// instead of spawning ls repeatedly (MCP-242). This is a no-effect admission
// refusal: it does not use an exec_start job or consume a retry key.
func fileListRoute(command string, args []string, workdir string) error {
	if filepath.Base(command) != "ls" {
		return nil
	}
	path := workdir
	for _, arg := range args {
		if arg == "--" {
			continue
		}
		if arg != "" && !strings.HasPrefix(arg, "-") {
			if filepath.IsAbs(arg) {
				path = arg
			} else {
				path = filepath.Join(workdir, arg)
			}
			break
		}
	}
	e := failure.NewHold(failure.PolicyDenied, "FILESYSTEM_ROUTE_FS_LIST", "mcpserver.exec_start",
		"directory listings use fs_list with typed path/depth/max_entries; ls via exec_start is not required", nil)
	e.NoEffect = true
	e.NextSafeAction = failure.Action{Tool: "fs_list", Arguments: map[string]any{"path": path, "depth": 1, "max_entries": 100}}
	return e
}

// fileContentSearchRoute routes ordinary grep file searches to fs_find
// (MCP-245) before any process is started. Stream filters, multiple targets
// and unsupported grep syntax are explicitly NOT passed off as equivalent.
func fileContentSearchRoute(command string, args []string, workdir string) error {
	if filepath.Base(command) != "grep" {
		return nil
	}
	positions := []string{}
	recursive, fixed, insensitive, supported, options := false, false, false, true, true
	for _, arg := range args {
		if options && arg == "--" {
			options = false
			continue
		}
		if options && strings.HasPrefix(arg, "--") {
			switch arg {
			case "--recursive":
				recursive = true
			case "--fixed-strings":
				fixed = true
			case "--ignore-case":
				insensitive = true
			case "--line-number", "--with-filename", "--no-filename", "--extended-regexp":
			default:
				supported = false
			}
			continue
		}
		if options && len(arg) > 1 && strings.HasPrefix(arg, "-") {
			for _, flag := range arg[1:] {
				switch flag {
				case 'r', 'R':
					recursive = true
				case 'F':
					fixed = true
				case 'i':
					insensitive = true
				case 'n', 'H', 'h', 'l', 'E':
				default:
					supported = false
				}
			}
			continue
		}
		positions = append(positions, arg)
	}
	// "grep pattern" without -r/-R reads stdin, not a directory.
	if len(positions) == 0 || len(positions) > 2 ||
		(len(positions) == 1 && !recursive) || !supported {
		e := failure.NewHold(failure.PolicyDenied, "FILE_SEARCH_ROUTE_NEEDS_PLAN", "mcpserver.exec_start",
			"grep variant is not equivalent to native fs_find: use tool_resolve and a bounded fs_find/code_run workflow; do not silently reinterpret stdin, flags, or multiple paths", nil)
		e.NoEffect = true
		e.NextSafeAction = failure.Action{Tool: "tool_resolve", Arguments: map[string]any{"goal": "search file contents or filter bounded text with fs_find or code_run"}}
		return e
	}
	pattern := positions[0]
	if pattern == "" {
		return failure.NewHold(failure.PolicyDenied, "FILE_SEARCH_EMPTY_PATTERN", "mcpserver.exec_start",
			"empty grep pattern requires an explicit bounded search plan", nil)
	}
	path := workdir
	if len(positions) == 2 {
		if filepath.IsAbs(positions[1]) {
			path = positions[1]
		} else {
			path = filepath.Join(workdir, positions[1])
		}
	}
	regex := !fixed
	if insensitive {
		if fixed {
			pattern = regexp.QuoteMeta(pattern)
		}
		pattern = "(?i)" + pattern
		regex = true
	}
	e := failure.NewHold(failure.PolicyDenied, "FILE_SEARCH_ROUTE_FS_FIND", "mcpserver.exec_start",
		"filesystem content search uses fs_find (RE2 regex, bounded results and paging); use the returned typed plan instead of spawning grep", nil)
	e.NoEffect = true
	e.NextSafeAction = failure.Action{Tool: "fs_find", Arguments: map[string]any{"path": path, "pattern": pattern, "regex": regex, "max_results": 100}}
	return e
}

// gitAddRoute avoids a mutable shell staging step on the AI development
// path (MCP-227). project_commit stages exactly listed files atomically under
// an explicit lease; do not fabricate a commit message or a lease here.
func gitAddRoute(command string, args []string) error {
	if filepath.Base(command) != "git" {
		return nil
	}
	i := 0
	for i < len(args) {
		switch {
		case args[i] == "-C" || args[i] == "-c" || args[i] == "--git-dir" || args[i] == "--work-tree":
			i += 2
		case strings.HasPrefix(args[i], "-C") || strings.HasPrefix(args[i], "-c") ||
			strings.HasPrefix(args[i], "--git-dir=") || strings.HasPrefix(args[i], "--work-tree="):
			i++
		default:
			goto commandFound
		}
	}
commandFound:
	if i >= len(args) || args[i] != "add" {
		return nil
	}
	e := failure.NewHold(failure.PolicyDenied, "GIT_ADD_ROUTE_PROJECT_COMMIT", "mcpserver.exec_start",
		"for AI code changes git add is redundant: project_commit stages only named files under an active lease and commits atomically; for stage-only intent resolve a native bounded staging operation instead of exec_start", nil)
	e.NoEffect = true
	e.NextSafeAction = failure.Action{Tool: "tool_resolve", Arguments: map[string]any{"goal": "project_commit atomic stage and commit selected files under a project lease; or native stage-only git operation"}}
	return e
}

// jqJSONRoute replaces the common jq '.path' file.json lookup with a native
// read-only code_run over bounded fs_read, not a shell or a jq interpreter.
// Unsupported jq expressions and stdin are reported as a separate planning
// case: jq's full language is NOT claimed to be implemented (MCP-244).
func jqJSONRoute(command string, args []string, workdir string) error {
	if filepath.Base(command) != "jq" {
		return nil
	}
	pos := []string{}
	supported := true
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			switch arg {
			case "-r", "-c", "-cr", "-rc", "--raw-output", "--compact-output":
			default:
				supported = false
			}
			continue
		}
		pos = append(pos, arg)
	}
	keys := []any{}
	if supported && len(pos) == 2 {
		selector := pos[0]
		if selector != "." {
			selector = strings.TrimPrefix(selector, ".[")
			if selector != pos[0] {
				selector = "[" + selector
			}
			tokens := regexp.MustCompile(`\.[a-zA-Z_][a-zA-Z0-9_]*|\[[0-9]+\]`).FindAllString(selector, -1)
			if len(tokens) == 0 || strings.Join(tokens, "") != selector {
				supported = false
			}
			for _, token := range tokens {
				if token[0] == '.' {
					keys = append(keys, token[1:])
				} else {
					index, err := strconv.Atoi(token[1:len(token)-1])
					if err != nil || index > 1000000 {
						supported = false
						break
					}
					keys = append(keys, index)
				}
			}
		}
	}
	if !supported || len(pos) != 2 {
		e := failure.NewHold(failure.PolicyDenied, "JSON_QUERY_NEEDS_NATIVE_PLAN", "mcpserver.exec_start",
			"full jq syntax or stdin streams cannot be translated losslessly; use bounded fs_read + code_run JSON parsing with explicit semantics, not exec_start", nil)
		e.NoEffect = true
		e.NextSafeAction = failure.Action{Tool: "tool_resolve", Arguments: map[string]any{"goal": "code_run read-only JSON.parse of fs_read data with explicit filtering"}}
		return e
	}
	path := pos[1]
	if !filepath.IsAbs(path) {
		path = filepath.Join(workdir, path)
	}
	keyJSON, _ := json.Marshal(keys)
	// All variable inputs are JSON-encoded literals, not executable JS source.
	pathJSON, _ := json.Marshal(path)
	script := "const path=" + string(pathJSON) + ";const keys=" + string(keyJSON) +
		";let content='';let cursor=0;let complete=false;" +
		"for(let i=0;i<16;i++){const r=mcp.call('fs_read',{path,cursor,limit:65536});" +
		"if(r.encoding!=='utf-8'||typeof r.text!=='string')throw Error('JSON must be UTF-8');" +
		"content+=r.text;if(r.next_cursor>=r.total_bytes){complete=true;break;}" +
		"if(!Number.isFinite(r.next_cursor)||r.next_cursor<=cursor)throw Error('Invalid file cursor');cursor=r.next_cursor;}" +
		"if(!complete)throw Error('JSON exceeds bounded 1 MiB read');" +
		"let value=JSON.parse(content);for(const k of keys){if(value==null||typeof value!=='object'||" +
		"!Object.prototype.hasOwnProperty.call(value,k))return null;value=value[k];}" +
		"return value===undefined?null:value;"
	e := failure.NewHold(failure.PolicyDenied, "JSON_QUERY_ROUTE_CODE_RUN", "mcpserver.exec_start",
		"simple JSON field extraction uses read-only code_run/fs_read (max 1 MiB, not jq formatting); no jq subprocess started", nil)
	e.NoEffect = true
	e.NextSafeAction = failure.Action{Tool: "code_run", Arguments: map[string]any{"script": script, "max_calls": 16, "timeout_seconds": 20}}
	return e
}

// testRunnerRoute keeps one route for tests (MCP-150): exec_start go test ran
// on the live tree with the generic budget, outside the test history and the
// heavy queue's test limits, duplicating project_test packages/run.
func testRunnerRoute(command string, args []string, workdir string) error {
	base := filepath.Base(command)
	isTest := len(args) > 0 && (base == "go" && args[0] == "test" ||
		(base == "npm" || base == "pnpm" || base == "yarn") && args[0] == "test" ||
		base == "python3" && len(args) > 1 && args[0] == "-m" && args[1] == "pytest") ||
		base == "pytest"
	if !isTest {
		return nil
	}
	e := failure.NewHold(failure.PolicyDenied, "TEST_ROUTE_PROJECT_TEST", "mcpserver.exec_start",
		"tests run through project_test (packages and run select a subset; no arguments run the project profile), not exec_start", nil)
	e.NoEffect = true
	e.NextSafeAction = failure.Action{Tool: "project_test", Arguments: map[string]any{"path": workdir}}
	return e
}
