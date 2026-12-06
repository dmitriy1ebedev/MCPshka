package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/authn"
	"mcpshka/internal/jobs"
	"mcpshka/internal/mcpserver"
	"mcpshka/internal/policy"
	"mcpshka/internal/projectctx"
)

func TestProjectCoreWithoutOptionalServices(t *testing.T) {
	t.Setenv("MCPSHKA_DISABLE_OPTIONAL_SERVICES", "1")
	s := newStand(t)
	cs := s.connect()
	defer cs.Close()
	git := seedCoreRepo(t, s.work)
	work := filepath.Join(s.work, "checkout")
	git("worktree", "add", "-qb", "core", work)
	git = coreGit(t, work)

	for _, name := range []string{"memory_recall", "forge_ci", "mission_status"} {
		if _, e := call(t, cs, "tool_invoke", map[string]any{"name": name, "arguments": map[string]any{}}, nil); !strings.Contains(e, "unknown tool") {
			t.Fatalf("%s should be disabled: %s", name, e)
		}
	}
	invoke := func(name string, args map[string]any, out any) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "tool_invoke", Arguments: map[string]any{"name": name, "arguments": args}})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %v", name, res, err)
		}
		data, err := json.Marshal(res.StructuredContent.(map[string]any)["output"])
		if err != nil {
			t.Fatal(err)
		}
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	file := filepath.Join(work, "payload.txt")
	var read struct {
		SHA256 string `json:"sha256"`
	}
	invoke("fs_read", map[string]any{"path": file}, &read)
	invoke("fs_patch", map[string]any{
		"path": file, "expected_sha256": read.SHA256, "old_text": "before", "new_text": "after",
	}, nil)
	var tested struct {
		Job jobs.Snapshot `json:"job"`
	}
	invoke("project_test", map[string]any{"path": work}, &tested)
	if tested.Job.ExitCode == nil || *tested.Job.ExitCode != 0 {
		t.Fatalf("test did not pass within one call: %+v", tested.Job)
	}
	firstJob := tested.Job.ID
	invoke("project_test", map[string]any{"path": work}, &tested)
	if tested.Job.ID != firstJob {
		t.Fatal("unchanged worktree started a duplicate test")
	}
	patch := func(old, next string) {
		invoke("fs_read", map[string]any{"path": file}, &read)
		invoke("fs_patch", map[string]any{
			"path": file, "expected_sha256": read.SHA256, "old_text": old, "new_text": next,
		}, nil)
	}
	patch("after", "broken")
	invoke("project_test", map[string]any{"path": work}, &tested)
	if tested.Job.ID == firstJob || tested.Job.ExitCode == nil || *tested.Job.ExitCode == 0 {
		t.Fatalf("changed worktree reused prior test: %+v", tested.Job)
	}
	if queue := tested.Job.Queue; queue == nil || !strings.HasPrefix(queue.Label, "light-test:") {
		t.Fatalf("previous fast test did not select the light queue: %+v", queue)
	}
	commit := map[string]any{"path": work, "files": []string{"payload.txt"}, "message": "update payload"}
	invoke("project_commit", commit, nil)
	patch("broken", "after")
	invoke("project_commit", commit, nil)
	if got := git("show", "HEAD:payload.txt"); got != "after\n" {
		t.Fatalf("committed payload = %q", got)
	}
	if got := git("status", "--porcelain"); got != "" {
		t.Fatalf("worktree still dirty: %s", got)
	}
	var execJob jobs.Snapshot
	invoke("exec_start", map[string]any{"command": "git", "args": []string{"update-index", "--refresh"}, "workdir": work, "idempotency_key": "exec-core"}, &execJob)
	finished, err := s.manager.WaitFor(context.Background(), execJob.ID, 10*time.Second)
	if err != nil || finished.ExitCode == nil || *finished.ExitCode != 0 {
		t.Fatalf("project exec: %+v %v", finished, err)
	}
}

func TestPythonInsideAndOutsideProject(t *testing.T) {
	s := newStandWithPolicy(t, func(m *jobs.Manager) http.Handler {
		return mcpserver.HTTPHandler(m, bearer)
	}, policy.Default())
	project := filepath.Join(s.work, "repo")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	seedCoreRepo(t, project)
	cs := s.connect()
	defer cs.Close()

	args := []string{"-c", "print(42)"}
	var job jobs.Snapshot
	if _, e := call(t, cs, "exec_start", map[string]any{
		"command": "python3", "args": args, "workdir": project, "idempotency_key": "python-inside",
	}, &job); e != "" {
		t.Fatal(e)
	}
	check := func(job jobs.Snapshot) {
		t.Helper()
		finished, err := s.manager.WaitFor(t.Context(), job.ID, 10*time.Second)
		if err != nil || finished.ExitCode == nil || *finished.ExitCode != 0 {
			t.Fatalf("python in %s: %+v %v", job.Workdir, finished, err)
		}
		out, err := s.manager.Read(job.ID, "stdout", 0, jobs.MaxReadLimit)
		if err != nil || out.Text != "42\n" {
			t.Fatalf("python output in %s: %+v %v", job.Workdir, out, err)
		}
	}
	check(job)

	if _, e := call(t, cs, "exec_start", map[string]any{
		"command": "python3", "args": args, "workdir": s.work, "idempotency_key": "python-outside",
	}, nil); !strings.Contains(e, "PROJECT_SCOPE_REQUIRED") || !strings.Contains(e, "Face ID") {
		t.Fatalf("outside project without broker: %s", e)
	}
	// The trusted job entry point applies the same command policy outside Git.
	job, err := s.manager.Start("python3", args, s.work)
	if err != nil {
		t.Fatal(err)
	}
	check(job)
}

