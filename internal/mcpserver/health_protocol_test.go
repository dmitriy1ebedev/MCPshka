package mcpserver

import (
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/healthlayer"
	"testing"
)

func TestHealthNativeProtocolAcceptsObjectEvidence(t *testing.T) {
	for _, state := range []string{"ok", "unknown"} {
		t.Run(state, func(t *testing.T) {
			c := healthlayer.New([]healthlayer.Probe{{Name: "source", Read: func(context.Context) (healthlayer.Sample, error) {
				return healthlayer.Sample{State: state, Data: json.RawMessage(`{"ready":true}`)}, nil
			}}})
			srv := mcp.NewServer(&mcp.Implementation{Name: "health-protocol", Version: "1"}, nil)
			r := &toolRegistry{server: srv, tools: map[string]bool{}, readers: map[string]probeHandler{}}
			registerHealthTools(r, c)
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			ctx := context.Background()
			ss, e := srv.Connect(ctx, serverTransport, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer ss.Close()
			client := mcp.NewClient(&mcp.Implementation{Name: "health-client", Version: "1"}, nil)
			cs, e := client.Connect(ctx, clientTransport, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer cs.Close()
			result, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "health_snapshot", Arguments: map[string]any{}})
			if e != nil || result.IsError {
				t.Fatalf("native health output rejected: %+v %v", result, e)
			}
			raw, e := json.Marshal(result.StructuredContent)
			if e != nil || !json.Valid(raw) {
				t.Fatal("invalid native evidence")
			}
			var evidence healthlayer.Report
			if e := json.Unmarshal(raw, &evidence); e != nil || evidence.State != state || len(evidence.Items) != 1 {
				t.Fatalf("rollup missing from MCP structured response: %+v %v", evidence, e)
			}
			if state != "ok" && evidence.Items[0].NextSafeAction == nil {
				t.Fatal("protocol lost next_safe_action")
			}
		})
	}
}
