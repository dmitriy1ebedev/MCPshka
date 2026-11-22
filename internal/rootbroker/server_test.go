package rootbroker

import (
	"context"
	"errors"
	"testing"
)

func TestBrokerRunReasonSeparatesSQLiteAndHandlerTimeout(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{errors.New("sqlite: database or disk is full (13)"), "sqlite_full"},
		{errors.New("sqlite: database is locked (5)"), "sqlite_busy"},
		{context.DeadlineExceeded, "handler_deadline"},
		{errors.New("request denied"), ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := brokerRunReason(context.Background(), tc.err); got != tc.want {
			t.Errorf("brokerRunReason(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
