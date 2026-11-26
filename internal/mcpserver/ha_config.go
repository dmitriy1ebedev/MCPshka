package mcpserver

import (
	"context"
	"errors"
	"strings"

	"mcpshka/internal/rootbroker"
)

// requireActiveAdmin admits a Home Assistant configuration change only under
// the owner's active Face ID session; reads need none.
func requireActiveAdmin(ctx context.Context, session string) error {
	// S5.TIDY.4: an empty id used to read "the current grant", so a call
	// that named no Face ID window still passed while any window was open.
	if strings.TrimSpace(session) == "" {
		return errors.New("admin_session_id required: name the Face ID window (admin_session_status) explicitly")
	}
	owner, err := adminOwner(ctx)
	if err != nil {
		return err
	}
	v, err := runAdminSession[rootbroker.AdminSessionView](ctx, "status", session, owner)
	if err != nil {
		return err
	}
	if v.State != "active" {
		return errors.New("Face ID session not active: admin_session_prepare → admin_session_begin, then retry with its admin_session_id")
	}
	return nil
}
