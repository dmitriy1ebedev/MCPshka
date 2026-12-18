package cardlane

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/authn"
	"mcpshka/internal/issues"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/adminops"
)

func RegisterShip(add func(tooldef.Def), watcher func() *releasequeue.Watcher, get func(string) (issues.Issue, error)) {
	open := true
	add(tooldef.New(&mcp.Tool{Name: "module_ship", Description: "Queue the fast release of an MCP-NNN card. Checks the exact diff and REV, runs affected tests and archlint, then bumps, integrates and installs a patch with paired rollback. Repeat the exact request for progress and the installation summary.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &open}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in releasequeue.CardInput) (*mcp.CallToolResult, releasequeue.View, error) {
			owner, err := adminops.Owner(ctx)
			if err != nil {
				return nil, releasequeue.View{}, err
			}
			identity, _ := authn.IdentityFromContext(ctx)
			view, err := watcher().EnqueueCard(ctx, identity, in, func() error {
				session, err := adminops.Run[rootbroker.AdminSessionView](ctx, "status", in.AdminSessionID, owner)
				if err != nil {
					return err
				}
				if session.ID != in.AdminSessionID || session.Owner != owner || session.State != "active" {
					return errors.New("module_ship requires the caller's active Face ID session")
				}
				card, err := get(in.Card)
				if err != nil {
					return err
				}
				if card.Status != issues.Open && card.Status != issues.InProgress {
					return errors.New("module_ship requires an open or in-progress card")
				}
				return nil
			})
			return nil, view, err
		}))
}
