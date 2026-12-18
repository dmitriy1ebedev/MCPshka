package browserjob

import (
	"strings"
	"testing"
)

func TestBrokerStatusRequiresExpectedCgroupAndNoWorkers(t *testing.T) {
	id := "0123456789abcdef"
	props := map[string]string{
		"LoadState": "loaded", "ActiveState": "active", "SubState": "exited",
		"ControlGroup": cgroupFor(id), "Result": "success",
		"ExecMainCode": "1", "ExecMainStatus": "0",
	}
	if got := classifyStatus(id, props, true); got.State == "done" || got.ResourcesReleased {
		t.Fatalf("populated cgroup accepted as terminal: %+v", got)
	}
	if got := classifyStatus(id, props, false); got.State != "done" || !got.ResourcesReleased || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("verified success not recognized: %+v", got)
	}
	props["ControlGroup"] = "/system.slice/mcpshka.service"
	if got := classifyStatus(id, props, false); got.State != "unknown" || got.ResourcesReleased {
		t.Fatalf("controller cgroup accepted: %+v", got)
	}
}

func TestBrowserBrokerDoesNotInferSuccessFromGoneUnit(t *testing.T) {
	got := classifyStatus("0123456789abcdef", map[string]string{"LoadState": "not-found", "ActiveState": "inactive"}, false)
	if got.State != "unknown" || got.ResourcesReleased {
		t.Fatalf("absence treated as terminal evidence: %+v", got)
	}
}

func TestBrowserBrokerStatusValidatesExitCode(t *testing.T) {
	id := "0123456789abcdef"
	props := map[string]string{
		"LoadState": "loaded", "ActiveState": "failed", "SubState": "failed",
		"ControlGroup": cgroupFor(id), "Result": "exit-code",
		"ExecMainCode": "1", "ExecMainStatus": "3",
	}
	if got := classifyStatus(id, props, false); got.State != "failed" || got.ExitCode == nil || *got.ExitCode != 3 || !got.ResourcesReleased {
		t.Fatalf("worker failure not recorded: %+v", got)
	}
	props["Result"] = "timeout"
	if got := classifyStatus(id, props, false); got.State != "timed_out" || !got.ResourcesReleased {
		t.Fatalf("worker timeout not recorded: %+v", got)
	}
}

func TestBrowserBrokerStatusRejectsDuplicateProperties(t *testing.T) {
	_, err := parseProperties("ActiveState=active\nActiveState=inactive\n")
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("ambiguous response accepted: %v", err)
	}
}

func TestPinnedWorkerRequiresOwnSiblingUnit(t *testing.T) {
	id := "0123456789abcdef"
	ok := "0::" + cgroupFor(id) + "\n"
	if err := VerifyCgroup(id, ok); err != nil {
		t.Fatalf("authorized sibling not recognized: %v", err)
	}
	for _, bad := range []string{
		"0::/system.slice/mcpshka.service/server\n",
		"0::" + cgroupFor("abcdef0123456789") + "\n",
		"0::" + cgroupFor(id) + "/descendant\n",
		"0::" + cgroupFor(id) + "\n0::/another\n",
	} {
		if err := VerifyCgroup(id, bad); err == nil {
			t.Fatalf("unsafe cgroup accepted: %q", bad)
		}
	}
}
