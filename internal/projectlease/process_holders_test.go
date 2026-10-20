package projectlease

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestSealedProcessHoldersNamesEveryHolderWithAdvice(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(dir + "/held")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command("sleep", "30")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	holders, err := sealedProcessHolders([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]ProcessHolder{}
	for _, h := range holders {
		if _, dup := seen[h.PID]; dup {
			t.Fatalf("pid %d reported twice", h.PID)
		}
		seen[h.PID] = h
	}
	self, ok := seen[os.Getpid()]
	if !ok || !strings.HasPrefix(self.Reference, "fd/") || self.Path != dir+"/held" || self.Recommendation == "" {
		t.Fatalf("open descriptor holder missing: %+v", holders)
	}
	if os.Geteuid() == 0 {
		child, ok := seen[cmd.Process.Pid]
		if !ok || child.Reference != "cwd" || !strings.Contains(child.Command, "sleep") {
			t.Fatalf("root cwd holder missing: %+v", holders)
		}
	}
	if err := noSealedProcessReferences([]string{dir}); err == nil || !strings.Contains(err.Error(), "pid ") {
		t.Fatalf("error lacks holder details: %v", err)
	}
	if got := holderRecommendation(ProcessHolder{Command: "claude bg-spare --bg-spare /tmp/x"}); !strings.Contains(got, "spare worker") {
		t.Fatal(got)
	}
}
