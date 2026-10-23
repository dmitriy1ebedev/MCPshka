package healthlayer

import (
	"context"
	"encoding/json"
	"testing"
)

func TestNonOKItemsHaveSafeActionAndFreshness(t *testing.T) {
	c := New([]Probe{{Name: "missing", Read: func(context.Context) (Sample, error) { return Sample{State: "unknown"}, nil }}})
	r, err := c.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r.Items[0])
	var item map[string]any
	json.Unmarshal(raw, &item)
	if item["next_safe_action"] == nil || item["freshness"] == nil {
		t.Fatalf("missing actionable freshness: %s", raw)
	}
}
