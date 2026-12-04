package totp

import (
	"encoding/base32"
	"testing"
)

func TestStandardSixDigitVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	vectors := []struct {
		unix int64
		want string
	}{
		{59, "287082"}, {1111111109, "081804"}, {1111111111, "050471"},
		{1234567890, "005924"}, {2000000000, "279037"}, {20000000000, "353130"},
	}
	for _, tc := range vectors {
		if got := Code(secret, tc.unix/Period); got != tc.want {
			t.Fatalf("time=%d code=%s expected=%s", tc.unix, got, tc.want)
		}
	}
	if raw := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret); len(raw) != 32 {
		t.Fatal("unexpected RFC 6238 seed encoding")
	}
}
