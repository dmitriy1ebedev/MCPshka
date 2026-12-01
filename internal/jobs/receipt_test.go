package jobs

import (
	"os/exec"
	"testing"
	"time"
)

// MCP-296: a reaped job leaves a receipt that acceptance evidence can read.
func TestReapKeepsReceiptForEvidence(t *testing.T) {
	m, work := testManager(t)
	if m.database == nil {
		t.Skip("manager without a state database")
	}
	printf, err := exec.LookPath("printf")
	if err != nil {
		t.Skip("printf not found")
	}
	j, err := m.Start(printf, []string{"ok"}, work)
	if err != nil {
		t.Fatal(err)
	}
	s := waitForTerminal(t, m, j.ID)
	if r, err := m.JobReceipt(j.ID); err != nil || r.Workdir != work {
		t.Fatal("live receipt", r, err)
	}
	if n, err := m.Reap(0, s.FinishedAt.Add(time.Second)); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	r, err := m.JobReceipt(j.ID)
	if err != nil || r.State != Done || r.ExitCode == nil || *r.ExitCode != 0 || r.Workdir != work || r.Command != printf {
		t.Fatal("reaped job lost its receipt", r, err)
	}
	if _, err := m.JobReceipt("mzzzzzzz-zz"); err != ErrNoReceipt {
		t.Fatal("unknown job has a receipt", err)
	}
}
