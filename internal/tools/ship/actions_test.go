package ship

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/tools/toolgroup"
)

func TestReleaseActionsPreserveOriginalAdmission(t *testing.T) {
	tools := map[string]*mcp.Tool{"release_apply": {Name: "release_apply"}, "release_apply_status": {Name: "release_apply_status"}}
	actions := Actions(tools)
	for _, action := range []string{"queue", "cancel", "rollback", "status"} {
		input := map[string]any{"action": action, "version": "0.26.0"}
		name, args, err := toolgroup.Operation("ship", input, actions)
		if err != nil || args["version"] != input["version"] || (name == "release_apply") != (args["action"] == action) {
			t.Fatalf("%s: %s %+v %v", action, name, args, err)
		}
	}
}
