package verify

import (
	"context"
	"os"

	"mcpshka/internal/homeguard"
)

// home_priority is advisory, like dns/outbound_https: drift in the home
// weights is reported to the owner but does not fail a release.
func (s *Service) addHomePriority(ctx context.Context, result *Result) {
	_, err := os.Stat(homeguard.OffFile)
	ok, detail := homeguard.Drift(func(unit string) (string, error) {
		out, err := s.run(ctx, "systemctl", "show", "--property=CPUWeight,IOWeight,CPUQuotaPerSecUSec", unit)
		return string(out), err
	}, err == nil)
	result.add("home_priority", ok, bounded(detail, 300))
}
