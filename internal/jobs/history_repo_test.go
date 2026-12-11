package jobs

import "testing"

func TestCoversSupersetArgs(t *testing.T) {
	have := []string{"test", "-p", "1", "./internal/a", "./internal/mcpserver", "./internal/b"}
	if !covers(have, []string{"test", "-p", "1", "./internal/mcpserver"}) {
		t.Fatal("superset run must bound a subset")
	}
	if covers(have, []string{"test", "-p", "1", "./internal/executor"}) {
		t.Fatal("a run without the package says nothing about it")
	}
}

func TestSameRepositoryKeepsPlainDirs(t *testing.T) {
	if got := sameRepository("/root/repos/mcpshka"); got != "/root/repos/mcpshka" {
		t.Fatal(got)
	}
}
