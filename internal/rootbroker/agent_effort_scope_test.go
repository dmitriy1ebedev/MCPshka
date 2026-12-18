package rootbroker

import (
	"strings"
	"testing"
)

// 01.12: «codex:medium» in the admitted scope never matched the runner's
// agent name, so every Codex task with an effort failed native_only.
func TestAgentEffortIsNotAdmittedScope(t *testing.T) {
	args := strings.Join(agentTaskServiceArgs([]string{"agent-task", strings.Repeat("a", 32), "owner", "0123456789abcdef", "codex:high", "/root/repos/diag"}), " ")
	if !strings.Contains(args, "--setenv=MCPSHKA_AGENT_ADMITTED=codex:/root/repos/diag") || !strings.Contains(args, "agent-task 0123456789abcdef codex:high /root/repos/diag") {
		t.Fatal(args)
	}
}
