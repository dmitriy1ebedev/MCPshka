package ship

import "github.com/modelcontextprotocol/go-sdk/mcp"

const Description = "Ship one immutable commit through integration, build, install and smoke checks, or observe and manage the durable release. Choose queue, status, cancel, rollback, integrate or integration_status. The original owner, approval and evidence checks apply."

func Actions(catalog map[string]*mcp.Tool) map[string]*mcp.Tool {
	actions := map[string]*mcp.Tool{}
	for action, name := range map[string]string{
		"queue": "release_apply", "cancel": "release_apply", "rollback": "release_apply",
		"status": "release_apply_status", "integrate": "integration_ship", "integration_status": "integration_status",
	} {
		if tool := catalog[name]; tool != nil {
			actions[action] = tool
		}
	}
	return actions
}
