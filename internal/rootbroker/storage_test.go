package rootbroker

import (
	"mcpshka/internal/storagefabric"
	"strings"
	"testing"
)

func TestStorageBrokerRejectsUnboundedRequests(t *testing.T) {
	for _, r := range []string{`{"action":"purge","owner":"x"}`, `{"action":"auth_accept","owner":"x","command":"sh"}`, `{"action":"providers"}`, `{"action":"providers","owner":"x"} {}`, strings.Repeat("x", 4097)} {
		if _, e := storageRequest([]string{r}); e == nil {
			t.Fatal("unsafe request accepted")
		}
	}
	if _, e := storageRequest([]string{`{"action":"providers","owner":"x"}`}); e != nil {
		t.Fatal(e)
	}
	args := strings.Join(storagefabric.UnitArgs(strings.Repeat("a", 32), true), " ")
	for _, flag := range []string{"MemoryMax=256M", "CPUQuota=50%", "RuntimeMaxSec=1800", "NoNewPrivileges=yes", "ProtectSystem=strict", "StandardError=null"} {
		if !strings.Contains(args, flag) {
			t.Fatalf("missing sandbox %s", flag)
		}
	}
	if strings.Contains(args, "token") {
		t.Fatal("secret on command line")
	}
}
