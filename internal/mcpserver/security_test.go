package mcpserver

import (
	"context"
	"strings"
	"testing"
)

func TestRequireLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8765", "[::1]:8765", "localhost:8765"} {
		if err := requireLoopbackAddr(addr); err != nil {
			t.Fatalf("loopback %q rejected: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8765", ":8765", "192.168.0.173:8765"} {
		if err := requireLoopbackAddr(addr); err == nil {
			t.Fatalf("non-loopback %q accepted", addr)
		}
	}
}

func TestRunHTTPRequiresTokenBeforeStarting(t *testing.T) {
	err := RunHTTP(context.Background(), "127.0.0.1:0", "")
	if err == nil || !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("expected missing-token error, got %v", err)
	}
}
