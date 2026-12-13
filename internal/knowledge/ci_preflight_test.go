package knowledge

import "testing"

func TestCIMatrixPreflight(t *testing.T) {
	fields := map[string]Field{}
	for _, key := range []string{"workflow", "code_fail", "provider", "provenance", "schema_and_version", "install"} {
		fields[key] = Field{}
	}
	r := Record{ID: CIMatrixID, Kind: "development_policy", Scope: "/root/repos/mcpshka", Revision: 17, Fields: fields}
	if got := ciMatrixPreflight(r); got.State != "loaded" || got.Revision != 17 {
		t.Fatalf("unexpected active matrix: %+v", got)
	}
	r.State = "archived"
	if got := ciMatrixPreflight(r); got.State != "inapplicable" || got.Revision != 0 {
		t.Fatalf("archived matrix appears current: %+v", got)
	}
	r.State = "active"
	delete(r.Fields, "provenance")
	if got := ciMatrixPreflight(r); got.State != "inapplicable" {
		t.Fatalf("partial matrix appears current: %+v", got)
	}
}
