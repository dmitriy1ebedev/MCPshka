package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/providers"
)

type ProvidersStatusResult struct {
	Providers []providers.Status `json:"providers"`
}

func registerProvidersTool(r *toolRegistry) {
	closed := false
	addTool(r, &mcp.Tool{
		Name:        "providers_status",
		Description: "Build/CI sites (GitHub, GitVerse, MosHub, GigaIDE, VPS, H96): role, free quota, the owner's rule (paid usage forbidden everywhere) and a bounded live reachability probe. Read before choosing where to test or build.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, ProvidersStatusResult, error) {
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		return nil, ProvidersStatusResult{Providers: providers.Snapshot(ctx)}, nil
	})
}
