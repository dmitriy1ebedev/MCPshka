package releaseapply

import "testing"

func TestCheckCardReceipt(t *testing.T) {
	if err := CheckCardReceipt("distributed", "", "", "", "s", "0.20.0", "0.19.10"); err != nil {
		t.Fatal("full evidence must pass through", err)
	}
	if err := CheckCardReceipt("affected", "release", "s", "0.20.1", "s", "0.20.1", "0.20.0"); err == nil {
		t.Fatal("non-card receipt admitted")
	}
	if err := CheckCardReceipt("affected", "card", "other", "0.20.1", "s", "0.20.1", "0.20.0"); err == nil {
		t.Fatal("foreign store admitted")
	}
	if err := CheckCardReceipt("affected", "card", "s", "0.20.2", "s", "0.20.2", "0.20.0"); err == nil {
		t.Fatal("skipped predecessor admitted")
	}
}
