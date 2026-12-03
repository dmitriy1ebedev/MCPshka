package mcpserver

import (
	"context"

	"mcpshka/internal/tools/adminops"
)

func requireActiveAdmin(ctx context.Context, session string) error {
	return adminops.RequireActive(ctx, session)
}
