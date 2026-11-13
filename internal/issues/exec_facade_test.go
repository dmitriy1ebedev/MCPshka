package issues

import (
	"testing"
	"time"
)

func TestExecRepeatsBecomeFacadeFindings(t *testing.T) {
	now := time.Now()
	if execKey("/usr/bin/git", []string{"-C", "/root/repos/x", "status", "--short"}) != "git status" || execKey("mcpshka", []string{"tool-invoke"}) != "" {
		t.Fatal("key")
	}
	for i := 0; i < execFacadeCalls; i++ {
		NoteExec("/usr/bin/git", []string{"-C", "/r", "status"}, now.Add(time.Duration(i)*time.Minute))
	}
	NoteExec("/usr/bin/git", []string{"log"}, now)
	NoteExec("/usr/bin/df", nil, now.Add(-2*execFacadeWindow))
	f := ExecFacadeFindings(now.Add(time.Hour))
	if len(f) != 1 || f[0].Subject != "git status" || f[0].Priority != "P2" {
		t.Fatalf("%+v", f)
	}
	if f := ExecFacadeFindings(now.Add(execFacadeWindow + time.Hour)); len(f) != 0 {
		t.Fatalf("a day later: %+v", f)
	}
}
