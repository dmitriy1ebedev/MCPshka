package rootbroker

import (
	"mcpshka/internal/distributedgate"
	"slices"
	"strings"
	"testing"
)

func TestDistributedPrepareUsesIndependentNetworkedPermit(t *testing.T) {
	args := []string{"integration-distributed-prepare", strings.Repeat("a", 32), "owner", "/root/repos/mcpshka", strings.Repeat("b", 40)}
	if e := validateIntegrationAdmin(args); e != nil {
		t.Fatal(e)
	}
	_, cmd, e := integrationAdminServiceArgs(args)
	if e != nil {
		t.Fatal(e)
	}
	joined := strings.Join(cmd, " ")
	for _, s := range []string{"--no-block", "PrivateNetwork=no", "/var/lib/mcpshka/github/api_token", "/var/lib/mcpshka/moshub/api_token", "/var/lib/mcpshka/gitverse/api_token"} {
		if !strings.Contains(joined, s) {
			t.Fatal("missing", s)
		}
	}
	if DistributedEvidenceBootstrap(args[3], args[4], "1") == distributedgate.GitVerseEvidenceBootstrap(args[3], args[4], "1") {
		t.Fatal("permit collision")
	}
	if !preparesEvidence(args[0]) {
		t.Fatal("synchronous broker call")
	}
}

func TestRetryPreparationGetsNewSystemdUnit(t *testing.T) {
	for _, action := range []string{"integration-distributed-prepare", "integration-test-prepare"} {
		args := []string{action, strings.Repeat("a", 32), "owner", "/root/repos/mcpshka", strings.Repeat("b", 40)}
		first, _, err := integrationAdminServiceArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		retry := append(args, "2")
		second, cmd, err := integrationAdminServiceArgs(retry)
		if err != nil || second == first || prepareAttempt(retry) != "2" || !slices.Contains(cmd, "2") {
			t.Fatalf("attempt reused original unit: %q vs %q (%v)", first, second, err)
		}
	}
}
