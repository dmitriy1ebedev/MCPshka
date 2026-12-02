package executor

import (
	"context"
	"time"

	"mcpshka/internal/failure"
)

// Hold preserves a classified inner cause instead of erasing it at each layer.
func Hold(class failure.Class, code, site, message string, cause error) error {
	return failure.Hold(class, code, site, message, cause)
}

func contextFailure(ctx context.Context, site string, started time.Time, err error) error {
	return failure.ContextFailure(ctx, site, started, err)
}
