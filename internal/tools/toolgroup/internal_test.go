package toolgroup

import (
	"context"
	"testing"
)

// The release queue calls release_apply_status internally; the client-facing
// retired filter must not stall it (0.27.0 APPLY).
func TestInternalCallsSkipRetiredFilter(t *testing.T) {
	if RetiredError("release_apply_status") == nil {
		t.Fatal("release_apply_status is no longer retired for clients")
	}
	if Internal(context.Background()) || !Internal(WithInternal(context.Background())) {
		t.Fatal("internal marker not carried by context")
	}
}
