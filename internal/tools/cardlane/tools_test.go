package cardlane

import (
	"context"
	"path/filepath"
	"testing"

	"mcpshka/internal/authn"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/statestore"
	"mcpshka/internal/tooldef"
)

func TestCardFlagToolsRecordAuthenticatedActor(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	flags := cardflag.New(db)
	defs := map[string]tooldef.Def{}
	Register(func(def tooldef.Def) { defs[def.Tool.Name] = def }, flags)
	set := defs["card_flag"]
	list := defs["card_flags"]
	if set.Handler == nil || list.Handler == nil {
		t.Fatal("card flag tools missing")
	}
	ctx := context.Background()
	input := FlagInput{Card: "MCP-293", State: "off", Reason: "degradation", IdempotencyKey: "test"}
	if _, _, err := set.Handler(ctx, nil, input); err == nil {
		t.Fatal("flag change accepted without authenticated owner")
	}
	ctx = authn.WithIdentity(ctx, authn.Identity{ID: "test-owner"})
	if _, _, err := set.Handler(ctx, nil, input); err != nil {
		t.Fatal(err)
	}
	_, result, err := list.Handler(ctx, nil, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	items := result.(FlagsOutput).Flags
	if len(items) != 1 || items[0].Actor != "test-owner" || items[0].Reason != input.Reason || flags.On(ctx, input.Card) {
		t.Fatalf("unexpected flags: %+v", items)
	}
}
