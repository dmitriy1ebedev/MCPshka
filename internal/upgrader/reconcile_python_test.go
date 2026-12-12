package upgrader

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestApprovedRecoveryHelperFixture(t *testing.T) {
	for _, tc := range []struct {
		name, corruption string
		wantSuccess      bool
	}{{"restored", "", true}, {"backup drift", "backup", false}, {"worker live", "worker", false},
		{"original audit drift", "audit", false}, {"installed drift", "installed", false}} {
		t.Run(tc.name, func(t *testing.T) {
			u, _, pl, _ := failedRecoveryFixture(t)
			// Simulate the approved task's strict read-only mount for both locks.
			for _, lock := range []string{u.P.Lock, filepath.Join(u.P.Root, "ha-automations.lock")} {
				if err := os.Chmod(lock, 0400); err != nil { t.Fatal(err) }
			}
			if tc.corruption == "backup" {
				os.WriteFile(filepath.Join(u.P.Audit(), pl.OperationID, "controller.previous"), []byte("foreign"), 0600)
			}
			if tc.corruption == "audit" {
				names, _ := filepath.Glob(filepath.Join(u.P.Audit(), pl.OperationID, "*.json"))
				os.WriteFile(names[len(names)-1], []byte("{}"), 0600)
			}
			if tc.corruption == "installed" {
				os.WriteFile(u.P.Controller, []byte("foreign"), 0755)
			}
			script := fmt.Sprintf(`
namespace = {'__name__': 'reconcile_fixture'}
exec(compile(open(%q, encoding='utf8').read(), %q, 'exec'), namespace)
f = namespace
f['OWNER'] = __import__('os').geteuid()
f['os'].geteuid = lambda: 0  # isolated test simulates the approved root worker
f['ROOT'], f['REPORTS'], f['LOCK'], f['BIN'] = %q, %q, %q, %q
f['CONTROLLER'], f['BROKER'], f['RESOURCES'] = %q, %q, %q
f['OPERATION'], f['VERSION'], f['PREVIOUS'], f['PLAN_SHA'] = %q, %q, %q, %q
f['live_health'] = lambda: None
f['process_image'] = lambda unit, target: %q if target == f['CONTROLLER'] else %q
f['fixed'] = lambda command, *args: 'ActiveState=active\nMainPID=1\n' if %q == 'worker' else 'ActiveState=inactive\nMainPID=0\n'
f['reconcile'].__globals__.update(f)
f['reconcile']()
`, filepath.Join("internal", "upgrader", "reconcile_restored.py"),
				"reconcile_restored.py", u.P.Root, u.P.ReleaseReports, u.P.Lock, u.P.Bin,
				u.P.Controller, u.P.Broker, u.P.BrokerResources,
				pl.OperationID, pl.Version, pl.CurrentVersion, u.PlanSHA,
				pl.CurrentController, pl.CurrentBroker, tc.corruption)
			cmd := exec.Command("/usr/bin/python3", "-I", "-S", "-c", script)
			cmd.Dir = filepath.Join("..", "..")
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.wantSuccess {
				t.Fatalf("helper err=%v output=%s", err, out)
			}
			receipt := filepath.Join(u.P.ReleaseReports, "rollback-recovery", pl.OperationID+".json")
			if _, err := os.Stat(receipt); (err == nil) != tc.wantSuccess {
				t.Fatalf("receipt despite failure or absent on success: %v", err)
			}
			ev, _ := u.auditEvent(pl.OperationID)
			if tc.corruption != "audit" && ev["state"] != "ROLLBACK_FAILED" {
				t.Fatalf("original journal modified: %v", ev)
			}
		})
	}
}

func TestApprovedRecoveryHelperSyntax(t *testing.T) {
	cmd := exec.Command("/usr/bin/python3", "-I", "-S", "-c",
		"import ast,sys; ast.parse(open(sys.argv[1], encoding='utf8').read())",
		"internal/upgrader/reconcile_restored.py")
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("python helper syntax: %v %s", err, out)
	}
}
