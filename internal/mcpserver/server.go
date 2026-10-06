package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/artifacts"
	"mcpshka/internal/audit"
	"mcpshka/internal/filesystem"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
	"mcpshka/internal/project"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/systeminfo"
)

const Version = "0.1.a.19"

type EmptyInput struct{}

type ExecClassifyInput struct {
	Command string   "json:\"command\" jsonschema:\"Executable name or absolute path.\""
	Args    []string "json:\"args,omitempty\" jsonschema:\"Arguments used for risk classification.\""
}

type ExecStartInput struct {
	Command          string   "json:\"command\" jsonschema:\"Executable name or absolute path. Shell strings are not accepted.\""
	Args             []string "json:\"args,omitempty\" jsonschema:\"Arguments passed directly to the executable.\""
	Workdir          string   "json:\"workdir,omitempty\" jsonschema:\"Working directory inside an allowed root.\""
	TimeoutSeconds   int64    "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64    "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
}

type JobIDInput struct {
	JobID string "json:\"job_id\" jsonschema:\"Job identifier returned by exec_start.\""
}

type JobOutputInput struct {
	JobID  string "json:\"job_id\" jsonschema:\"Job identifier returned by exec_start.\""
	Stream string "json:\"stream,omitempty\" jsonschema:\"stdout or stderr; defaults to stdout.\""
	Cursor int64  "json:\"cursor,omitempty\" jsonschema:\"Byte cursor. Use next_cursor from the previous response.\""
	Limit  int    "json:\"limit,omitempty\" jsonschema:\"Maximum bytes to return, capped at 65536.\""
}

type FSListInput struct {
	Path       string "json:\"path\" jsonschema:\"Directory inside an allowed filesystem root.\""
	Depth      int    "json:\"depth,omitempty\" jsonschema:\"Recursive depth, capped at 4.\""
	MaxEntries int    "json:\"max_entries,omitempty\" jsonschema:\"Maximum returned entries, capped at 1000.\""
}

type FSReadInput struct {
	Path   string "json:\"path\" jsonschema:\"Regular file inside an allowed filesystem root.\""
	Cursor int64  "json:\"cursor,omitempty\" jsonschema:\"Byte cursor for bounded reads.\""
	Limit  int    "json:\"limit,omitempty\" jsonschema:\"Maximum bytes to return, capped at 65536.\""
	Tail   bool   "json:\"tail,omitempty\" jsonschema:\"When true, read the final limit bytes instead of cursor position.\""
}

type FSFindInput struct {
	Path       string "json:\"path\" jsonschema:\"Directory or file inside an allowed filesystem root.\""
	Pattern    string "json:\"pattern\" jsonschema:\"Literal text to search for.\""
	Mode       string "json:\"mode,omitempty\" jsonschema:\"content or name; defaults to content.\""
	MaxResults int    "json:\"max_results,omitempty\" jsonschema:\"Maximum returned matches, capped at 200.\""
}

type FSPatchInput struct {
	Path                 string "json:\"path\" jsonschema:\"UTF-8 text file inside an allowed filesystem root.\""
	OldText              string "json:\"old_text\" jsonschema:\"Exact text to replace.\""
	NewText              string "json:\"new_text\" jsonschema:\"Replacement text.\""
	ExpectedSHA256       string "json:\"expected_sha256\" jsonschema:\"SHA-256 returned by fs_read; required to prevent stale writes.\""
	ExpectedReplacements int    "json:\"expected_replacements,omitempty\" jsonschema:\"Exact match count required; defaults to 1.\""
}

type GitStatusInput struct {
	Path  string "json:\"path\" jsonschema:\"Path inside a Git repository under an allowed filesystem root.\""
	Limit int    "json:\"limit,omitempty\" jsonschema:\"Maximum captured git status bytes, capped at 131072.\""
}

type GitDiffInput struct {
	Path         string "json:\"path\" jsonschema:\"Path inside a Git repository under an allowed filesystem root.\""
	Cached       bool   "json:\"cached,omitempty\" jsonschema:\"When true, show the staged diff instead of working-tree diff.\""
	ContextLines int    "json:\"context_lines,omitempty\" jsonschema:\"Unified diff context lines, capped at 20.\""
	Limit        int    "json:\"limit,omitempty\" jsonschema:\"Maximum returned diff bytes, capped at 131072.\""
}

type ProjectDetectInput struct {
	Path string "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
}

