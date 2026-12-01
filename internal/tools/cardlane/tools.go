// Package cardlane registers the card switches and supplies the production
// adapters for the release watcher and future module_ship.
package cardlane

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/cardlane"
	"mcpshka/internal/hosttriage"
	"mcpshka/internal/releaseapplystatus"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/adminops"
)

type FlagInput struct {
	Card           string `json:"card" jsonschema:"Card ID MCP-NNN."`
	State          string `json:"state" jsonschema:"on or off."`
	Reason         string `json:"reason" jsonschema:"Reason recorded in the flag history."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Unique key for this change; reuse to retry."`
}

type FlagsOutput struct {
	Flags []cardflag.Flag `json:"flags"`
}

func Register(add func(tooldef.Def), flags *cardflag.Store) {
	closed := false
	add(tooldef.New(&mcp.Tool{Name: "card_flag", Description: "Enable or disable an MCP-NNN card flag and record the authenticated actor, time and reason.", Annotations: &mcp.ToolAnnotations{OpenWorldHint: &closed, DestructiveHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in FlagInput) (*mcp.CallToolResult, cardflag.Flag, error) {
			owner, err := adminops.Owner(ctx)
			if err != nil {
				return nil, cardflag.Flag{}, err
			}
			flag, err := flags.Set(in.Card, in.State, owner, in.Reason, time.Now())
			return nil, flag, err
		}))
	add(tooldef.New(&mcp.Tool{Name: "card_flags", Description: "List MCP-NNN card flags with current state and change history.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, FlagsOutput, error) {
			list, err := flags.List(ctx)
			return nil, FlagsOutput{Flags: list}, err
		}))
}

func Observe(w *releasequeue.Watcher, flags *cardflag.Store, version string, rootStatus func(context.Context, string) ([]byte, error)) *cardlane.Observer {
	observer := &cardlane.Observer{
		DB: w.DB, Flags: flags, Installed: w.Installed, Now: w.Now, Memory: w.Memory,
		Sample: func(ctx context.Context, card cardlane.Card, since time.Time) (cardlane.Sample, error) {
			return cardlane.Measure(ctx, since, func(ctx context.Context) (hosttriage.HostTriageResult, error) {
				identity := authn.Identity{ID: card.Owner, Role: "reader", Scopes: []string{"host_triage"}}
				var out hosttriage.HostTriageResult
				data, err := w.Call(authn.WithIdentity(ctx, identity), "host_triage", map[string]any{})
				if err != nil {
					return out, err
				}
				raw, err := json.Marshal(data)
				if err != nil {
					return out, err
				}
				err = json.Unmarshal(raw, &out)
				return out, err
			})
		},
		RollbackVerified: func(ctx context.Context, card cardlane.Card, installed string) bool {
			raw, err := brokerclient.Run(ctx, "release-apply-status", card.Version)
			out := releaseapplystatus.Output{Version: card.Version, Installed: installed}
			releaseapplystatus.Reconcile(&out, raw, err)
			return out.RolledBackTo == installed
		},
		Rollback: func(ctx context.Context, card cardlane.Card) error {
			window, err := adminops.Run[rootbroker.AdminSessionView](ctx, "window")
			if err != nil {
				return err
			}
			if window.State != "active" || window.Owner != card.Owner {
				return errors.New("installing owner's Face ID window is unavailable")
			}
			_, err = adminops.Run[map[string]any](ctx, "release-card-rollback", window.ID, window.Owner, card.Version)
			return err
		},
	}
	w.ObserveCards = func(ctx context.Context) error {
		err := observer.Tick(ctx)
		return errors.Join(err, cardlane.RecordRunningTrain(ctx, w.DB, version, w.Now(), rootStatus))
	}
	return observer
}
