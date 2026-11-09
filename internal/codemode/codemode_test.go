package codemode

import (
	"context"
	"strings"
	"testing"
)

func host() Host {
	return Host{
		Allowed: func(n string) bool { return n == "double" },
		Invoke: func(_ context.Context, _ string, a map[string]any) (any, error) {
			return map[string]any{"v": a["x"].(float64) * 2}, nil
		},
	}
}

func TestRunChainsAndLimits(t *testing.T) {
	r, err := Run(context.Background(), Input{Script: "const a = mcp.call('double', {x: 2}); return mcp.call('double', {x: a.v}).v"}, host())
	if err != nil || r.Error != "" || r.Result != float64(8) || len(r.Calls) != 2 {
		t.Fatalf("chain: %+v %v", r, err)
	}
	for script, want := range map[string]string{
		"mcp.call('fs_write', {})":            "POLICY_DENIED",
		"while (true) {}":                     "TIMEOUT",
		"return typeof ArrayBuffer":           "",
		"for (;;) mcp.call('double', {x: 1})": "LIMIT",
		"return 'x'.repeat(70000)":            "LIMIT",
	} {
		r, _ := Run(context.Background(), Input{Script: script, TimeoutSeconds: 1, MaxCalls: 3}, host())
		if !strings.Contains(r.Error, want) || (want == "" && r.Result != "undefined") {
			t.Fatalf("%q: %+v, want %q", script, r, want)
		}
	}
}
