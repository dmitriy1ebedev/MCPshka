package verify

import (
	"context"
	"os"
	"strings"

	"mcpshka/internal/homeguard"
)

// Home and heavy-slice drift fails project verification.
func (s *Service) addHomePriority(ctx context.Context, result *Result) {
	_, err := os.Stat(homeguard.OffFile)
	names, discoverErr := homeguard.HomePriorityUnits(ctx, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return s.run(ctx, strings.TrimPrefix(name, "/usr/bin/"), args...)
	})
	if discoverErr != nil {
		result.add("home_priority", false, bounded(discoverErr.Error(), 300))
		return
	}
	ok, detail := homeguard.Drift(func(unit string) (string, error) {
		out, err := s.run(ctx, "systemctl", "show", "--property=CPUWeight,IOWeight,CPUQuotaPerSecUSec", unit)
		return string(out), err
	}, err == nil, names...)
	result.add("home_priority", ok, bounded(detail, 300))
}
