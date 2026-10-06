package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"remoutka/internal/audit"
	"remoutka/internal/jobs"
	"remoutka/internal/policy"
	"remoutka/internal/systeminfo"
)

const Version = "0.1.a.2"

type EmptyInput struct{}

type ExecStartInput struct {
	Command string   "json:\"command\" jsonschema:\"Executable name or absolute path. Shell strings are not accepted.\""
	Args    []string "json:\"args,omitempty\" jsonschema:\"Arguments passed directly to the executable.\""
	Workdir string   "json:\"workdir,omitempty\" jsonschema:\"Working directory inside an allowed root.\""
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

func New(manager *jobs.Manager) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "Remoutka", Version: Version}, nil)

	closed := false
	destructive := true

	mcp.AddTool(s, &mcp.Tool{
		Name:        "device_status",
		Description: "Return a compact snapshot of the local Linux device: host, uptime, load, memory, disk and CPU temperature.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, systeminfo.Info, error) {
		info, err := systeminfo.Read()
		return nil, info, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "exec_start",
		Description: "Start one executable without shell interpretation. Output is stored on-device; use job_output with a cursor to read bounded chunks.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExecStartInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		out, err := manager.Start(in.Command, in.Args, in.Workdir)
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

	return s
}

func RunStdio(ctx context.Context) error {
	stateDir := os.Getenv("REMOUTKA_STATE_DIR")
	if stateDir == "" {
		stateDir = "/var/lib/remoutka/jobs"
	}
	auditPath := os.Getenv("REMOUTKA_AUDIT_PATH")
	if auditPath == "" {
		auditPath = filepath.Join(filepath.Dir(stateDir), "audit.jsonl")
	}
	logger, err := audit.New(auditPath, 2*1024*1024)
	if err != nil {
		return err
	}
	manager, err := jobs.NewWithAudit(stateDir, policy.Default(), logger)
	if err != nil {
		return err
	}
	stopReaper := manager.StartReaper(10*time.Minute, 24*time.Hour)
	defer stopReaper()
	return New(manager).Run(ctx, &mcp.StdioTransport{})
}
