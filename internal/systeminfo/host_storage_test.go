package systeminfo

import (
	"context"
	"fmt"
	"mcpshka/internal/policy"
	"os"
	"path/filepath"
	"testing"
)

func TestHostInventoryRetainsUnknownAndProtectedRoles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "candidate"), []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	p := &policy.Policy{AllowedWorkdirs: []string{root}}
	inventory, err := InventoryHostStorage(context.Background(), p, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Paths) != 8 {
		t.Fatal("missing inventory categories")
	}
	if inventory.Paths[1].SizeBytes != 9 || !inventory.Paths[1].Complete {
		t.Fatal("wrong exact candidate evidence")
	}
	for _, x := range inventory.Paths[2:] {
		if x.State == "known" {
			t.Fatalf("privileged path marked known: %+v", x)
		}
	}
	plan := PlanHostHousekeeping(inventory)
	if plan.State != "HOLD" || plan.VerifiedReclaimBytes != 0 || len(plan.Blockers) == 0 {
		t.Fatalf("unsafe plan %+v", plan)
	}
	for _, x := range plan.Items {
		if x.Action == "delete" {
			t.Fatalf("unsafe cleanup candidate %+v", x)
		}
	}
}
func TestHostInventoryStopsAtBudget(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "cache")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < HostScanMaxEntries+1; i++ {
		if err := os.WriteFile(filepath.Join(path, fmt.Sprintf("%04d", i)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := &policy.Policy{AllowedWorkdirs: []string{root}}
	out := scanHostPath(context.Background(), p, path, "build_cache")
	if out.State != "partial" || out.Complete {
		t.Fatalf("truncated scan marked safe: %+v", out)
	}
}
func TestDockerEnvironmentIsKeyValueBased(t *testing.T) {
	a := []string{"A=1", "B=x=y", "EMPTY="}
	b := []string{"EMPTY=", "B=x=y", "A=1"}
	if !DockerEnvironmentEqual(a, b) {
		t.Fatal("permutation caused false difference")
	}
	if DockerEnvironmentEqual(a, []string{"A=1", "B=x=y", "EMPTY=changed"}) {
		t.Fatal("missed changed value")
	}
	if DockerEnvironmentEqual(a, []string{"A=1", "A=2", "B=x=y"}) {
		t.Fatal("ambiguous duplicate accepted")
	}
}
