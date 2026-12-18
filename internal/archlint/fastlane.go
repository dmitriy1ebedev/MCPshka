package archlint

import (
	"path"
	"strings"
)

// A rule matches a file or a directory and all its descendants. A trailing * matches a path prefix.
var trainOnlyPaths = []string{
	".github", ".gitverse", ".gitlab-ci.yml", ".sourcecraft", ".devcontainer", ".mcpshka",
	".runner-needs", "gitflic-ci.yaml", "Makefile", "go.mod", "go.sum", "go.work", "go.work.sum",
	"cmd/mcpshka-broker", "cmd/mcpshka-executor", "cmd/ci-shard", "packaging",
	"internal/rootbroker", "internal/brokerintegration", "internal/rootstate", "internal/adminsession", "internal/executor*",
	"internal/policy", "internal/unitfence", "internal/sandboxbind",
	"internal/release*", "internal/projectrelease",
	"internal/archlint", "internal/authn", "internal/brokerclient", "internal/brokerwire", "internal/tooldef",
	"internal/approval", "internal/approvedplan", "internal/projectlease", "internal/distributedci", "internal/toolcontract",
	"internal/mcpserver/integration_ship*", "internal/mcpserver/release*", "internal/mcpserver/server.go",
	"internal/mcpserver/contracts.go", "internal/mcpserver/tool_handler.go", "internal/tools/adminops",
	"internal/cardlane", "internal/cardflag", "internal/tools/cardlane", "internal/integrationqueue", "internal/tools/integration", "internal/diffreview",
	"internal/offbox", "internal/runnerhub", "internal/tools/projectops",
	"internal/versionbump", "VERSION",
}

// FastLaneAllowed expects repository-relative paths for both sides of renames.
func FastLaneAllowed(changed []string) (bool, string) {
	for _, name := range changed {
		if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "../") ||
			strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) || path.Clean(name) != name {
			return false, "invalid repository path: " + name
		}
		for _, protected := range trainOnlyPaths {
			prefix, wildcard := strings.CutSuffix(protected, "*")
			if name == prefix || strings.HasPrefix(name, prefix+"/") || wildcard && strings.HasPrefix(name, prefix) {
				return false, "requires a train: " + name
			}
		}
	}
	return true, ""
}