type ProjectLeaseAcquireInput struct {
	Path  string "json:\"path\" jsonschema:\"Project path whose canonical repository root should be leased.\""
	Owner string "json:\"owner\" jsonschema:\"Stable task or chat identity requesting the single-writer lease.\""
}

type ProjectLeaseStatusInput struct {
	Path string "json:\"path\" jsonschema:\"Project path whose canonical repository lease should be inspected.\""
}

type ProjectLeaseReleaseInput struct {
	Path  string "json:\"path\" jsonschema:\"Project path whose canonical repository lease should be released.\""
	Token string "json:\"token\" jsonschema:\"Secret lease token returned by project_lease_acquire.\""
}

type ProjectTestInput struct {
	Path             string "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
	TimeoutSeconds   int64  "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64  "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
}

type ProjectTestResult struct {
	Plan project.TestPlan "json:\"plan\""
	Job  jobs.Snapshot    "json:\"job\""
}

type ProjectBuildInput struct {
	Path             string "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
	TimeoutSeconds   int64  "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64  "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
}

type ProjectBuildResult struct {
	Plan project.BuildPlan "json:\"plan\""
	Job  jobs.Snapshot     "json:\"job\""
}

type ArtifactGetInput struct {
	Path string "json:\"path\" jsonschema:\"Regular file inside an allowed filesystem root. Returns a short-lived download ticket instead of file bytes.\""
}

func New(manager *jobs.Manager, files *filesystem.Service) *mcp.Server {
	return newServer(manager, files, artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive))
}

