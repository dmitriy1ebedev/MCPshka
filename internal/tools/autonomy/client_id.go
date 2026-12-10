package autonomy

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/authn"
)

func callClientID(id authn.Identity, req *mcp.CallToolRequest) string {
	if id.OAuthClientID != "" {
		return id.OAuthClientID
	}
	if req != nil && req.Session != nil {
		if info := req.ClientInfo(); info != nil && len(info.Name) <= 128 && info.Name != "" {
			return id.ID + "/" + info.Name
		}
	}
	return id.ID
}
