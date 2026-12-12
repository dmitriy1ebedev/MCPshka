package lanetools

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func decodeInput(t *testing.T, raw string) Input {
	t.Helper()
	var in Input
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestMCP360RouterRecipes(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, tc := range []struct {
		raw      string
		want     []string
		mutation bool
	}{
		{`{"action":"router capabilities"}`, []string{"router", "capabilities"}, false},
		{`{"action":"router snapshot","snapshot_id":"before-wifi"}`,
			[]string{"router", "snapshot", "--output", "mcp-before-wifi.json"}, true},
		{`{"action":"router rollback","snapshot_id":"before-wifi","confirm":"` + hash + `"}`,
			[]string{"router", "rollback", "--snapshot", "mcp-before-wifi.json", "--confirm", hash}, true},
	} {
		in := decodeInput(t, tc.raw)
		args, data, mutation, err := recipe(in)
		if err != nil || len(data) != 0 || !reflect.DeepEqual(args, tc.want) || mutation != tc.mutation {
			t.Fatalf("%s: args=%v mutation=%t err=%v", tc.raw, args, mutation, err)
		}
		if mutation {
			if _, err := Read(context.Background(), []string{tc.raw}); err == nil ||
				!strings.Contains(err.Error(), "FACE_ID_REQUIRED") {
				t.Fatal("router mutation reached reader", err)
			}
			if _, ok := nativeReadOperation(in.Action); ok {
				t.Fatal("router mutation reached native reader")
			}
		}
	}
	for _, raw := range []string{
		`{"action":"router snapshot","snapshot_id":"../../secret"}`,
		`{"action":"router snapshot","snapshot_id":"other.json"}`,
		`{"action":"router snapshot","snapshot_id":"before-wifi","confirm":"` + hash + `"}`,
		`{"action":"router rollback","snapshot_id":"before-wifi"}`,
		`{"action":"router capabilities","snapshot_id":"before-wifi"}`,
		`{"action":"router capabilities","device":"camera"}`,
		`{"action":"diag complaint","device":"foo; bar"}`,
	} {
		if _, _, _, err := recipe(decodeInput(t, raw)); err == nil {
			t.Fatalf("unsafe input accepted: %s", raw)
		}
	}
}
