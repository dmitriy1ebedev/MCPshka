package rootbroker

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/selfheal"
)

func TestExecutorSelfHealReleasesLeasesWhenPermitPreviewFails(t *testing.T) {
	workspace := "/root/repos/wt/old-worktree"
	res, err := selfheal.ReconcileLeaseAndPermits(t.Context(), func(time.Time) projectlease.AutoStaleResult {
		return projectlease.AutoStaleResult{Released: []string{workspace}}
	}, func(context.Context) (executor.StalePermitPreview, error) {
		return executor.StalePermitPreview{}, os.ErrPermission
	})
	if err != nil || !slices.Equal(res.Leases.Released, []string{workspace}) || res.PermitBlocker == nil || res.PermitBlocker.Code != "PERMIT_PREVIEW_FAILED" {
		t.Fatalf("maintenance result: %+v, %v", res, err)
	}
	_, args, err := legacyLeaseServiceArgs([]string{selfHealStalePermits})
	if err != nil || !slices.Contains(args, "--property=CapabilityBoundingSet=CAP_DAC_OVERRIDE CAP_SETUID CAP_SETGID CAP_SYS_PTRACE CAP_CHOWN") {
		t.Fatalf("maintenance cannot chown newly created lease fences: %v", err)
	}
}

func TestExecutorSelfHealIsFixedAndSpaced(t *testing.T) {
	for _, a := range [][]string{nil, {"reconcile-stale-permits"}, {selfHealStalePermits, "x"}} {
		if _, err := runExecutorSelfHeal(t.Context(), a); err == nil {
			t.Fatalf("%v accepted", a)
		}
	}
	if err := validateLegacyLeaseRequest([]string{selfHealStalePermits}); err != nil {
		t.Fatal(err)
	}
	selfHealGate.last = time.Time{}
	now := time.Now()
	if err := selfHealAdmit(now); err != nil {
		t.Fatal(err)
	}
	if err := selfHealAdmit(now.Add(time.Minute)); err == nil {
		t.Fatal("second pass within the interval admitted")
	}
	if err := selfHealAdmit(now.Add(selfHealStalePermitsEvery + time.Second)); err != nil {
		t.Fatal(err)
	}
}
