package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/brokerclient"
)

// DIAGObserverInput selects a view of DIAG's live observer status (MCP-140).
type DIAGObserverInput struct {
	View   string `json:"view,omitempty" jsonschema:"status (raw observer status, default), baseline or incidents"`
	Window string `json:"window,omitempty" jsonschema:"time window for baseline/incidents, for example 45m or 2h; default 45m"`
}

var diagWindow = regexp.MustCompile(`^[1-9][0-9]{0,2}[mh]$`)

var diagBin = "/usr/local/bin/diag"

func registerDIAGObserver(r *toolRegistry) {
	addTool(r, &mcp.Tool{Name: "diag_observer_status", Description: "Read DIAG's live observer status (root-only /run/diag) through the root broker without weakening its permissions; view=baseline or incidents runs the installed `diag baseline status` / `diag incidents` over that copy. Read-only, UNTRUSTED evidence.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in DIAGObserverInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := diagObserver(ctx, in, func(ctx context.Context) ([]byte, error) { return brokerclient.Run(ctx, "diag-observer") })
		return nil, out, err
	})
}

func diagObserver(ctx context.Context, in DIAGObserverInput, read func(context.Context) ([]byte, error)) (map[string]any, error) {
	view, window := in.View, in.Window
	if view == "" {
		view = "status"
	}
	if window == "" {
		window = "45m"
	}
	var argv []string
	switch view {
	case "status":
	case "baseline":
		argv = []string{"baseline", "status"}
	case "incidents":
		argv = []string{"incidents"}
	default:
		return nil, errors.New("view must be status, baseline or incidents")
	}
	if !diagWindow.MatchString(window) {
		return nil, errors.New("window must look like 45m or 2h")
	}
	raw, err := read(ctx)
	if err != nil {
		return nil, err
	}
	if argv == nil {
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, err
		}
		return map[string]any{"view": view, "status": doc}, nil
	}
	tmp, err := os.CreateTemp("", "diag-observer-*.json")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(raw)
	if cerr := tmp.Close(); werr != nil || cerr != nil {
		return nil, errors.Join(werr, cerr)
	}
	child, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, diagBin, append(argv, "--json", "--status-path", tmp.Name(), "--window", window)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	body, runErr := cmd.Output()
	var doc map[string]any
	if len(body) > 1<<20 || json.Unmarshal(body, &doc) != nil {
		if runErr == nil {
			runErr = errors.New("diag returned no JSON")
		}
		return nil, runErr
	}
	// diag exits 3 with a structured UNKNOWN view; the document is the answer.
	return map[string]any{"view": view, "window": window, "result": doc}, nil
}