func newServer(manager *jobs.Manager, files *filesystem.Service, artifactManager *artifacts.Manager) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "MCPshka", Version: Version}, nil)
	git := gitops.New(manager.Policy())
	projects := project.New(manager.Policy())
	leases := projectlease.New(filepath.Join(filepath.Dir(manager.StateDir()), "leases"), manager.Policy())
	closed := false
	destructive := true
	nonDestructive := false

	mcp.AddTool(s, &mcp.Tool{
		Name:        "device_status",
		Description: "Return a compact snapshot of the local Linux device: host, uptime, load, memory, disk and CPU temperature.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, systeminfo.Info, error) {
		info, err := systeminfo.Read()
		return nil, info, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "exec_classify",
		Description: "Classify a command as read_only, mutating, destructive or privileged and report whether current policy allows it. This is risk routing, not a sandbox.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExecClassifyInput) (*mcp.CallToolResult, policy.CommandDecision, error) {
		decision, err := manager.Policy().DecideCommand(in.Command, in.Args)
		if err != nil && decision.Class == "" {
			return nil, decision, err
		}
		return nil, decision, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "exec_start",
		Description: "Start one executable without shell interpretation after command-class policy checks. Output is stored on-device; use job_output with a cursor to read bounded chunks.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExecStartInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		opts := jobs.StartOptions{OutputLimitBytes: in.OutputLimitBytes}
		if in.TimeoutSeconds > 0 {
			maxSeconds := int64(jobs.MaxJobTimeout / time.Second)
			if in.TimeoutSeconds > maxSeconds {
				opts.Timeout = jobs.MaxJobTimeout
			} else {
				opts.Timeout = time.Duration(in.TimeoutSeconds) * time.Second
			}
		}
		out, err := manager.StartWithOptions(in.Command, in.Args, in.Workdir, opts)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "job_status",
		Description: "Return state and exit information for a previously started job.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobIDInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		out, err := manager.Get(in.JobID)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "job_output",
		Description: "Read bounded stdout or stderr bytes for a job. Continue from next_cursor; output is never dumped without a server-side cap.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobOutputInput) (*mcp.CallToolResult, jobs.Output, error) {
		out, err := manager.Read(in.JobID, in.Stream, in.Cursor, in.Limit)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "job_cancel",
		Description: "Cancel a running job by signalling its entire process group; escalates from TERM to KILL after one second if necessary.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobIDInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		out, err := manager.Cancel(in.JobID)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "fs_list",
		Description: "List an allowed directory with bounded recursive depth and entry count. Symlinks are reported but never followed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSListInput) (*mcp.CallToolResult, filesystem.ListResult, error) {
		out, err := files.List(in.Path, in.Depth, in.MaxEntries)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "fs_read",
		Description: "Read a bounded byte range or tail of an allowed regular file. UTF-8 is returned as text; other bytes are base64. Small files include SHA-256 for safe edits.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSReadInput) (*mcp.CallToolResult, filesystem.ReadResult, error) {
		out, err := files.Read(in.Path, in.Cursor, in.Limit, in.Tail)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "fs_find",
		Description: "Search file names or literal text under an allowed path. Results, file size and traversal are server-bounded; .git, node_modules and vendor are skipped.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSFindInput) (*mcp.CallToolResult, filesystem.FindResult, error) {
		out, err := files.Find(in.Path, in.Pattern, in.Mode, in.MaxResults)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "fs_patch",
		Description: "Atomically replace exact UTF-8 text in an allowed file. Requires the SHA-256 observed by fs_read and an exact replacement count to reject stale or ambiguous writes.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSPatchInput) (*mcp.CallToolResult, filesystem.PatchResult, error) {
		out, err := files.Patch(in.Path, in.OldText, in.NewText, in.ExpectedSHA256, in.ExpectedReplacements)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "git_status",
		Description: "Return bounded structured Git status for a repository under an allowed root, without invoking a shell.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in GitStatusInput) (*mcp.CallToolResult, gitops.StatusResult, error) {
		out, err := git.Status(in.Path, in.Limit)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "git_diff",
		Description: "Return a bounded working-tree or staged Git diff. External diff drivers and textconv are disabled.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in GitDiffInput) (*mcp.CallToolResult, gitops.DiffResult, error) {
		out, err := git.Diff(in.Path, in.Cached, in.ContextLines, in.Limit)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_detect",
		Description: "Identify a project root, Git state and common language/build markers without executing project code.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectDetectInput) (*mcp.CallToolResult, project.Result, error) {
		out, err := projects.Detect(in.Path)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_lease_acquire",
		Description: "Atomically acquire the single-writer lease for a project's canonical Git root. Returns a secret token required for release.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseAcquireInput) (*mcp.CallToolResult, projectlease.AcquireResult, error) {
		out, err := leases.Acquire(in.Path, in.Owner)
		if logger := manager.AuditLogger(); logger != nil {
			result := "acquired"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{Type: "project_lease_acquire", Workdir: in.Path, Result: result, Details: map[string]any{"owner": in.Owner}})
		}
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_lease_status",
		Description: "Inspect the single-writer lease for a project's canonical Git root without exposing the secret release token.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseStatusInput) (*mcp.CallToolResult, projectlease.Status, error) {
		out, err := leases.Status(in.Path)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_lease_release",
		Description: "Release a project's single-writer lease only when the caller presents the current secret lease token.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseReleaseInput) (*mcp.CallToolResult, projectlease.ReleaseResult, error) {
		out, err := leases.Release(in.Path, in.Token)
		if logger := manager.AuditLogger(); logger != nil {
			result := "released"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{Type: "project_lease_release", Workdir: in.Path, Result: result})
		}
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_test",
		Description: "Choose a bounded test strategy from project markers and start it as a normal MCPshka job without shell interpretation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectTestInput) (*mcp.CallToolResult, ProjectTestResult, error) {
		plan, err := projects.PlanTest(in.Path)
		if err != nil {
			return nil, ProjectTestResult{}, err
		}
		opts := projectJobOptions(in.TimeoutSeconds, in.OutputLimitBytes)
		job, err := manager.StartWithOptions(plan.Command, plan.Args, plan.Root, opts)
		return nil, ProjectTestResult{Plan: plan, Job: job}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_build",
		Description: "Choose a safe marker-based build strategy and start it as a bounded MCPshka job without shell interpretation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectBuildInput) (*mcp.CallToolResult, ProjectBuildResult, error) {
		plan, err := projects.PlanBuild(in.Path)
		if err != nil {
			return nil, ProjectBuildResult{}, err
		}
		opts := projectJobOptions(in.TimeoutSeconds, in.OutputLimitBytes)
		job, err := manager.StartWithOptions(plan.Command, plan.Args, plan.Root, opts)
		return nil, ProjectBuildResult{Plan: plan, Job: job}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "artifact_get",
		Description: "Create a short-lived download ticket for an allowed regular file. The file bytes are not returned through MCP context. Use download_path on the authenticated HTTP transport.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ArtifactGetInput) (*mcp.CallToolResult, artifacts.Ticket, error) {
		out, err := artifactManager.Create(in.Path)
		return nil, out, err
	})

	return s
}

