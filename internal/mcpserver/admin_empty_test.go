package mcpserver

import (
	"context"
	"strings"
	"testing"
)

// S5.TIDY.4: optimize (and every requireActiveAdmin gate) refuses a call
// that names no Face ID window, even while one is open.
func TestRequireActiveAdminRefusesEmptySession(t *testing.T) {
	for _, id := range []string{"", "  "} {
		if err := requireActiveAdmin(context.Background(), id); err == nil || !strings.Contains(err.Error(), "admin_session_id required") {
			t.Fatalf("%q: %v", id, err)
		}
	}
}