func TestHostTmpIsRejected(t *testing.T) {
	s := newStandWithPolicy(t, func(m *jobs.Manager) http.Handler {
		return mcpserver.HTTPHandler(m, bearer)
	}, policy.Default())
	cs := s.connect()
	defer cs.Close()
	const path = "/tmp/mcpshka-host-file"
	check := func(test, e string) {
		t.Helper()
		for _, want := range []string{"HOST_TMP_NOT_VISIBLE", "у MCPshka PrivateTmp, /tmp хоста не виден", "next_safe_action", "положи в /root/repos/", "/private (вне git)"} {
			if !strings.Contains(e, want) {
				t.Fatalf("%s: want %q in %s", test, want, e)
			}
		}
	}
	for i, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"fs_read", map[string]any{"path": path}},
		{"fs_read", map[string]any{"path": path, "line": -1}},
		{"fs_write", map[string]any{"path": path, "content_base64": "dGVzdA=="}},
		{"exec_start", map[string]any{"command": "pwd", "workdir": path}},
		{"exec_start", map[string]any{"command": path}},
		{"exec_start", map[string]any{"command": "python3", "args": []string{"/root/../tmp/mcpshka-host-file"}}},
		{"exec_start", map[string]any{"command": "python3", "args": []string{"--file=" + path}}},
	} {
		if tc.tool == "exec_start" {
			tc.args["idempotency_key"] = "host-tmp-" + string(rune('a'+i))
		}
		_, e := call(t, cs, tc.tool, tc.args, nil)
		check(tc.tool+" "+string(rune('a'+i)), e)
	}
	var batch struct {
		Files []struct{ Error string }
	}
	if _, e := call(t, cs, "fs_read", map[string]any{"files": []map[string]string{{"path": path}}}, &batch); e != "" || len(batch.Files) != 1 {
		t.Fatalf("batch read: %+v %s", batch, e)
	}
	check("batch fs_read", batch.Files[0].Error)
}

func TestProjectScopeRefusesOutsideWrite(t *testing.T) {
	s := newStand(t)
	cs := s.connect()
	defer cs.Close()
	outside := filepath.Join(s.work, "outside.txt")
	_, rejected := call(t, cs, "fs_write", map[string]any{"path": outside, "content_base64": "eA=="}, nil)
	if !strings.Contains(rejected, "PROJECT_SCOPE_REQUIRED") || !strings.Contains(rejected, "Face ID") {
		t.Fatalf("outside project: %s", rejected)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("unexpected outside file: %v", err)
	}
}

func coreGit(t *testing.T, path string) func(...string) string {
	t.Helper()
	return func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = path
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
}

func seedCoreRepo(t *testing.T, path string) func(...string) string {
	t.Helper()
	git := coreGit(t, path)
	for name, content := range map[string]string{
		"payload.txt": "before\n",
		"Makefile":    "test:\n\tgrep -qx after payload.txt\n",
	} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", "Makefile", "payload.txt")
	git("-c", "user.name=E2E", "-c", "user.email=e2e@example.test", "commit", "-qm", "seed")

	return git
}

