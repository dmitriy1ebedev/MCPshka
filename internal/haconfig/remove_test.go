package haconfig

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type regHA struct {
	entities map[string]bool
	states   map[string]string
	removed  []string
}

func (r *regHA) REST(ctx context.Context, method, path string, body, out any) error {
	id := strings.TrimPrefix(path, "/api/states/")
	s, ok := r.states[id]
	if !ok {
		return errors.New("404")
	}
	raw, _ := json.Marshal(map[string]any{"state": s, "attributes": map[string]any{}})
	return json.Unmarshal(raw, out)
}

func (r *regHA) WS(ctx context.Context, cmds ...map[string]any) ([]json.RawMessage, error) {
	c := cmds[0]
	id, _ := c["entity_id"].(string)
	switch c["type"] {
	case "config/entity_registry/get":
		if !r.entities[id] {
			return nil, errors.New("not_found")
		}
		return []json.RawMessage{json.RawMessage(`{"name":"Old","area_id":null}`)}, nil
	case "config/entity_registry/remove":
		delete(r.entities, id)
		r.removed = append(r.removed, id)
		return []json.RawMessage{json.RawMessage("null")}, nil
	}
	return nil, errors.New("unexpected " + c["type"].(string))
}

func TestRemoveStaleEntity(t *testing.T) {
	ha := &regHA{entities: map[string]bool{"switch.old": true, "switch.live": true, "switch.gone": true},
		states: map[string]string{"switch.old": "unavailable", "switch.live": "on"}}
	for _, id := range []string{"switch.old", "switch.gone"} {
		before, err := UpdateEntity(t.Context(), ha, EntityChange{Entity: id, Remove: true})
		if err != nil || before.Name == nil || *before.Name != "Old" {
			t.Fatalf("%s: %v %+v", id, err, before)
		}
	}
	if _, err := UpdateEntity(t.Context(), ha, EntityChange{Entity: "switch.live", Remove: true}); err == nil || !strings.Contains(err.Error(), "live") {
		t.Fatalf("live entity must be refused: %v", err)
	}
	if !ha.entities["switch.live"] || len(ha.removed) != 2 {
		t.Fatalf("removed %v", ha.removed)
	}
	name := "x"
	if _, err := UpdateEntity(t.Context(), ha, EntityChange{Entity: "switch.live", Remove: true, Name: &name}); err == nil {
		t.Fatal("remove with a rename must be refused")
	}
}
