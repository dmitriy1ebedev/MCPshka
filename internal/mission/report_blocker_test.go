package mission

import (
	"context"
	"errors"
	"testing"
)

func TestReportRemainsReadableWhenDiscoveryIsUnavailable(t *testing.T) {
	f := controllerFixture(t)
	s := f.start(t)
	f.service.call = func(context.Context, string, map[string]any) (map[string]any, error) {
		return nil, errors.New("discovery unavailable")
	}
	report, err := f.service.Report(context.Background(), s.ID)
	if err != nil || report.State != "BLOCKED" || report.CurrentStep != "P1" || report.NextAction != "capabilities_bootstrap" || len(report.Pending) == 0 {
		t.Fatal(report, err)
	}
}
