package portal

import (
	"strings"
	"testing"
)

// MCP-072/078: ≤8 indicators, unknown never READY; links carry no secrets.
func TestOneScreenIndicatorsAndCleanLinks(t *testing.T) {
	got := Indicators([]SourceState{{"control_path", "ok"}, {"critical_services", "degraded"}, {"jobs_workflow", "failed"}, {"resources", "stale"}})
	if len(got) > 8 {
		t.Fatalf("%d indicators", len(got))
	}
	want := map[string]string{"control_path": "READY", "critical_services": "DEGRADED", "jobs_workflow": "BLOCKED", "resources": "UNKNOWN", "providers": "UNKNOWN", "this response": "READY"}
	for _, i := range got {
		if w, ok := want[i.Source]; ok && i.State != w {
			t.Errorf("%s: %s want %s", i.Source, i.State, w)
		}
		if i.State != "READY" && i.Hint == "" {
			t.Errorf("%s without next step", i.Name)
		}
	}
	if u, ok := Clean("https://owner:pw@h.ts.net/approval/?token=abc#x"); !ok || strings.Contains(u, "pw") || strings.Contains(u, "token") || strings.Contains(u, "#") {
		t.Fatalf("secret leaked: %s", u)
	}
	if _, ok := Clean("javascript:alert(1)"); ok {
		t.Fatal("non-http link accepted")
	}
	links := BuildLinks("armbian.tail346625.ts.net")
	if len(links) != 2 || links[0].Mode != "PUBLIC" || !strings.HasPrefix(links[1].URL, "https://armbian.") {
		t.Fatalf("links: %+v", links)
	}
}
