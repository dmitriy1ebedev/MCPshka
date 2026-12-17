package rootbroker

import (
	"context"
	"errors"

	"mcpshka/internal/deploy"
)

func runReleaseProof(ctx context.Context, args []string) ([]byte, error) {
	if len(args) != 1 || !adminDeploymentID.MatchString(args[0]) {
		return nil, errors.New("release-proof requires an exact deployment identity")
	}
	return deploy.ProductionProof(ctx, args[0])
}
