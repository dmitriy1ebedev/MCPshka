package mcpserver

import (
	"errors"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/workflow"
	"testing"
)

func TestLeaseSchedulingNeverClaimsOccupiedScopeFree(t *testing.T) {
	s := projectlease.Status{ProjectRoot: "/repo"}
	for _, tc := range []struct {
		name     string
		activity jobs.ProjectActivity
		claim    *workflow.Run
		err      error
		want     string
	}{{"pending job", jobs.ProjectActivity{Count: 1}, nil, nil, "busy"}, {"workflow claim", jobs.ProjectActivity{}, &workflow.Run{ID: "owned"}, nil, "busy"}, {"authority unavailable", jobs.ProjectActivity{}, nil, errors.New("unreadable"), "unknown"}, {"lease free requires admission", jobs.ProjectActivity{}, nil, nil, "lease_free"}} {
		t.Run(tc.name, func(t *testing.T) {
			got := leaseSchedulingStatus(s, tc.activity, tc.claim, tc.err)
			if got.WriterScopeState != tc.want {
				t.Fatalf("%+v", got)
			}
		})
	}
}