func TestProjectContextResumesSamePrincipal(t *testing.T) {
	const other = "e2e-other-principal"
	registry := filepath.Join(t.TempDir(), "credentials.json")
	raw, err := json.Marshal(authn.Registry{Version: 1, Credentials: []authn.Credential{
		{ID: "original", TokenSHA256: authn.HashToken(bearer), Role: "operator", Scopes: []string{"*"}},
		{ID: "other", TokenSHA256: authn.HashToken(other), Role: "operator", Scopes: []string{"*"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registry, raw, 0600); err != nil {
		t.Fatal(err)
	}
	authenticator, err := authn.New(registry, "")
	if err != nil {
		t.Fatal(err)
	}
	s := newStandWithHandler(t, func(m *jobs.Manager) http.Handler {
		return mcpserver.HTTPHandler(m, authenticator)
	}, true)
	seedCoreRepo(t, s.work)
	first := s.connect()
	defer first.Close()
	if _, e := call(t, first, "fs_write", map[string]any{
		"path": filepath.Join(s.work, "unfinished.txt"), "content_base64": "dW5maW5pc2hlZA==",
	}, nil); e != "" {
		t.Fatal(e)
	}
	first.Close()
	resumed := s.connect()
	defer resumed.Close()
	args := map[string]any{"path": s.work}
	var brief map[string]json.RawMessage
	if _, e := call(t, resumed, "project_context", args, &brief); e != "" {
		t.Fatal(e)
	}
	for _, key := range []string{"git", "lease", "jobs", "last_step", "next", "revision", "worktree", "source_chain", "warnings", "next_actions"} {
		if len(brief[key]) == 0 {
			t.Fatalf("compact handoff is missing %q", key)
		}
	}
	if len(brief) != 10 {
		t.Fatalf("compact handoff includes extra evidence: %v", brief)
	}
	var observed projectctx.Context
	if _, e := call(t, resumed, "project_context", args, &observed); e != "" {
		t.Fatal(e)
	}
	if observed.Worktree == nil || observed.Worktree.Path != s.work || observed.Worktree.Head != observed.Revision ||
		observed.Worktree.Branch != observed.Git.Branch || observed.SourceChain.Source.Identity != observed.Revision ||
		observed.SourceChain.CI.State != "UNKNOWN" {
		t.Fatalf("inconsistent Git and CI evidence: %+v", observed)
	}
	var handoff projectctx.Context
	if _, e := call(t, resumed, "project_context", map[string]any{"path": s.work, "detail": true}, &handoff); e != "" {
		t.Fatal(e)
	}
	if handoff.Root != s.work || handoff.Revision == "" || !handoff.Git.Dirty || handoff.LastStep == nil || handoff.LastStep.Tool != "fs_write" || handoff.LastStep.Result != "completed" ||
		handoff.Next == nil || handoff.Next.Tool != "project_test" || handoff.Next.Arguments["path"] != s.work {
		t.Fatalf("unexpected handoff: dirty=%v step=%+v next=%+v", handoff.Git.Dirty, handoff.LastStep, handoff.Next)
	}
	stranger := s.connectWithBearer(other)
	defer stranger.Close()
	var unrelated projectctx.Context
	if _, e := call(t, stranger, "project_context", args, &unrelated); e != "" || unrelated.LastStep != nil || unrelated.Next != nil {
		t.Fatalf("other principal got handoff: %s step=%+v next=%+v", e, unrelated.LastStep, unrelated.Next)
	}
	write := map[string]any{"path": filepath.Join(s.work, "resumed.txt"), "content_base64": "cmVzdW1lZA=="}
	if _, e := call(t, stranger, "fs_write", write, nil); !strings.Contains(e, "LEASE_PRINCIPAL_UNVERIFIED") {
		t.Fatalf("another principal got write authority: %s", e)
	}
	if _, e := call(t, resumed, "fs_write", write, nil); e != "" {
		t.Fatal(e)
	}
}

func TestProjectContextAcceptsClaudeCachedOutputSchema(t *testing.T) {
	s := newStand(t)
	seedCoreRepo(t, s.work)
	transport := &mcp.StreamableClientTransport{Endpoint: s.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: authTransport{base: http.DefaultTransport, token: bearer}}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "Anthropic/ClaudeAI", Version: "1.0.0"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "project_context", Arguments: map[string]any{"path": s.work}})
	if err != nil || res.IsError {
		t.Fatalf("project_context: %v %v", res, err)
	}
	data, err := os.ReadFile("../mcpserver/testdata/project_context.precompact.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	cached, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cached.Validate(res.StructuredContent); err != nil {
		t.Fatalf("old client rejects project_context: %v", err)
	}
}

func TestHostCapabilities(t *testing.T) {
	s := newStandWithPolicy(t, func(m *jobs.Manager) http.Handler {
		return mcpserver.HTTPHandler(m, bearer)
	}, policy.Default())
	cs := s.connect()
	defer cs.Close()
	var got map[string]any
	if _, err := call(t, cs, "host_capabilities", map[string]any{}, &got); err != "" {
		t.Fatal(err)
	}
	for _, name := range []string{"os", "arch", "init"} {
		if value, _ := got[name].(string); value == "" {
			t.Errorf("missing %s: %v", name, got)
		}
	}
	for _, name := range []string{"memory_total_kb", "memory_available_kb", "disk_total_bytes", "disk_free_bytes"} {
		if _, ok := got[name].(float64); !ok {
			t.Errorf("missing %s: %v", name, got)
		}
	}
	versions, _ := got["versions"].(map[string]any)
	for _, name := range []string{"go", "python", "git", "docker"} {
		if value, _ := versions[name].(string); value == "" {
			t.Errorf("missing version for %s: %v", name, versions)
		}
	}
	if got["default_profile"] != "operator" || len(got["allowed_workdirs"].([]any)) != 1 ||
		len(got["denied_commands"].([]any)) == 0 {
		t.Fatalf("unexpected policy: %v", got)
	}
	if classes, _ := json.Marshal(got["allowed_command_classes"]); string(classes) != `["read_only","mutating"]` {
		t.Fatalf("unexpected command classes: %s", classes)
	}
}
