package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestLeaseResetRequiresOwnerPreview(t *testing.T) {
	denied := errors.New("Face ID required")
	for _, authorization := range []error{denied, nil} {
		var calls [][]string
		plan := `{"path":"/root/repos/demo","lease_id":"abc","generation":2}`
		broker := func(_ context.Context, args []string) ([]byte, error) {
			calls = append(calls, args)
			return []byte(plan), authorization
		}
		_, err := leaseReset(context.Background(), broker, "/root/repos/demo", "session", "owner", false)
		want := [][]string{{"preview-stale-lease", "session", "owner", "/root/repos/demo"}}
		if authorization == nil {
			want = append(want, []string{"release-stale-lease", "session", "owner", plan})
		}
		if !errors.Is(err, authorization) || !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls=%v err=%v", calls, err)
		}
	}
}
