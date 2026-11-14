// Package archlint holds the standing architecture checks (owner, 08.11:
// «то что раздуто разбей на чёткие модули» — and keep it that way). They are
// ratchets: today's oversized files and packages may shrink, never grow; a
// new file starts under the limit. Lower a number when you split something.
package archlint

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// maxFileLines is the size of one readable concern; past it, split by
// concern (see internal/jobs) or move the module out (see internal/ownerweb).
const maxFileLines = 700

// oversized are the files over the limit on 08.11; each may only shrink.
var oversized = map[string]int{
	"internal/executor/release_cleanup.go":            794,
	"internal/controlplane/controlplane.go":           777,
	"internal/projectlease/root_sealed_retirement.go": 766,
	"internal/browser/browser.go":                     742,
	"internal/deploy/deploy.go":                       743,
	"internal/systemdsvc/service.go":                  732,
	"internal/roadmaprun/run.go":                      724,
}

// packageLines caps the non-test Go lines of the packages that grew into
// monoliths. New tool families go to their own package, not here.
var packageLines = map[string]int{
	"internal/mcpserver":  17490, // +18 (0.12.10): wireOffbox — sites woken by forge_ci runner jobs (waiting logic in internal/offbox.JobWaker); 0.12.10 Codex +4: knowledge_read handoff packet, injectable forge job admission (runner wake in forgeci/browser), health_snapshot baseline; +28 (0.12.10): project_test routes targeted Go tests off H96 and its local flag, offbox Resume wiring (logic in internal/offbox); 0.12.9 Claude: +8 (0.12.9): agent_task_cancel frees the task lease via the root broker stale-release path; +17 (0.12.9): agent_task and issue dispatch pass the worktree with its repository to the broker, agent_task worktree=true (logic in internal/agents); 0.12.9 Codex: +72 (P12/P13/P15/P18/P19/P23/P24/P26): existing tool result fields, bounded probes and evidence wiring; logic stays in dedicated packages. // +22 (P11): tool_resolve delta fields and authorized catalog wiring; index logic stays in internal/catalogdigest.  +38 (0.12.8): P18/P23/P24/P30/P15 result fields and source wiring (logic in internal/notify, backupreport, projectdrift, catalogdigest, recoverydiagnosis); +79 (0.12.7): MCP-185 fillHints in addTool (tables in internal/toolcontract), tool_usage work metrics (logic in internal/workmetrics), issue_get recoveries, agent_task_cancel writes the record itself and frees the task lease; +9 (0.12.6): owner_portal home indicator, exec_start facade counting, release stages field (logic in internal/portal, internal/issues, internal/releasequeue); +1 (0.12.5): unitbus import for integration_ship's unit poll; +136 (0.12.0): registration of doc_inspect/doc_edit/doc_preview (logic, input types and texts live in internal/officedocs), stale-client and bootstrap-only handling of the capability catalog
	"internal/rootbroker": 12165, // +6 (0.12.9): agent-task WORKTREE REPO form, consent for REPO (the broker cannot see /root/repos; the runner re-checks); +8 (P12): fixed diagnostic fields and class wiring in Codex session receipts; logic in internal/codexcoord.  +5 (0.12.8): agent consent checks a worktree as its repository (injectable lookup for the test); +3 (0.12.7): agent-task-cancel only stops units (-1), agent tasks in repository worktrees (+4, helper in internal/repopath); +2 (0.12.6): docker inspect over the Engine API (internal/dockerapi); +4 (0.12.5): systemctl show over D-Bus and docker ps over the Engine API (the clients live in internal/unitbus, internal/dockerapi); +6 (0.12.1): a silent exit-1 approved task explains itself (MCP-177); +8 (0.11.8): Face ID window check for project-release
	"internal/executor":   10681, // -13 (0.12.5): fence evidence through unitbus.Bounded
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func lines(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(raw), "\n")
}

func TestFilesStayReadable(t *testing.T) {
	root := repoRoot(t)
	seen := map[string]bool{}
	var over []string
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			n := lines(t, path)
			limit, known := oversized[rel]
			if known {
				seen[rel] = true
			} else {
				limit = maxFileLines
			}
			if n > limit {
				over = append(over, rel+": "+itoa(n)+" > "+itoa(limit))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(over)
	for _, o := range over {
		t.Errorf("%s lines: split it by concern instead of growing it", o)
	}
	for rel := range oversized {
		if !seen[rel] {
			t.Errorf("%s is gone or split: drop it from oversized", rel)
		}
	}
}

func TestMonolithsDoNotGrow(t *testing.T) {
	root := repoRoot(t)
	for pkg, limit := range packageLines {
		files, err := filepath.Glob(filepath.Join(root, pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range files {
			if !strings.HasSuffix(f, "_test.go") {
				n += lines(t, f)
			}
		}
		if n > limit {
			t.Errorf("%s has %d lines, cap %d: put the new family in its own package", pkg, n, limit)
		}
		if n < limit-500 {
			t.Logf("%s shrank to %d lines: lower its cap from %d", pkg, n, limit)
		}
	}
}

// ROADMAP P22 (law 11): memory, the user model included, is data. The
// packages that decide risk classes, approvals and root work never read it,
// so a stated or learned risk tolerance cannot lower a class.
func TestPolicyNeverReadsMemory(t *testing.T) {
	root := repoRoot(t)
	for _, pkg := range []string{"policy", "approval", "trust", "protectedcore", "rootbroker", "executor"} {
		files, err := filepath.Glob(filepath.Join(root, "internal", pkg, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no files (%v)", pkg, err)
		}
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"mcpshka/internal/memory"`) {
				t.Errorf("%s imports the memory: policy must not depend on it", f)
			}
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
