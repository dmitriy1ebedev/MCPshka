package health

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"mcpshka/internal/systemdsvc"
)

func criticalReader(states map[string]systemdsvc.Status, broken map[string]bool) func(context.Context, string) (systemdsvc.Status, error) {
	return func(_ context.Context, name string) (systemdsvc.Status, error) {
		if broken[name] {
			return systemdsvc.Status{}, errors.New("systemctl unavailable")
		}
		s := states[name]
		s.Service = name
		return s, nil
	}
}

func criticalSummary(t *testing.T, data []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("summary decode: %v", err)
	}
	return out
}

func TestCriticalServicesAbsentUnitIsNotDown(t *testing.T) {
	// BUG-20261214-01: laned.service is not installed on H96 (LoadState
	// not-found) after LANE began shipping its own units. It read `inactive`
	// and kept critical_services degraded, which blocked every docker_* tool.
	states := map[string]systemdsvc.Status{
		"mcpshka.service":        {ActiveState: "active", LoadState: "loaded", UnitFileState: "enabled"},
		"mcpshka-tunnel.service": {ActiveState: "active", LoadState: "loaded", UnitFileState: "enabled"},
		"laned.service":          {ActiveState: "inactive", LoadState: "not-found", Result: "success"},
		"docker.service":         {ActiveState: "active", LoadState: "loaded", UnitFileState: "enabled"},
	}
	sample, err := CriticalServices(context.Background(), criticalReader(states, nil))
	if err != nil {
		t.Fatalf("CriticalServices: %v", err)
	}
	if sample.State != "ok" {
		t.Fatalf("state = %q, want ok", sample.State)
	}
	if got := criticalSummary(t, sample.Data)["laned.service"]; got != "absent" {
		t.Fatalf("laned.service summary = %q, want absent", got)
	}
}

func TestCriticalServicesStoppedUnitIsDegraded(t *testing.T) {
	states := map[string]systemdsvc.Status{
		"mcpshka.service":        {ActiveState: "active", LoadState: "loaded", UnitFileState: "enabled"},
		"mcpshka-tunnel.service": {ActiveState: "inactive", LoadState: "loaded", UnitFileState: "enabled"},
		"laned.service":          {ActiveState: "inactive", LoadState: "loaded", UnitFileState: "disabled"},
		"docker.service":         {ActiveState: "active", LoadState: "loaded", UnitFileState: "enabled"},
	}
	sample, err := CriticalServices(context.Background(), criticalReader(states, nil))
	if err != nil {
		t.Fatalf("CriticalServices: %v", err)
	}
	if sample.State != "degraded" {
		t.Fatalf("state = %q, want degraded", sample.State)
	}
	if got := criticalSummary(t, sample.Data)["laned.service"]; got != "disabled" {
		t.Fatalf("laned.service summary = %q, want disabled", got)
	}
}

func TestCriticalServicesUnreadableUnitIsUnknown(t *testing.T) {
	states := map[string]systemdsvc.Status{
		"mcpshka.service":        {ActiveState: "active", LoadState: "loaded"},
		"mcpshka-tunnel.service": {ActiveState: "active", LoadState: "loaded"},
		"docker.service":         {ActiveState: "active", LoadState: "loaded"},
	}
	sample, err := CriticalServices(context.Background(), criticalReader(states, map[string]bool{"laned.service": true}))
	if err != nil {
		t.Fatalf("CriticalServices: %v", err)
	}
	if sample.State != "unknown" {
		t.Fatalf("state = %q, want unknown", sample.State)
	}
}
