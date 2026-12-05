package archlint

import "testing"

func TestMatrixTightestFirstAndViolations(t *testing.T) {
	counts := map[string]int{
		"internal/rootbroker/a.go":    PackageLimit("internal/rootbroker") + 1,
		"internal/small/near.go":      maxFileLines - 10,
		"internal/small/tiny.go":      5,
		"internal/small/near_test.go": 5000,
	}
	rows := Matrix(counts)
	if rows[0].Name != "internal/rootbroker/a.go" || rows[0].Left >= 0 {
		t.Fatalf("tightest row: %+v", rows[0])
	}
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Name] = true
		if r.Name == "internal/rootbroker" && r.Left != -1 {
			t.Fatalf("package row: %+v", r)
		}
	}
	if !seen["internal/small/near.go"] || seen["internal/small/tiny.go"] || seen["internal/small/near_test.go"] || !seen["internal/executor"] {
		t.Fatalf("rows: %+v", rows)
	}
}

// The repository passes its own commit-time gate.
func TestCheckTreeOnRepository(t *testing.T) {
	v, err := CheckTree(repoRoot(t))
	if err != nil || len(v) != 0 {
		t.Fatalf("violations %v, err %v", v, err)
	}
	if v, err := CheckTree(t.TempDir()); v != nil || err != nil {
		t.Fatal("non-MCPshka tree checked")
	}
}