func projectJobOptions(timeoutSeconds, outputLimitBytes int64) jobs.StartOptions {
	opts := jobs.StartOptions{OutputLimitBytes: outputLimitBytes}
	if timeoutSeconds <= 0 {
		return opts
	}
	maxSeconds := int64(jobs.MaxJobTimeout / time.Second)
	if timeoutSeconds > maxSeconds {
		opts.Timeout = jobs.MaxJobTimeout
	} else {
		opts.Timeout = time.Duration(timeoutSeconds) * time.Second
	}
	return opts
}

func RunStdio(ctx context.Context) error {
	manager, files, stop, err := newServicesFromEnv()
	if err != nil {
		return err
	}
	defer stop()
	return New(manager, files).Run(ctx, &mcp.StdioTransport{})
}

func RunHTTP(ctx context.Context, addr, token string) error {
	if strings.TrimSpace(token) == "" {
		return errors.New("MCPSHKA_TOKEN is required for mcp-http")
	}
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	if err := requireLoopbackAddr(addr); err != nil {
		return err
	}

	manager, files, stop, err := newServicesFromEnv()
	if err != nil {
		return err
	}
	defer stop()

	srv := &http.Server{
		Addr:              addr,
		Handler:           HTTPHandler(manager, files, token),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		err := <-errCh
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

func HTTPHandler(manager *jobs.Manager, args ...any) http.Handler {
	files := filesystem.NewWithAudit(manager.Policy(), manager.AuditLogger())
	token := ""
	switch len(args) {
	case 1:
		token, _ = args[0].(string)
	case 2:
		if supplied, ok := args[0].(*filesystem.Service); ok && supplied != nil {
			files = supplied
		}
		token, _ = args[1].(string)
	}
	artifactManager := artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive)
	return httpHandlerWithArtifacts(manager, files, token, artifactManager)
}

func httpHandlerWithArtifacts(manager *jobs.Manager, files *filesystem.Service, token string, artifactManager *artifacts.Manager) http.Handler {
	server := newServer(manager, files, artifactManager)
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "ok",
			"name":    "MCPshka",
			"version": Version,
		})
	})
	mux.Handle("/mcp", bearerAuth(token, mcpHandler))
	mux.Handle("/artifacts/", bearerAuth(token, artifactDownloadHandler(artifactManager)))
	return mux
}

func artifactDownloadHandler(manager *artifacts.Manager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/artifacts/")
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		ticket, file, err := manager.Open(id)
		if err != nil {
			switch {
			case errors.Is(err, artifacts.ErrExpired):
				http.Error(w, "artifact ticket expired", http.StatusGone)
			case errors.Is(err, artifacts.ErrChanged):
				http.Error(w, "artifact changed since ticket creation", http.StatusConflict)
			default:
				http.NotFound(w, r)
			}
			return
		}
		defer file.Close()

		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", ticket.ContentType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": ticket.Name}))
		http.ServeContent(w, r, ticket.Name, ticket.ModTime, file)
	})
}

func bearerAuth(token string, next http.Handler) http.Handler {
	expected := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if token == "" || len(got) != len(expected) ||
			subtle.ConstantTimeCompare(got, expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newServicesFromEnv() (*jobs.Manager, *filesystem.Service, func(), error) {
	stateDir := os.Getenv("MCPSHKA_STATE_DIR")
	if stateDir == "" {
		stateDir = "/var/lib/mcpshka/jobs"
	}
	auditPath := os.Getenv("MCPSHKA_AUDIT_PATH")
	if auditPath == "" {
		auditPath = filepath.Join(filepath.Dir(stateDir), "audit.jsonl")
	}
	logger, err := audit.New(auditPath, 2*1024*1024)
	if err != nil {
		return nil, nil, nil, err
	}
	p := policy.Default()
	manager, err := jobs.NewWithAudit(stateDir, p, logger)
	if err != nil {
		return nil, nil, nil, err
	}
	files := filesystem.NewWithAudit(p, logger)
	stopReaper := manager.StartReaper(10*time.Minute, 24*time.Hour)
	stop := func() {
		stopReaper()
		if err := manager.Close(5 * time.Second); err != nil {
			_ = logger.Log(audit.Event{Type: "manager_shutdown_error", Result: err.Error()})
		}
	}
	return manager, files, stop, nil
}

func requireLoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid MCPSHKA_HTTP_ADDR: %w", err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("mcp-http currently requires a loopback bind address, got %q", addr)
	}
	return nil
}
