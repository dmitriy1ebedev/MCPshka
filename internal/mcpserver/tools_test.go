package mcpserver

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/filesystem"
	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
)

func TestToolSurfaceIncludesBoundedProjectTools(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	p := &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}}
	manager, err := jobs.New(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	server := New(manager, filesystem.New(p))
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	res, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	for _, name := range []string{
		"protected_core_list", "device_status", "control_path_status", "mutation_preflight", "network_stage_status", "network_stage_apply", "network_stage_commit", "network_stage_rollback", "network_snapshot", "network_connectivity", "exec_classify", "approval_request", "approval_status", "service_list", "service_dependencies", "service_status", "service_logs", "journal_read", "service_action", "service_restart", "docker_list", "docker_status", "docker_inspect", "docker_resources", "docker_logs", "docker_action", "docker_restart", "exec_start", "idempotency_status", "job_status", "job_output", "job_cancel",
		"fs_list", "fs_read", "fs_find", "fs_patch",
		"git_status", "git_diff", "project_detect", "project_profile", "project_run", "project_test", "project_build", "project_verify",
		"project_deploy", "broker_install", "service_user_migrate", "project_deploy_status", "project_cleanup_candidates",
		"project_lease_acquire", "project_lease_status", "project_lease_release", "artifact_get",
	} {
		if !got[name] {
			t.Fatalf("missing MCP tool %q; got=%v", name, got)
		}
	}
}
