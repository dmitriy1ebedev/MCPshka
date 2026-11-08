package mcpserver

import "testing"

func TestValidApprovalPrefix(t *testing.T) {
	for v, want := range map[string]bool{"latest": true, "8dc1037d": true, "8dc1037d5523ce84834a858347b6284": true, "8dc1037": false, "8DC1037D": false, "8dc1037d5523ce84834a858347b6284b": false, "../x": false, "": false} {
		if got := ownerweb.ValidApprovalPrefix(v); got != want {
			t.Fatalf("%q: got %v want %v", v, got, want)
		}
	}
}
