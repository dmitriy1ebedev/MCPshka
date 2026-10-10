package rootbroker

import (
	"strings"
	"testing"
)

func TestExecutorContractRejectsCallerCommandAndPaths(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, args := range [][]string{{"launch", id, id}, {"status", id, id}, {"fence", id, id}} {
		if e := validateExecutor(args); e != nil {
			t.Fatal(e)
		}
	}
	for _, args := range [][]string{{"launch", id, id, "/bin/sh"}, {"launch", "../root", id}, {"fence", id, "1"}, {"issue", id, id}, {"launch", strings.ToUpper(id), id}} {
		if validateExecutor(args) == nil {
			t.Fatalf("unsafe contract accepted: %v", args)
		}
	}
	raw := strings.Join(executorUnitArgs(id, id), " ")
	if strings.Contains(raw, "ProtectKernelTunables=yes") {
		t.Fatal("outer proc masking prevents private sandbox proc mount")
	}
	for _, wanted := range []string{"--no-block", "Restart=no", "KillMode=control-group", "RestrictSUIDSGID=no", "NoNewPrivileges=yes", "BindPaths=/var/lib/mcpshka-executor/workspaces/" + id + ":/run/mcpshka-executor-workspace", "AmbientCapabilities=CAP_SETUID CAP_SETGID", "MemoryMax=512M", "CPUQuota=25%", "TasksMax=32", "ProtectControlGroups=yes", "executor-worker"} {
		if !strings.Contains(raw, wanted) {
			t.Fatalf("profile missing %s", wanted)
		}
	}
}
