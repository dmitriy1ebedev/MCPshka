package failure

import (
	"errors"
	"strings"
	"testing"
)

func TestClassifyUsesStepNamedInText(t *testing.T) {
	err := Classify(errors.New("storage request failed: storage is busy with operation 6b66 (mkdir MCPshka/acceptance, running): wait for it with storage_transfer_status id=6b66"), nil)
	if !strings.Contains(err.Error(), "[OWNER_BUSY]") || !strings.Contains(err.Error(), `"tool":"storage_transfer_status"`) || !strings.Contains(err.Error(), `"id":"6b66"`) {
		t.Fatalf("named step lost: %v", err)
	}
	plain := Classify(errors.New("project is busy"), nil)
	if !strings.Contains(plain.Error(), "project_lease_status") {
		t.Fatalf("default action lost: %v", plain)
	}
	if _, ok := ActionInText("please call me later"); ok {
		t.Fatal("plain word taken for a tool")
	}
}
